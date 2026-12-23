package main

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func addedQueueEntry(n int, name, chain string, raw []byte, after ...string) queueEntry {
	return queueEntry{
		ID: fmt.Sprintf("%016x", n), Name: name, Chain: chain, After: after,
		Digest: digest(raw), Bytes: int64(len(raw)), Added: time.Now().UTC(), From: "upload", Title: promptTitle(raw),
	}
}

func TestQueueStore(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	raw := []byte("First prompt\r\n")
	entry := addedQueueEntry(1, "first.md", "a", raw)
	staged, err := queueStage(s, raw)
	must(t, err)
	next, err := queueWith(e.queue, entry)
	must(t, err)
	if err = e.queueCommit(next, map[string]string{entry.ID: staged}); err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(filepath.Join(queueDir(s), entry.ID, "prompt.md"))
	if err != nil || !bytes.Equal(stored, raw) || e.queue.Entries[0].ID != entry.ID {
		t.Fatalf("stored %q (%v), state %+v", stored, err, e.queue)
	}

	t.Run("replace", func(t *testing.T) {
		replacement := []byte("Replacement")
		staged, err := queueStage(s, replacement)
		must(t, err)
		next := cloneQueueForTest(e.queue)
		next.Entries[0].Digest = digest(replacement)
		next.Entries[0].Bytes = int64(len(replacement))
		next.Entries[0].Title = promptTitle(replacement)
		if err = e.queueReplace(next, entry.ID, staged); err != nil {
			t.Fatal(err)
		}
		stored, err := os.ReadFile(filepath.Join(queueDir(s), entry.ID, "prompt.md"))
		if err != nil || !bytes.Equal(stored, replacement) {
			t.Fatalf("replacement %q (%v)", stored, err)
		}
	})

	t.Run("save fails", func(t *testing.T) {
		before := cloneQueueForTest(e.queue)
		raw := []byte("Never committed")
		entry := addedQueueEntry(2, "second.md", "b", raw)
		staged, err := queueStage(s, raw)
		must(t, err)
		next, err := queueWith(e.queue, entry)
		must(t, err)
		save := writeQueue
		t.Cleanup(func() { writeQueue = save })
		writeQueue = func(*settings, *queueState) error { return errors.New("disk full") }
		if err = e.queueCommit(next, map[string]string{entry.ID: staged}); err == nil {
			t.Fatal("failed write succeeded")
		}
		if len(e.queue.Entries) != len(before.Entries) || e.queue.Entries[0].ID != before.Entries[0].ID || e.queue.Entries[0].Digest != before.Entries[0].Digest {
			t.Fatalf("memory changed: %+v", e.queue)
		}
		if _, err = os.Stat(filepath.Join(queueDir(s), entry.ID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("live folder stayed: %v", err)
		}
		if _, err = os.Stat(staged); err != nil {
			t.Fatalf("staging was not restored: %v", err)
		}
	})

	t.Run("replace rollback", func(t *testing.T) {
		before, err := os.ReadFile(filepath.Join(queueDir(s), entry.ID, "prompt.md"))
		must(t, err)
		staged, err := queueStage(s, []byte("Bad replacement"))
		must(t, err)
		next := cloneQueueForTest(e.queue)
		next.Entries[0].Digest = digest([]byte("Bad replacement"))
		save := writeQueue
		t.Cleanup(func() { writeQueue = save })
		writeQueue = func(*settings, *queueState) error { return errors.New("read only") }
		if err = e.queueReplace(next, entry.ID, staged); err == nil {
			t.Fatal("failed replacement succeeded")
		}
		after, err := os.ReadFile(filepath.Join(queueDir(s), entry.ID, "prompt.md"))
		if err != nil || !bytes.Equal(after, before) {
			t.Fatalf("old prompt was not restored: %q (%v)", after, err)
		}
	})

	t.Run("all or nothing", func(t *testing.T) {
		q := cloneQueueForTest(e.queue)
		staged := map[string]string{}
		for n := 3; n <= 5; n++ {
			raw := []byte(fmt.Sprintf("Prompt %d", n))
			entry := addedQueueEntry(n, fmt.Sprintf("%d.md", n), string(rune('a'+n)), raw)
			var err error
			q, err = queueWith(q, entry)
			must(t, err)
			staged[entry.ID], err = queueStage(s, raw)
			must(t, err)
		}
		rename := renameQueue
		t.Cleanup(func() { renameQueue = rename })
		moves := 0
		renameQueue = func(old, next string) error {
			moves++
			if moves == 2 {
				return errors.New("rename failed")
			}
			return os.Rename(old, next)
		}
		if err := e.queueCommit(q, staged); err == nil {
			t.Fatal("partial commit succeeded")
		}
		if len(e.queue.Entries) != 1 {
			t.Fatalf("partial state published: %+v", e.queue.Entries)
		}
		for id, path := range staged {
			if _, err := os.Stat(path); err != nil {
				t.Errorf("%s was not restored to %s: %v", id, path, err)
			}
		}
	})

	t.Run("hourly sweep keeps active staging", func(t *testing.T) {
		staged, err := queueStage(s, []byte("Still being staged"))
		must(t, err)
		e.queueSweep()
		if _, err := os.Stat(staged); err != nil {
			t.Fatalf("active staging was removed: %v", err)
		}
		old := time.Now().Add(-2 * time.Hour)
		must(t, os.Chtimes(staged, old, old))
		e.queueSweep()
		if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("old staging stayed: %v", err)
		}
	})

	t.Run("hourly sweep keeps a new entry", func(t *testing.T) {
		raw := []byte("Committed while the sweep ran")
		entry := addedQueueEntry(6, "sixth.md", "f", raw)
		staged, err := queueStage(s, raw)
		must(t, err)
		// A long import staged it more than an hour before it committed, and the
		// folder keeps that time through the rename.
		old := time.Now().Add(-2 * time.Hour)
		must(t, os.Chtimes(staged, old, old))
		next, err := queueWith(e.queue, entry)
		must(t, err)
		must(t, e.queueCommit(next, map[string]string{entry.ID: staged}))
		e.queueSweep()
		if _, err := os.Stat(filepath.Join(queueDir(s), entry.ID, "prompt.md")); err != nil {
			t.Fatalf("the hourly sweep removed an entry committed after it read the queue: %v", err)
		}
	})

	t.Run("hourly sweep beside a long import", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		stop, swept := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(swept)
			for {
				select {
				case <-stop:
					return
				default:
					e.queueSweep()
				}
			}
		}()
		end := e.queueStagingBegin()
		next, staged := cloneQueueForTest(e.queue), map[string]string{}
		for n := 1; n <= 20; n++ {
			raw := []byte(fmt.Sprintf("Imported %d", n))
			entry := addedQueueEntry(100+n, fmt.Sprintf("import-%d.md", n), "a", raw)
			if n > 1 {
				entry.After = []string{next.Entries[len(next.Entries)-1].ID}
			}
			var err error
			next, err = queueWith(next, entry)
			must(t, err)
			staged[entry.ID], err = queueStage(s, raw)
			must(t, err)
			// The first prompts of a long import were staged over an hour ago.
			old := time.Now().Add(-2 * time.Hour)
			must(t, os.Chtimes(staged[entry.ID], old, old))
		}
		e.mu.Lock()
		err := e.queueCommit(next, staged)
		e.mu.Unlock()
		end()
		close(stop)
		<-swept
		if err != nil {
			t.Fatalf("the sweep broke a long import: %v", err)
		}
		e.queueSweep()
		if _, err := e.queuePrompts(); err != nil {
			t.Fatalf("the sweep removed what a long import committed: %v", err)
		}
	})

	t.Run("hourly sweep keeps a faulted queue", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		item := queuedPrompt(7, "kept.md", "a", "upload", "", "Kept")
		withQueue(t, e, item)
		live := filepath.Join(queueDir(s), item.entry.ID)
		old := time.Now().Add(-2 * time.Hour)
		must(t, os.Chtimes(live, old, old))
		e.mu.Lock()
		e.failQueueState(errors.New("queue.json cannot be read"))
		e.mu.Unlock()
		e.queueSweep()
		if _, err := os.Stat(filepath.Join(live, "prompt.md")); err != nil {
			t.Fatalf("the hourly sweep removed a prompt of a queue that could not be loaded: %v", err)
		}
	})

	t.Run("hourly sweep keeps an earlier copy of a queued entry", func(t *testing.T) {
		old := time.Now().Add(-2 * time.Hour)
		earlier := filepath.Join(queueDir(s), ".removing-"+e.queue.Entries[0].ID+"-1")
		orphan := filepath.Join(queueDir(s), "00000000000000ff")
		for _, folder := range []string{earlier, orphan} {
			must(t, os.MkdirAll(folder, 0700))
			must(t, os.Chtimes(folder, old, old))
		}
		e.queueSweep()
		if _, err := os.Stat(earlier); err != nil {
			t.Fatalf("the hourly sweep removed an earlier copy of a queued entry: %v", err)
		}
		if _, err := os.Stat(orphan); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("an old folder of no entry stayed: %v", err)
		}
		must(t, os.RemoveAll(earlier))
	})

	t.Run("crash", func(t *testing.T) {
		t.Run("after staging", func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			staged, err := queueStage(s, []byte("Staged"))
			must(t, err)
			e.close()
			e, err = newEngine(s)
			must(t, err)
			t.Cleanup(e.close)
			if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("staged folder stayed after restart: %v", err)
			}
		})

		t.Run("after entry rename", func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			entry := addedQueueEntry(89, "renamed.md", "a", []byte("Renamed"))
			staged, err := queueStage(s, []byte("Renamed"))
			must(t, err)
			live := filepath.Join(queueDir(s), entry.ID)
			must(t, os.Rename(staged, live))
			e.close()
			e, err = newEngine(s)
			must(t, err)
			t.Cleanup(e.close)
			if _, err := os.Stat(live); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("uncommitted live folder stayed after restart: %v", err)
			}
		})

		t.Run("missing state keeps a live entry", func(t *testing.T) {
			s := quietSettings(t, nil)
			entry := addedQueueEntry(90, "recover.md", "a", []byte("Recover"))
			must(t, os.MkdirAll(filepath.Join(queueDir(s), entry.ID), 0700))
			write(t, filepath.Join(queueDir(s), entry.ID, "prompt.md"), "Recover")
			e, err := newEngine(s)
			must(t, err)
			t.Cleanup(e.close)
			if e.queueFault == nil {
				t.Fatal("missing queue.json with a live entry did not fault")
			}
			if _, err := os.Stat(filepath.Join(queueDir(s), entry.ID, "prompt.md")); err != nil {
				t.Fatalf("unreferenced prompt was removed: %v", err)
			}
		})

		t.Run("during replace", func(t *testing.T) {
			old, replacement := []byte("Old text\n"), []byte("New text\n")
			for _, point := range []string{"after the old copy moved", "after the new copy moved", "after queue.json"} {
				t.Run(point, func(t *testing.T) {
					s := quietSettings(t, nil)
					e := idleEngine(t, s)
					item := queuedPrompt(93, "replace.md", "a", "upload", "", string(old))
					withQueue(t, e, item)
					staged, err := queueStage(s, replacement)
					must(t, err)
					next := cloneQueueForTest(e.queue)
					next.Entries[0].Digest, next.Entries[0].Bytes = digest(replacement), int64(len(replacement))
					next.Revision = newQueueRevision()
					crashQueueReplace(t, point, func() { _ = e.queueReplace(next, item.entry.ID, staged) })
					e.close()
					e, err = newEngine(s)
					must(t, err)
					t.Cleanup(e.close)
					want := old
					if point == "after queue.json" {
						want = replacement
					}
					items, err := e.queuePrompts()
					if err != nil || len(items) != 1 || !bytes.Equal(items[0].Raw, want) {
						t.Fatalf("after a crash %s the queue runs %v (%v), want %q", point, items, err, want)
					}
					if left, _ := filepath.Glob(filepath.Join(queueDir(s), ".removing-*")); len(left) > 0 {
						t.Fatalf("transaction folders stayed: %v", left)
					}
				})
			}
		})

		t.Run("committed state survives", func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			raw := []byte("Committed")
			entry := addedQueueEntry(91, "committed.md", "a", raw)
			staged, err := queueStage(s, raw)
			must(t, err)
			next, err := queueWith(e.queue, entry)
			must(t, err)
			must(t, e.queueCommit(next, map[string]string{entry.ID: staged}))
			e.close()
			e, err = newEngine(s)
			must(t, err)
			t.Cleanup(e.close)
			if len(e.queue.Entries) != 1 || e.queue.Entries[0].ID != entry.ID {
				t.Fatalf("committed queue did not survive: %+v", e.queue)
			}
		})
	})
}

