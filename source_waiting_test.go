package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSourceWaiting(t *testing.T) {
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	memory := newMemorySource(sourceConfig{ID: "remote", Kind: "memory", Enabled: true, Timeout: time.Second, Fields: map[string]any{}})
	e := withSources(t, s, memory)
	ctx := context.Background()
	must(t, memory.Put(ctx, "work.md", []byte("# Remote\nOld"), false))
	must(t, memory.PutFile(ctx, "work.md", "data.txt", bytes.NewBufferString("old context"), 1024))

	items, err := e.waitingFiles(ctx, "remote")
	must(t, err)
	if len(items) != 1 || items[0].Name != "work.md" || items[0].Title != "Remote" || items[0].Files == nil {
		t.Fatalf("waiting files = %+v", items)
	}
	raw, entry, err := e.readWaiting(ctx, "remote", "work.md")
	must(t, err)
	if string(raw) != "# Remote\nOld" || entry.Name != "work.md" || entry.Digest == "" {
		t.Fatalf("read = %q, %+v", raw, entry)
	}

	t.Run("source IO does not hold engine lock", func(t *testing.T) {
		release := make(chan struct{})
		reached := make(chan struct{}, 1)
		memory.mu.Lock()
		memory.slow, memory.reached = release, reached
		memory.mu.Unlock()
		done := make(chan error, 1)
		go func() {
			_, err := e.waitingFiles(ctx, "remote")
			done <- err
		}()
		select {
		case <-reached:
		case <-time.After(5 * time.Second):
			t.Fatal("source call did not start")
		}
		if !e.mu.TryLock() {
			close(release)
			t.Fatal("source listing holds engine.mu")
		}
		e.mu.Unlock()
		close(release)
		must(t, <-done)
		memory.mu.Lock()
		memory.slow, memory.reached = nil, nil
		memory.mu.Unlock()
	})

	memory.mu.Lock()
	memory.down = true
	memory.mu.Unlock()
	if _, err := e.waitingFiles(ctx, "remote"); !errors.Is(err, errSourceUnavailable) {
		t.Fatalf("down source = %v", err)
	}
	if _, _, err := e.readWaiting(ctx, "gone", "work.md"); !errors.Is(err, errSourceGone) {
		t.Fatalf("gone source = %v", err)
	}
}

func TestSourceWaitingQueue(t *testing.T) {
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	memory := newMemorySource(sourceConfig{ID: "remote", Kind: "memory", Enabled: true, Timeout: time.Second, Fields: map[string]any{}})
	e := withSources(t, s, memory)
	ctx := context.Background()
	must(t, memory.Put(ctx, "work.md", []byte("# Remote\nOld"), false))
	must(t, memory.PutFile(ctx, "work.md", "data.txt", bytes.NewBufferString("old context"), 1024))

	waiting := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue/waiting?source=remote", ""), http.StatusOK, "")
	if waiting["source"] != "remote" || len(waiting["items"].([]any)) != 1 {
		t.Fatalf("remote waiting list = %v", waiting)
	}
	response, body := queuePost(t, e, `{"file":"work.md","source":"remote","new_chain":true}`)
	id := queuePostedID(t, response, body)
	entry := body["entry"].(map[string]any)
	if entry["source"] != "remote" || entry["file"] != "work.md" || entry["files"] == nil {
		t.Fatalf("queued source entry = %v", entry)
	}

	must(t, memory.Put(ctx, "work.md", []byte("# Remote\nNew"), true))
	must(t, memory.PutFile(ctx, "work.md", "data.txt", bytes.NewBufferString("new context"), 1024))
	detail := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue/"+id, ""), http.StatusOK, "")
	if detail["content"] != "# Remote\nOld" {
		t.Fatalf("queued content changed with source: %v", detail)
	}
	queuedFile := filepath.Join(queueDir(s), id, "files", "data.txt")
	queuedRaw, err := os.ReadFile(queuedFile)
	must(t, err)
	if got := string(queuedRaw); got != "old context" {
		t.Fatalf("queued file = %q", got)
	}

	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", `{"file":"work.md","source":"gone","new_chain":true}`), http.StatusConflict, "source_gone")
	memory.mu.Lock()
	memory.down = true
	memory.mu.Unlock()
	unavailable := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", `{"file":"work.md","source":"remote","new_chain":true}`), http.StatusServiceUnavailable, "source_unavailable")
	if unavailable["retryable"] != true {
		t.Fatalf("source_unavailable is not retryable: %v", unavailable)
	}
}

// staleListSource lists one file more than it holds: a file that went away
// after the listing was read.
type staleListSource struct{ *memorySource }

func (s staleListSource) List(ctx context.Context) ([]sourceEntry, error) {
	items, err := s.memorySource.List(ctx)
	return append(items, sourceEntry{Name: "gone.md"}), err
}

// A file that is gone is no draft: the list leaves it out.
func TestSourceWaitingLeavesOutGoneFile(t *testing.T) {
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	memory := newMemorySource(sourceConfig{ID: "remote", Kind: "memory", Enabled: true, Timeout: time.Second, Fields: map[string]any{}})
	e := withSources(t, s, staleListSource{memory})
	must(t, memory.Put(context.Background(), "kept.md", []byte("Kept"), false))
	items, err := e.waitingFiles(context.Background(), "remote")
	must(t, err)
	if len(items) != 1 || items[0].Name != "kept.md" {
		t.Fatalf("waiting files = %+v", items)
	}
}
