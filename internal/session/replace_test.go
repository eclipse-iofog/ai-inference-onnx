//go:build cgo

package session

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testReplace(t *testing.T) {
	t.Run("held", testReplaceHeld)
	t.Run("broken file", testReplaceBroken)
	t.Run("broken config", testReplaceBrokenConfig)
	t.Run("settings", testReplaceSettings)
	t.Run("parallel runs", testReplaceRuns)
	t.Run("threads", testReplaceThreads)
	t.Run("signature", testReplaceSignature)
	t.Run("version", testReplaceVersion)
	t.Run("data in place", testReplaceDataInPlace)
	t.Run("data in place with a broken config", testReplaceDataBrokenConfig)
	t.Run("withdrawn", testReplaceWithdrawn)
	t.Run("under load", testReplaceUnderLoad)
}

// loadFirst loads one model and returns a function that reads the changed files once.
func loadFirst(t *testing.T) (*Repository, string, func()) {
	t.Helper()
	root := t.TempDir()
	cfg := testConfig(root, t.TempDir())
	cfg.CloseFirst = false
	onnx := copyAdd(t, root, "add")
	repo := loadCfg(t, cfg)
	w := startWatch(t, repo, cfg, time.Hour, time.Hour)
	return repo, onnx, func() {
		t.Helper()
		if err := w.Scan(); err != nil {
			t.Fatal(err)
		}
	}
}

func requireAdd(t *testing.T, repo *Repository) {
	t.Helper()
	out := runAdd(t, repo, "", float32Bytes(1, 1, 1, 1, 1, 1), float32Bytes(2, 2, 2, 2, 2, 2))
	assertThrees(t, out.Buffer.Data)
	repo.Release(out)
}

func testReplaceHeld(t *testing.T) {
	repo, onnx, scan := loadFirst(t)
	revision := repo.Catalog()[0].Versions[0].Revision
	release, done := startHeld(t, repo, "add", float32Bytes(1, 1, 1, 1, 1, 1), float32Bytes(2, 2, 2, 2, 2, 2))
	rewriteFile(t, onnx, committedModel(t), statFile(onnx))
	setWhileLoading(func(repo *Repository) {
		if got := repo.Admit("add", ""); !got.Proceed() {
			t.Errorf("admission while the new model loads %+v", got)
		}
	})
	t.Cleanup(func() { setWhileLoading(nil) })
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		scan()
	}()
	deadline := time.Now().Add(5 * time.Second)
	for repo.epoch("add") != 2 {
		if time.Now().After(deadline) {
			t.Fatal("the switch waited for the old run")
		}
		time.Sleep(time.Millisecond)
	}
	requireAdd(t, repo)
	select {
	case <-finished:
		t.Fatal("the old session was closed during its run")
	default:
	}
	release()
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	assertThrees(t, got.out[0].Buffer.Data)
	repo.Release(got.out[0])
	<-finished
	if repo.openNow("add") != 1 || repo.openHigh("add", "1") != 2 || repo.Catalog()[0].Versions[0].Revision != revision {
		t.Fatalf("open %d high %d revision %d", repo.openNow("add"), repo.openHigh("add", "1"), repo.Catalog()[0].Versions[0].Revision)
	}
}

func testReplaceBroken(t *testing.T) {
	repo, onnx, scan := loadFirst(t)
	rewriteFile(t, onnx, []byte("not an onnx model"), statFile(onnx))
	for range 2 {
		// The second pass finds the same files and doesn't try them again.
		scan()
		model := repo.Catalog()[0]
		if model.State != Ready || model.Reason == "" || model.ReloadFailures != 1 || strings.Contains(model.Reason, filepath.Dir(onnx)) {
			t.Fatalf("%+v", model)
		}
		requireAdd(t, repo)
	}
	rewriteFile(t, onnx, committedModel(t), statFile(onnx))
	scan()
	if model := repo.Catalog()[0]; model.State != Ready || model.Reason != "" || model.Detail != "" || repo.epoch("add") != 2 {
		t.Fatalf("%+v epoch %d", model, repo.epoch("add"))
	}
	requireAdd(t, repo)
}