// errQueueCrash stands for the process dying at one step of a queue change.
var errQueueCrash = errors.New("crash")

// crashQueueReplace runs change and stops it at point, as a crash would: the step
// itself is done, and nothing after it runs, not even the rollback.
func crashQueueReplace(t *testing.T, point string, change func()) {
	t.Helper()
	rename, save := renameQueue, writeQueue
	t.Cleanup(func() { renameQueue, writeQueue = rename, save })
	renames := 0
	renameQueue = func(from, to string) error {
		err := os.Rename(from, to)
		renames++
		if renames == 1 && point == "after the old copy moved" || renames == 2 && point == "after the new copy moved" {
			panic(errQueueCrash)
		}
		return err
	}
	writeQueue = func(s *settings, q *queueState) error {
		err := saveQueue(s, q)
		if point == "after queue.json" {
			panic(errQueueCrash)
		}
		return err
	}
	defer func() {
		renameQueue, writeQueue = rename, save
		if recovered := recover(); recovered != errQueueCrash {
			t.Fatalf("the change did not reach %s: %v", point, recovered)
		}
	}()
	change()
}

func TestQueueLoad(t *testing.T) {
	t.Run("fault", func(t *testing.T) {
		s := quietSettings(t, nil)
		must(t, os.MkdirAll(queueDir(s), 0700))
		write(t, filepath.Join(queueDir(s), "queue.json"), "{not json")
		got := captureEvents(t)
		e := idleEngine(t, s)
		if e.queueFault == nil {
			t.Fatal("bad queue did not fault")
		}
		e.mu.Lock()
		_, err := e.snapshotInbox(time.Now(), "manual")
		e.mu.Unlock()
		var start *startError
		if !errors.As(err, &start) || start.Reason != "error" || !stringsContains(err.Error(), "queue.json") {
			t.Fatalf("start error: %#v", err)
		}
		if len(got.named("queue.state_failed")) != 1 {
			t.Fatalf("state failure events: %+v", got.all())
		}
	})

	t.Run("taken", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		raw := []byte("Taken")
		entry := addedQueueEntry(10, "taken.md", "a", raw)
		staged, err := queueStage(s, raw)
		must(t, err)
		next, err := queueWith(e.queue, entry)
		must(t, err)
		must(t, e.queueCommit(next, map[string]string{entry.ID: staged}))
		_, err = e.createRun(time.Now(), []prompt{{Name: entry.Name, Chain: entry.Chain, Entry: entry.ID, Raw: raw}}, nil, nil, "manual")
		must(t, err)
		e.close()

		e, err = newEngine(s)
		must(t, err)
		t.Cleanup(e.close)
		if len(e.queue.Entries) != 0 {
			t.Fatalf("taken entry stayed: %+v", e.queue.Entries)
		}
		if _, err = os.Stat(filepath.Join(queueDir(s), entry.ID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("taken folder stayed: %v", err)
		}
	})

	t.Run("crash leftovers", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		e.close()
		for _, name := range []string{".staging-left", ".removing-left", "ffffffffffffffff"} {
			must(t, os.MkdirAll(filepath.Join(queueDir(s), name), 0700))
		}
		e, err := newEngine(s)
		must(t, err)
		t.Cleanup(e.close)
		for _, name := range []string{".staging-left", ".removing-left", "ffffffffffffffff"} {
			if _, err := os.Stat(filepath.Join(queueDir(s), name)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s stayed: %v", name, err)
			}
		}
	})
}

