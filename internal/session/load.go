//go:build cgo

package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/eclipse-iofog/ai-inference-onnx/internal/discover"
	"github.com/eclipse-iofog/ai-inference-onnx/internal/ort"
)

// beforeRuntime runs while a run holds one of the version's execution slots, before the runtime is called.
// It is nil outside tests.
var beforeRuntime func(backing []tensorMemory)

// whileLoading runs after a model is marked loading and before its sessions are opened.
// A reload calls it before the in-flight run's session is closed.
// It is nil outside tests.
var (
	loadingMu    sync.Mutex
	whileLoading func(*Repository)
)

func callWhileLoading(repo *Repository) {
	loadingMu.Lock()
	fn := whileLoading
	loadingMu.Unlock()
	if fn != nil {
		fn(repo)
	}
}

func setWhileLoading(fn func(*Repository)) {
	loadingMu.Lock()
	whileLoading = fn
	loadingMu.Unlock()
}

// tensorMemory is the bytes one input tensor uses for the run that holds the slot.
type tensorMemory struct {
	name string
	data []byte
}

// Repository is the set of models loaded from one models root.
type Repository struct {
	pool    *Pool
	mu      sync.Mutex
	models  map[string]*loadedModel
	order   []string
	onState StateFunc
	// revisions is the last signature revision that was given out.
	revisions uint64
}

type loadedModel struct {
	name          string
	state         State
	reason        string
	detail        string
	queueDelay    uint64
	queueDelaySet bool
	// reloadFailures counts failed replacements while the old sessions kept serving.
	reloadFailures uint64
	versions       []*versionSession
	// selected is the version names this directory resolved to.
	// It stays set while a session is opening and after a load fails.
	selected []string
	epoch    uint64
	opens    uint64
	id       modelID
	haveID   bool
	// openID is the identity of the files the open sessions were loaded from.
	openID modelID
	live   map[string]int
	high   map[string]int
}

type versionSession struct {
	version   string
	session   *ort.Session
	inputs    []ort.TensorInfo
	outputs   []ort.TensorInfo
	batchable bool
	maxBatch  int
	warmed    bool
	revision  uint64
	threads   int
	runs      int
	// loadTime is how long opening and warming up this session took.
	loadTime time.Duration
	// dataPath and data are the external data file this session was opened with.
	dataPath string
	data     fileID
	// limit bounds the active runs. Each run also holds slot for reading.
	// Holding slot for writing means that no run is active and none can start.
	limit *runLimit
	slot  sync.RWMutex
}

// Load resolves every model directory and opens one session per selected version.
// A directory that cannot be served is recorded as unavailable and has no session.
// Thread counts and the provider chain come from cfg. The loader passes the chain through unchanged.
func Load(cfg Config, pool *Pool) (*Repository, error) {
	repo, err := List(cfg, pool)
	if err != nil {
		return nil, err
	}
	if err = repo.Sync(context.Background(), cfg); err != nil {
		return nil, err
	}
	return repo, nil
}

// List resolves every model directory and opens no session.
// A directory that can be loaded is recorded as loading, and any other as unavailable.
// Sync, or the scan of a Watcher, opens the sessions.
func List(cfg Config, pool *Pool) (*Repository, error) {
	if pool == nil {
		return nil, errors.New("buffer pool is required")
	}
	discovered, err := discover.Resolve(cfg.ModelsRoot)
	if err != nil {
		return nil, err
	}
	repo := &Repository{pool: pool}
	repo.OnState(cfg.OnState)
	for _, model := range discovered {
		repo.list(cfg, model)
	}
	return repo, nil
}

// Sync loads every model whose files changed, one after another, and drops the models that are gone.
// When ctx is canceled, the model being opened is finished and the others stay as they are.
// Only one Sync or Watcher may load models at a time.
func (r *Repository) Sync(ctx context.Context, cfg Config) error {
	discovered, err := discover.Resolve(cfg.ModelsRoot)
	if err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(discovered))
	for _, model := range discovered {
		if err = ctx.Err(); err != nil {
			return err
		}
		seen[model.Name] = struct{}{}
		// The models before this one may have taken long to load, so its files are read again.
		r.apply(cfg, discover.ResolveModel(cfg.ModelsRoot, model.Name))
	}
	for _, name := range r.modelNames() {
		if _, ok := seen[name]; !ok {
			r.remove(name)
		}
	}
	return nil
}

