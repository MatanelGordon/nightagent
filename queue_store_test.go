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
		queueSweep(s, e.queue)
		if _, err := os.Stat(staged); err != nil {
			t.Fatalf("active staging was removed: %v", err)
		}
		old := time.Now().Add(-2 * time.Hour)
		must(t, os.Chtimes(staged, old, old))
		queueSweep(s, e.queue)
		if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("old staging stayed: %v", err)
		}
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
		entry := addedQueueEntry(n, name, "a", raw)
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