func testReplaceBrokenConfig(t *testing.T) {
	repo, onnx, scan := loadFirst(t)
	file := filepath.Join(filepath.Dir(onnx), "config.pbtxt")
	writeFile(t, file, []byte("max_batch_size: {"))
	scan()
	if model := repo.Catalog()[0]; model.State != Ready || !strings.Contains(model.Reason, "config.pbtxt") || len(model.Versions) != 1 {
		t.Fatalf("%+v", model)
	}
	requireAdd(t, repo)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	scan()
	if model := repo.Catalog()[0]; model.Reason != "" || repo.opens("add") != 1 {
		t.Fatalf("%+v opens %d", model, repo.opens("add"))
	}
}

func testReplaceSettings(t *testing.T) {
	repo, onnx, scan := loadFirst(t)
	rewriteFile(t, onnx, batchLeading, statFile(onnx))
	scan()
	if got := findModel(t, repo, "add").Versions[0]; !got.Batchable || got.MaxBatchSize != 1 {
		t.Fatalf("%+v", got)
	}
	file := filepath.Join(filepath.Dir(onnx), "config.pbtxt")
	writeFile(t, file, []byte("max_batch_size: 8\ndynamic_batching { max_queue_delay_microseconds: 900 }\n"))
	scan()
	model := findModel(t, repo, "add")
	if model.Versions[0].MaxBatchSize != 8 || model.QueueDelayMicroseconds != 900 || repo.opens("add") != 2 {
		t.Fatalf("%+v opens %d", model, repo.opens("add"))
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	scan()
	model = findModel(t, repo, "add")
	if model.Versions[0].MaxBatchSize != 1 || repo.Catalog()[0].QueueDelaySet || repo.opens("add") != 2 {
		t.Fatalf("%+v opens %d", model, repo.opens("add"))
	}
}

func testReplaceRuns(t *testing.T) {
	repo, onnx, scan := loadFirst(t)
	if got := repo.Catalog()[0].Versions[0]; got.ParallelRuns != 1 || got.Threads != 1 {
		t.Fatalf("%+v", got)
	}
	release, done := startHeld(t, repo, "add", float32Bytes(1, 1, 1, 1, 1, 1), float32Bytes(2, 2, 2, 2, 2, 2))
	file := filepath.Join(filepath.Dir(onnx), "config.pbtxt")
	writeFile(t, file, []byte("instance_group [ { count: 2 } ]"))
	scan()
	if got := repo.Catalog()[0].Versions[0]; got.ParallelRuns != 2 || repo.opens("add") != 1 {
		t.Fatalf("%+v opens %d", got, repo.opens("add"))
	}
	// The first run is still active, and a second one can run next to it.
	requireAdd(t, repo)
	release()
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	assertThrees(t, got.out[0].Buffer.Data)
	repo.Release(got.out[0])

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				out, err := repo.Run(context.Background(), "add", "", addInputs(float32Bytes(1, 1, 1, 1, 1, 1), float32Bytes(2, 2, 2, 2, 2, 2)))
				if err != nil {
					t.Error(err)
					return
				}
				if !bytes.Equal(out[0].Buffer.Data, float32Bytes(3, 3, 3, 3, 3, 3)) {
					t.Error("a parallel run returned a wrong result")
				}
				repo.Release(out[0])
			}
		}()
	}
	wg.Wait()
}

func testReplaceThreads(t *testing.T) {
	repo, onnx, scan := loadFirst(t)
	file := filepath.Join(filepath.Dir(onnx), "config.pbtxt")
	writeFile(t, file, []byte(`parameters { key: "intra_op_thread_count" value: { string_value: "2" } }`))
	scan()
	if got := repo.Catalog()[0].Versions[0]; got.Threads != 2 || repo.opens("add") != 2 || repo.openNow("add") != 1 {
		t.Fatalf("%+v opens %d", got, repo.opens("add"))
	}
	requireAdd(t, repo)
}

func requireReplaced(t *testing.T, repo *Repository, version string, revision uint64) {
	t.Helper()
	inputs := addInputs(float32Bytes(1, 1, 1, 1, 1, 1), float32Bytes(2, 2, 2, 2, 2, 2))
	_, err := repo.RunRevision(context.Background(), "add", version, revision, inputs)
	var status *StatusError
	if !errors.As(err, &status) || status.Status != StatusLoading || status.Reason != reasonReplaced {
		t.Fatalf("a call for the old model: %v", err)
	}
}

