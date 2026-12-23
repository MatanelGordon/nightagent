package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// unsyncedQueueWrites makes every queue write do its rename and then fail, as
// one does when the folder cannot be synced after the rename.
func unsyncedQueueWrites(t *testing.T) {
	t.Helper()
	save := writeQueue
	t.Cleanup(func() { writeQueue = save })
	writeQueue = func(s *settings, q *queueState) error {
		if err := saveQueue(s, q); err != nil {
			return err
		}
		return fmt.Errorf("%w: injected", errUnsynced)
	}
}

// restartQueue closes e and opens the queue of s again, with real writes.
func restartQueue(t *testing.T, e *engine, s *settings) *engine {
	t.Helper()
	e.close()
	next, err := newEngine(s)
	must(t, err)
	t.Cleanup(next.close)
	return next
}

func queuedBytes(t *testing.T, e *engine) [][]byte {
	t.Helper()
	items, err := e.queuePrompts()
	if err != nil {
		t.Fatalf("the queue cannot run: %v", err)
	}
	var raws [][]byte
	for _, item := range items {
		raws = append(raws, item.Raw)
	}
	return raws
}

func TestQueueStoreUnsynced(t *testing.T) {
	t.Run("atomic says the file is in place", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads a folder without its read permission")
		}
		dir := filepath.Join(t.TempDir(), "write-only")
		must(t, os.Mkdir(dir, 0700))
		path := filepath.Join(dir, "state.json")
		write(t, path, "old")
		// Without the read permission the folder can take the rename but cannot be opened to sync it.
		must(t, os.Chmod(dir, 0300))
		t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
		err := atomic(path, []byte("new"), 0600)
		must(t, os.Chmod(dir, 0700))
		if !errors.Is(err, errUnsynced) {
			t.Fatalf("a sync that failed after the rename gave %v", err)
		}
		if got, _ := os.ReadFile(path); string(got) != "new" {
			t.Fatalf("the renamed file holds %q", got)
		}
	})

	t.Run("add keeps the new copy", func(t *testing.T) {
		for _, powerLoss := range []bool{false, true} {
			t.Run(fmt.Sprintf("power loss %t", powerLoss), func(t *testing.T) {
				s := quietSettings(t, nil)
				e := idleEngine(t, s)
				before, err := os.ReadFile(queuePath(s))
				must(t, err)
				unsyncedQueueWrites(t)
				queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload("first.md", "First text", `"new_chain":true`)), http.StatusInternalServerError, "")
				if e.queueFault == nil {
					t.Fatal("a queue whose write may not last was not faulted")
				}
				queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusServiceUnavailable, "queue_unavailable")
				if powerLoss {
					write(t, queuePath(s), string(before))
				}
				writeQueue = saveQueue
				e = restartQueue(t, e, s)
				raws := queuedBytes(t, e)
				switch {
				case powerLoss && len(raws) != 0:
					t.Fatalf("the queue from before the write runs %q", raws)
				case !powerLoss && (len(raws) != 1 || string(raws[0]) != "First text"):
					t.Fatalf("the queue that was written runs %q", raws)
				}
				if leftovers := queueLeftoverNames(t, s); len(leftovers) != len(e.queue.Entries) {
					t.Fatalf("folders after the restart: %v", leftovers)
				}
			})
		}
	})

	t.Run("replace keeps both copies", func(t *testing.T) {
		for _, powerLoss := range []bool{false, true} {
			t.Run(fmt.Sprintf("power loss %t", powerLoss), func(t *testing.T) {
				s := quietSettings(t, nil)
				e := idleEngine(t, s)
				response, body := queuePost(t, e, queueUpload("doc.md", "Old text", `"new_chain":true`))
				id := queuePostedID(t, response, body)
				before, err := os.ReadFile(queuePath(s))
				must(t, err)
				unsyncedQueueWrites(t)
				queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+id, `{"content":"New text"}`), http.StatusInternalServerError, "")
				if powerLoss {
					write(t, queuePath(s), string(before))
				}
				writeQueue = saveQueue
				e = restartQueue(t, e, s)
				want := "New text"
				if powerLoss {
					want = "Old text"
				}
				if raws := queuedBytes(t, e); len(raws) != 1 || string(raws[0]) != want {
					t.Fatalf("after the restart the queue runs %q, want %q", raws, want)
				}
				if leftovers := queueLeftoverNames(t, s); len(leftovers) != 1 {
					t.Fatalf("folders after the restart: %v", leftovers)
				}
			})
		}
	})

	t.Run("the start keeps both copies until a sync works", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		response, body := queuePost(t, e, queueUpload("doc.md", "Old text", `"new_chain":true`))
		id := queuePostedID(t, response, body)
		unsyncedQueueWrites(t)
		queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+id, `{"content":"New text"}`), http.StatusInternalServerError, "")
		writeQueue = saveQueue
		sync := syncQueueFolder
		t.Cleanup(func() { syncQueueFolder = sync })
		syncQueueFolder = func(string) error { return errors.New("sync failed") }
		e = restartQueue(t, e, s)
		if leftovers := queueLeftoverNames(t, s); len(leftovers) != 2 {
			t.Fatalf("a start that could not sync removed a copy: %v", leftovers)
		}
		syncQueueFolder = sync
		e = restartQueue(t, e, s)
		if leftovers := queueLeftoverNames(t, s); len(leftovers) != 1 {
			t.Fatalf("a start that synced kept %v", leftovers)
		}
		if raws := queuedBytes(t, e); len(raws) != 1 || !bytes.Equal(raws[0], []byte("New text")) {
			t.Fatalf("the queue runs %q", raws)
		}
	})
}

// queueLeftoverNames lists the folders in the queue folder.
func queueLeftoverNames(t *testing.T, s *settings) []string {
	t.Helper()
	entries, err := os.ReadDir(queueDir(s))
	must(t, err)
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	return names
}
