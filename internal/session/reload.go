//go:build cgo

package session

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/eclipse-iofog/ai-inference-onnx/internal/discover"
	"github.com/eclipse-iofog/ai-inference-onnx/internal/ort"
)

// allModels schedules one pass over every model directory.
// A model name cannot be this value: names containing * are rejected.
const allModels = "*"

// fileID is the inode, size, and modification time of one regular file.
// An absent file is the zero value. The bytes are not hashed.
type fileID struct {
	present bool
	inode   uint64
	size    int64
	modTime time.Time
}

func (a fileID) same(b fileID) bool {
	if a.present != b.present {
		return false
	}
	if !a.present {
		return true
	}
	return a.inode == b.inode && a.size == b.size && a.modTime.Equal(b.modTime)
}

type versionID struct {
	version string
	onnx    fileID
	data    fileID
}

// modelID is the identity of one model directory.
// It records each selected ONNX file, its external-data sibling when that path is considered, and which named knowledge directories exist.
// Rewriting the name file with the same names, while those directories stay, is the same model.
type modelID struct {
	versions []versionID
	names    []string
	present  []bool
	// threads is the intra-op thread count from config.pbtxt. A session keeps the count it was opened with.
	threads  *int
	settings settings
	loadable bool
	// missing is set when a named knowledge directory is not there.
	missing bool
	reason  string
}

func (a modelID) same(b modelID) bool {
	return a.settings.same(b.settings) && a.sameFiles(b)
}

// settings are the values of config.pbtxt that apply without opening a session.
// The others choose the files or need a new session.
type settings struct {
	maxBatch *int
	delay    *uint64
	runs     *int
}

func (a settings) same(b settings) bool {
	return equal(a.maxBatch, b.maxBatch) && equal(a.delay, b.delay) && equal(a.runs, b.runs)
}