// OnState registers fn to run after a model state is stored.
// A nil function clears the registration. fn runs without the repository lock.
func (r *Repository) OnState(fn StateFunc) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.onState = fn
	r.mu.Unlock()
}

// note reports a state that has already been stored.
// The function receives a copy of the model list and runs without the repository lock.
func (r *Repository) note(name string, state State) {
	if r == nil {
		return
	}
	fn, models := r.storedState()
	if fn == nil {
		return
	}
	fn(name, state, models)
}

// storedState returns the state function and a copy of the model list.
func (r *Repository) storedState() (StateFunc, []CatalogModel) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.onState == nil {
		return nil, nil
	}
	return r.onState, r.catalogLocked()
}

// list records one directory. A directory that can be loaded is loading and has no identity yet, so apply loads it.
func (r *Repository) list(cfg Config, discovered discover.Model) {
	id := identify(cfg, discovered)
	if !id.loadable {
		item := unavailableModel(discovered.Name, id.reason)
		item.selected = selectedNames(discovered)
		item.id = id
		item.haveID = true
		r.add(item)
		r.note(discovered.Name, Unavailable)
		return
	}
	r.add(&loadedModel{
		name:          discovered.Name,
		state:         Loading,
		reason:        reasonLoading,
		queueDelay:    queueDelayOf(discovered.MaxQueueDelayMicroseconds),
		queueDelaySet: discovered.MaxQueueDelayMicroseconds != nil,
		selected:      selectedNames(discovered),
	})
}

// directoryPart is the directory of an absolute path inside an error text.
// A quoted path may contain spaces.
var directoryPart = regexp.MustCompile(`(")/[^"]*/|(')/[^']*/|(^|[\s(\[=])/(?:[^\s"'/:]+/)+`)

// callerReason is the text of a load error without the directories of this node.
func callerReason(cfg Config, err error) string {
	root := filepath.Clean(cfg.ModelsRoot)
	text := strings.ReplaceAll(err.Error(), root+"/", "")
	if target, linkErr := filepath.EvalSymlinks(root); linkErr == nil {
		text = strings.ReplaceAll(text, target+"/", "")
	}
	return directoryPart.ReplaceAllString(text, "$1$2$3")
}

func unavailableModel(name, reason string) *loadedModel {
	return &loadedModel{name: name, state: Unavailable, reason: reason}
}

func (r *Repository) add(item *loadedModel) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.models == nil {
		r.models = make(map[string]*loadedModel)
	}
	r.models[item.name] = item
	r.order = append(r.order, item.name)
}

func (r *Repository) openVersions(cfg Config, item *loadedModel, discovered discover.Model) ([]*versionSession, error) {
	opened := make([]*versionSession, 0, len(discovered.Versions))
	for _, version := range discovered.Versions {
		threads := cfg.threads(discovered.IntraOpThreads)
		started := time.Now()
		sess, err := ort.Open(version.Path, threads, cfg.InterOp, cfg.Providers)
		if err != nil {
			r.retire(item, opened)
			return nil, err
		}
		runs := cfg.runs(threads, discovered.ParallelRuns)
		running := &versionSession{version: version.Version, session: sess, threads: threads, runs: runs, limit: newRunLimit(runs)}
		running.prepare(discovered.MaxBatchSize)
		r.mu.Lock()
		item.track(version.Version, 1)
		r.mu.Unlock()
		opened = append(opened, running)
		if err = running.checkElements(); err != nil {
			r.retire(item, opened)
			return nil, err
		}
		if err = running.warm(); err != nil {
			r.retire(item, opened)
			return nil, fmt.Errorf("warm up model: %w", err)
		}
		running.loadTime = time.Since(started)
	}
	return opened, nil
}

func (r *Repository) retire(item *loadedModel, versions []*versionSession) {
	for _, version := range versions {
		if version == nil || version.session == nil {
			continue
		}
		_ = version.session.Close()
		version.session = nil
		r.mu.Lock()
		item.track(version.version, -1)
		r.mu.Unlock()
	}
}