func stringsContains(text, part string) bool { return bytes.Contains([]byte(text), []byte(part)) }

func TestQueueBytesExact(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	random := rand.New(rand.NewSource(11873))
	next := cloneQueueForTest(e.queue)
	staged := map[string]string{}
	want := map[string][]byte{}
	for n := 1; n <= 200; n++ {
		raw := make([]byte, 1+random.Intn(128))
		random.Read(raw)
		raw[0] = 'x'
		if n%5 == 0 {
			raw = append([]byte{0xef, 0xbb, 0xbf}, raw...)
		}
		if n%7 == 0 {
			raw = append(raw, '\r', '\n', 0, 0xff)
		}
		name := fmt.Sprintf("%03d.md", n)
		var after []string
		if n > 1 {
			after = []string{next.Entries[len(next.Entries)-1].ID}
		}
		entry := addedQueueEntry(n, name, "a", raw, after...)
		var err error
		next, err = queueWith(next, entry)
		must(t, err)
		staged[entry.ID], err = queueStage(s, raw)
		must(t, err)
		want[name] = slices.Clone(raw)
	}
	must(t, e.queueCommit(next, staged))
	items, err := e.queuePrompts()
	must(t, err)
	r, err := e.createRun(time.Now(), items, nil, nil, "manual")
	must(t, err)
	for name, expected := range want {
		got, err := os.ReadFile(filepath.Join(s.folder("archive"), r.ID, name))
		if err != nil || !bytes.Equal(got, expected) {
			t.Fatalf("%s changed: %q (%v), want %q", name, got, err, expected)
		}
	}
}