func testReplaceSignature(t *testing.T) {
	repo, onnx, scan := loadFirst(t)
	before := repo.Catalog()[0].Versions[0].Revision
	rewriteFile(t, onnx, batchLeading, statFile(onnx))
	scan()
	if after := repo.Catalog()[0].Versions[0].Revision; before == 0 || after == before {
		t.Fatalf("revision %d then %d", before, after)
	}
	requireReplaced(t, repo, "1", before)
	requireAdd(t, repo)
}

func testReplaceVersion(t *testing.T) {
	repo, onnx, scan := loadFirst(t)
	before := repo.Catalog()[0].Versions[0].Revision
	writeFile(t, filepath.Join(filepath.Dir(onnx), "2", "model.onnx"), committedModel(t))
	scan()
	if got := repo.Admit("add", ""); got.Version != "2" {
		t.Fatalf("admission %+v", got)
	}
	requireReplaced(t, repo, "1", before)
	if got := repo.Admit("add", "1"); got.Status != StatusMissing {
		t.Fatalf("new call for the old version %+v", got)
	}
}

func testReplaceDataInPlace(t *testing.T) {
	_, onnx, scan := loadFirst(t)
	data := onnx + ".data"
	writeFile(t, data, []byte("external"))
	scan()
	var states []State
	setWhileLoading(func(repo *Repository) { states = append(states, repo.Catalog()[0].State) })
	t.Cleanup(func() { setWhileLoading(nil) })
	// The same file changes, so the old session is closed first.
	rewriteFile(t, data, []byte("external-2"), statFile(data))
	scan()
	// Another file takes its place, so the old session serves.
	next := data + ".new"
	writeFile(t, next, []byte("external-3"))
	if err := os.Rename(next, data); err != nil {
		t.Fatal(err)
	}
	scan()
	if len(states) != 2 || states[0] != Loading || states[1] != Ready {
		t.Fatalf("states %v", states)
	}
}

// The old session may read the overwritten file, so it must not serve, whatever else is wrong with the new files.
func testReplaceDataBrokenConfig(t *testing.T) {
	repo, onnx, scan := loadFirst(t)
	data := onnx + ".data"
	writeFile(t, data, []byte("external"))
	scan()
	writeFile(t, filepath.Join(filepath.Dir(onnx), "config.pbtxt"), []byte("max_batch_size: {"))
	scan()
	requireAdd(t, repo)
	rewriteFile(t, data, []byte("external-2"), statFile(data))
	scan()
	assertUnavailable(t, repo, "add", "config.pbtxt")
}

func testReplaceWithdrawn(t *testing.T) {
	repo, onnx, scan := loadFirst(t)
	if err := os.Remove(onnx); err != nil {
		t.Fatal(err)
	}
	scan()
	assertUnavailable(t, repo, "add", "no ONNX model")
	if repo.sessionsOpen() != 0 {
		t.Fatalf("sessions %d", repo.sessionsOpen())
	}
}

func testReplaceUnderLoad(t *testing.T) {
	repo, onnx, scan := loadFirst(t)
	revision := repo.Catalog()[0].Versions[0].Revision
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			inputs := addInputs(float32Bytes(1, 1, 1, 1, 1, 1), float32Bytes(2, 2, 2, 2, 2, 2))
			for {
				select {
				case <-stop:
					return
				default:
				}
				outputs, err := repo.RunRevision(context.Background(), "add", "1", revision, inputs)
				if err != nil {
					t.Errorf("call during a replacement: %v", err)
					return
				}
				repo.Release(outputs[0])
			}
		}()
	}
	for i := range 40 {
		content := committedModel(t)
		if i%4 == 3 {
			content = []byte("not an onnx model")
		}
		rewriteFile(t, onnx, content, statFile(onnx))
		scan()
	}
	close(stop)
	wg.Wait()
	if repo.epoch("add") != 31 || repo.sessionsOpen() != 1 {
		t.Fatalf("epoch %d sessions %d", repo.epoch("add"), repo.sessionsOpen())
	}
}