// Admit is the call gate for one model version.
// An empty version selects the version the policy kept.
// Loading returns status 503. An unknown name, or a version that was not selected, returns status 404.
// An unavailable model keeps its reason and uses neither of those statuses.
func (r *Repository) Admit(name, version string) Admission {
	return r.AdmitRevision(name, version, 0)
}

// AdmitRevision is Admit for a request that was decoded against one signature revision. Zero matches every revision.
// When the model was replaced since then by one with other inputs or outputs, or by another version, the status is 503.
func (r *Repository) AdmitRevision(name, version string, revision uint64) Admission {
	if r == nil {
		return Admission{Status: StatusMissing, Reason: "model was not found"}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item := r.models[name]
	if item == nil {
		return Admission{Status: StatusMissing, Reason: fmt.Sprintf("model %q was not found", name)}
	}
	switch item.state {
	case Loading:
		return Admission{Status: StatusLoading, Reason: item.reason}
	case Ready:
		chosen, ok := item.lookup(version)
		if revision != 0 && (!ok || chosen.revision != revision) {
			return Admission{Status: StatusLoading, Reason: reasonReplaced}
		}
		if !ok {
			return Admission{Status: StatusMissing, Reason: fmt.Sprintf("version %q was not found", version)}
		}
		return Admission{Version: chosen.version}
	default:
		return Admission{Reason: item.reason}
	}
}

func (m *loadedModel) lookup(version string) (*versionSession, bool) {
	if len(m.versions) == 0 {
		return nil, false
	}
	if version == "" {
		return m.versions[0], true
	}
	for _, item := range m.versions {
		if item.version == version {
			return item, true
		}
	}
	return nil, false
}

// Models returns the load result for every child directory.
func (r *Repository) Models() []Model {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Model, 0, len(r.order))
	for _, name := range r.order {
		item := r.models[name]
		view := Model{
			Name:                   item.name,
			State:                  item.state,
			Reason:                 item.reason,
			QueueDelayMicroseconds: item.queueDelay,
			Versions:               make([]Version, 0, len(item.versions)),
		}
		for _, version := range item.versions {
			view.Versions = append(view.Versions, Version{
				Version:      version.version,
				MaxBatchSize: version.maxBatch,
				Batchable:    version.batchable,
				Warmed:       version.warmed,
			})
		}
		out = append(out, view)
	}
	return out
}

// Release returns an output buffer to the pool.
func (r *Repository) Release(out Output) {
	if r == nil || r.pool == nil {
		return
	}
	r.pool.Put(out.Buffer)
}

// Close releases every session this load opened.
func (r *Repository) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var errs []error
	for _, name := range r.order {
		item := r.models[name]
		for _, version := range item.versions {
			version.slot.Lock()
			if version.session != nil {
				if err := version.session.Close(); err != nil {
					errs = append(errs, err)
				}
				version.session = nil
			}
			version.slot.Unlock()
		}
		item.versions = nil
	}
	return errors.Join(errs...)
}

func (r *Repository) sessionsOpen() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, item := range r.models {
		for _, version := range item.versions {
			if version.session != nil {
				n++
			}
		}
	}
	return n
}

func queueDelayOf(value *uint64) uint64 {
	if value == nil {
		return 0
	}
	return *value
}

func (v *versionSession) prepare(override *int) {
	v.inputs = v.session.Inputs()
	v.outputs = v.session.Outputs()
	v.batchable = shapesBatchable(v.inputs, v.outputs)
	v.maxBatch = effectiveMaxBatch(v.batchable, override)
}

func (v *versionSession) setRuns(runs int) {
	v.runs = runs
	v.limit.set(runs)
}

func shapesBatchable(inputs, outputs []ort.TensorInfo) bool {
	if len(inputs) == 0 || len(outputs) == 0 {
		return false
	}
	for _, info := range inputs {
		if !leadingDynamic(info.Shape) {
			return false
		}
	}
	for _, info := range outputs {
		if !leadingDynamic(info.Shape) {
			return false
		}
	}
	return true
}

func leadingDynamic(shape []int64) bool {
	return len(shape) > 0 && shape[0] < 0
}

func effectiveMaxBatch(batchable bool, override *int) int {
	if !batchable {
		return 0
	}
	if override != nil {
		return *override
	}
	return 1
}