func equal[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// overwritten reports whether the external data file of an open session changed in place.
// The runtime may still read tensors from that file, so the session can no longer be trusted.
func (m *loadedModel) overwritten() bool {
	for _, version := range m.versions {
		now := statFile(version.dataPath)
		if version.data.present && now.present && now.inode == version.data.inode && !now.same(version.data) {
			return true
		}
	}
	return false
}

func (a modelID) sameFiles(b modelID) bool {
	if a.loadable != b.loadable {
		return false
	}
	if !a.loadable && a.reason != b.reason {
		return false
	}
	if !slices.Equal(a.names, b.names) || !slices.Equal(a.present, b.present) {
		return false
	}
	if !equal(a.threads, b.threads) || len(a.versions) != len(b.versions) {
		return false
	}
	for _, left := range a.versions {
		matched := false
		for _, right := range b.versions {
			if left.version == right.version && left.onnx.same(right.onnx) && left.data.same(right.data) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func identify(cfg Config, model discover.Model) modelID {
	if !model.Available {
		return modelID{reason: model.Reason}
	}
	knowledge := discover.ReadKnowledge(filepath.Join(cfg.ModelsRoot, model.Name), cfg.KnowledgeRoot)
	id := modelID{
		names:   slices.Clone(knowledge.Names),
		present: slices.Clone(knowledge.Fingerprint.Exists),
		missing: len(knowledge.Missing) > 0,
		threads: model.IntraOpThreads,
		settings: settings{
			maxBatch: model.MaxBatchSize,
			delay:    model.MaxQueueDelayMicroseconds,
			runs:     model.ParallelRuns,
		},
	}
	for _, version := range model.Versions {
		id.versions = append(id.versions, versionID{
			version: version.Version,
			onnx:    statFile(version.Path),
			data:    statFile(version.DataPath),
		})
	}
	if !knowledge.Ready {
		id.reason = knowledge.Reason
		return id
	}
	id.loadable = true
	return id
}

func statFile(path string) fileID {
	if path == "" {
		return fileID{}
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fileID{}
	}
	id := fileID{present: true, size: info.Size(), modTime: info.ModTime()}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if ok {
		id.inode = uint64(stat.Ino)
	}
	return id
}

// apply loads one directory when its identity changed, or removes nothing.
// The caller runs one apply at a time for a given model.
func (r *Repository) apply(cfg Config, discovered discover.Model) {
	id := identify(cfg, discovered)
	r.mu.Lock()
	item := r.models[discovered.Name]
	if item == nil {
		r.mu.Unlock()
		r.list(cfg, discovered)
		r.mu.Lock()
		item = r.models[discovered.Name]
	}
	damaged := item.overwritten()
	if !damaged && item.haveID && item.id.same(id) {
		r.mu.Unlock()
		return
	}
	serving := !damaged && item.state == Ready && len(item.versions) > 0
	// The open sessions may already have these files, after a change that could not be loaded was taken back.
	restored := serving && item.openID.sameFiles(id)
	if restored {
		item.reason = ""
		item.detail = ""
	}
	if restored || (!damaged && item.haveID && item.id.sameFiles(id)) {
		item.configure(cfg, discovered, id)
		state := item.state
		r.mu.Unlock()
		r.note(discovered.Name, state)
		return
	}
	loadFirst := !cfg.CloseFirst && serving && !id.missing && !discovered.Withdrawn
	r.mu.Unlock()
	if loadFirst {
		r.replace(cfg, item, discovered, id)
		return
	}
	r.reload(cfg, item, discovered, id)
}

// configure applies new settings to the open sessions. The caller holds the repository lock.
func (m *loadedModel) configure(cfg Config, discovered discover.Model, id modelID) {
	m.id = id
	m.queueDelay = queueDelayOf(discovered.MaxQueueDelayMicroseconds)
	m.queueDelaySet = discovered.MaxQueueDelayMicroseconds != nil
	for _, version := range m.versions {
		version.maxBatch = effectiveMaxBatch(version.batchable, discovered.MaxBatchSize)
		version.setRuns(cfg.runs(version.threads, discovered.ParallelRuns))
	}
}

// replace opens the new files while the old sessions serve, and then switches.
// When the new files cannot be loaded, the old sessions stay and the reason is stored.
// They are tried again when the files change.
func (r *Repository) replace(cfg Config, item *loadedModel, discovered discover.Model, id modelID) {
	callWhileLoading(r)
	var opened []*versionSession
	reason, detail := id.reason, ""
	if id.loadable {
		var err error
		opened, err = r.openVersions(cfg, item, discovered)
		if err != nil {
			reason, detail = callerReason(cfg, err), err.Error()
		}
	}
	r.mu.Lock()
	item.id = id
	if len(opened) == 0 {
		item.reason = reason
		item.detail = detail
		item.reloadFailures++
		r.mu.Unlock()
		trimHeap()
		r.note(item.name, Ready)
		return
	}
	old := item.versions
	r.publish(item, opened, discovered)
	r.mu.Unlock()
	r.note(item.name, Ready)
	for _, version := range old {
		version.slot.Lock()
		r.retire(item, []*versionSession{version})
		version.slot.Unlock()
	}
	trimHeap()
}

// publish makes opened the sessions of item. The caller holds the repository lock.
func (r *Repository) publish(item *loadedModel, opened []*versionSession, discovered discover.Model) {
	for i, version := range opened {
		version.dataPath = discovered.Versions[i].DataPath
		version.data = item.id.versions[i].data
		if old, ok := item.lookup(version.version); ok && sameSignature(old, version) {
			version.revision = old.revision
			continue
		}
		r.revisions++
		version.revision = r.revisions
	}
	item.versions = opened
	item.openID = item.id
	item.selected = selectedNames(discovered)
	item.state = Ready
	item.reason = ""
	item.detail = ""
	item.queueDelay = queueDelayOf(discovered.MaxQueueDelayMicroseconds)
	item.queueDelaySet = discovered.MaxQueueDelayMicroseconds != nil
	item.epoch++
	item.opens += uint64(len(opened))
}

func sameSignature(a, b *versionSession) bool {
	same := func(x, y ort.TensorInfo) bool {
		return x.Name == y.Name && x.ElementType == y.ElementType && slices.Equal(x.Shape, y.Shape)
	}
	return slices.EqualFunc(a.inputs, b.inputs, same) && slices.EqualFunc(a.outputs, b.outputs, same)
}

// reload lets the in-flight run finish, closes that session, and only then loads the new file.
// Calls that arrive while the model is loading receive status 503 and are not run later.
func (r *Repository) reload(cfg Config, item *loadedModel, discovered discover.Model, id modelID) {
	r.mu.Lock()
	item.state = Loading
	item.reason = reasonLoading
	item.detail = ""
	item.selected = selectedNames(discovered)
	old := slices.Clone(item.versions)
	r.mu.Unlock()
	r.note(item.name, Loading)

	callWhileLoading(r)

	for _, version := range old {
		if version == nil {
			continue
		}
		version.slot.Lock()
	}
	defer func() {
		for i := len(old) - 1; i >= 0; i-- {
			if old[i] != nil {
				old[i].slot.Unlock()
			}
		}
	}()

	r.mu.Lock()
	for _, version := range old {
		if version == nil || version.session == nil {
			continue
		}
		_ = version.session.Close()
		version.session = nil
		item.track(version.version, -1)
	}
	item.versions = nil
	r.mu.Unlock()
	trimHeap()

	if !id.loadable {
		r.mu.Lock()
		item.state = Unavailable
		item.reason = id.reason
		item.versions = nil
		item.id = id
		item.haveID = true
		r.mu.Unlock()
		r.note(item.name, Unavailable)
		return
	}

	opened, err := r.openVersions(cfg, item, discovered)
	r.mu.Lock()
	item.id = id
	item.haveID = true
	if err != nil {
		item.versions = nil
		item.state = Unavailable
		item.reason = callerReason(cfg, err)
		item.detail = err.Error()
		r.mu.Unlock()
		r.note(item.name, Unavailable)
		return
	}
	r.publish(item, opened, discovered)
	r.mu.Unlock()
	r.note(item.name, Ready)
}

// remove drops a model that is no longer in the models root.
// The in-flight run finishes, the session is closed, and a later call is status 404.
func (r *Repository) remove(name string) {
	r.mu.Lock()
	item := r.models[name]
	if item == nil {
		r.mu.Unlock()
		return
	}
	old := slices.Clone(item.versions)
	delete(r.models, name)
	r.order = slices.DeleteFunc(r.order, func(existing string) bool { return existing == name })
	r.mu.Unlock()

	for _, version := range old {
		if version == nil {
			continue
		}
		version.slot.Lock()
	}
	for _, version := range old {
		if version == nil || version.session == nil {
			continue
		}
		_ = version.session.Close()
		version.session = nil
	}
	for i := len(old) - 1; i >= 0; i-- {
		if old[i] != nil {
			old[i].slot.Unlock()
		}
	}
	trimHeap()
}

// track records how many sessions of one version are open.
// The caller holds the repository lock.
func (m *loadedModel) track(version string, delta int) {
	if m.live == nil {
		m.live = make(map[string]int)
		m.high = make(map[string]int)
	}
	next := m.live[version] + delta
	if next < 0 {
		next = 0
	}
	m.live[version] = next
	if next > m.high[version] {
		m.high[version] = next
	}
}

func (r *Repository) modelNames() []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.order)
}

func (r *Repository) epoch(name string) uint64 {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item := r.models[name]
	if item == nil {
		return 0
	}
	return item.epoch
}

func (r *Repository) opens(name string) uint64 {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item := r.models[name]
	if item == nil {
		return 0
	}
	return item.opens
}

func (r *Repository) openHigh(name, version string) int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item := r.models[name]
	if item == nil || item.high == nil {
		return 0
	}
	return item.high[version]
}

func (r *Repository) openNow(name string) int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item := r.models[name]
	if item == nil {
		return 0
	}
	n := 0
	for _, version := range item.versions {
		if version != nil && version.session != nil {
			n++
		}
	}
	return n
}

func (r *Repository) fileIdentity(name, version string) (onnx, data fileID, ok bool) {
	if r == nil {
		return fileID{}, fileID{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item := r.models[name]
	if item == nil || !item.haveID {
		return fileID{}, fileID{}, false
	}
	for _, itemVersion := range item.id.versions {
		if itemVersion.version == version {
			return itemVersion.onnx, itemVersion.data, true
		}
	}
	return fileID{}, fileID{}, false
}
