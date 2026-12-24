package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type delayedFolderSource struct {
	source
	delay time.Duration
}

func (s delayedFolderSource) List(ctx context.Context) ([]sourceEntry, error) {
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return s.source.List(ctx)
}

func TestSourcesFolderClaims(t *testing.T) {
	t.Run("two engines take one shared prompt once", func(t *testing.T) {
		root := t.TempDir()
		must(t, os.Mkdir(filepath.Join(root, "inbox"), 0750))
		write(t, filepath.Join(root, "inbox", "1a-once.md"), "Once")
		first, firstSource := folderClaimEngine(t, root)
		second, secondSource := folderClaimEngine(t, root)
		first.sources.Store(replaceTestSource(first.currentSources(), delayedFolderSource{source: firstSource, delay: 50 * time.Millisecond}))
		second.sources.Store(replaceTestSource(second.currentSources(), delayedFolderSource{source: secondSource, delay: 50 * time.Millisecond}))

		type result struct {
			run *run
			err error
		}
		ready := make(chan struct{})
		results := make(chan result, 2)
		var waiting sync.WaitGroup
		waiting.Add(2)
		start := func(e *engine) {
			waiting.Done()
			<-ready
			e.mu.Lock()
			r, err := e.trigger("manual", time.Now())
			e.mu.Unlock()
			results <- result{run: r, err: err}
		}
		go start(first)
		go start(second)
		waiting.Wait()
		close(ready)

		runs, refused := 0, 0
		for i := 0; i < 2; i++ {
			got := <-results
			if got.err == nil {
				runs++
				if got.run == nil || len(got.run.Steps) != 1 {
					t.Fatalf("winning run = %+v", got.run)
				}
			} else {
				refused++
			}
		}
		if runs != 1 || refused != 1 {
			t.Fatalf("two engines made %d runs and %d refusals", runs, refused)
		}
		if _, err := os.Stat(filepath.Join(root, "inbox", "1a-once.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("shared prompt stayed: %v", err)
		}
	})

	t.Run("ledger prevents a second run and retries removal", func(t *testing.T) {
		root := t.TempDir()
		inbox := filepath.Join(root, "inbox")
		must(t, os.Mkdir(inbox, 0750))
		write(t, filepath.Join(inbox, "1a-kept.md"), "Kept")
		e, _ := folderClaimEngine(t, root)
		original := removeTakenPromptAndFiles
		blocked := true
		removeTakenPromptAndFiles = func(f *folderSource, ctx context.Context, name string) error {
			if blocked {
				return os.ErrPermission
			}
			return original(f, ctx, name)
		}
		t.Cleanup(func() { removeTakenPromptAndFiles = original })
		e.mu.Lock()
		first, err := e.trigger("manual", time.Now())
		e.mu.Unlock()
		must(t, err)
		if first == nil || len(first.Steps) != 1 {
			t.Fatalf("first run = %+v", first)
		}
		first.Finished = time.Now()
		ledger := filepath.Join(e.s.folder("results"), ".sources", "shared", "taken.json")
		if raw, err := os.ReadFile(ledger); err != nil || len(raw) == 0 {
			t.Fatalf("ledger = %q, %v", raw, err)
		}
		blocked = false
		e.mu.Lock()
		_, err = e.trigger("manual", time.Now().Add(time.Minute))
		e.mu.Unlock()
		var start *startError
		if !errors.As(err, &start) || start.Reason != "nothing" {
			t.Fatalf("second start = %#v", err)
		}
		if _, err := os.Stat(filepath.Join(inbox, "1a-kept.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("ledger retry did not remove the exact prompt: %v", err)
		}
	})

	t.Run("changed object runs again", func(t *testing.T) {
		root := t.TempDir()
		inbox := filepath.Join(root, "inbox")
		must(t, os.Mkdir(inbox, 0750))
		path := filepath.Join(inbox, "1a-changed.md")
		write(t, path, "Before")
		e, _ := folderClaimEngine(t, root)
		original := removeTakenPromptAndFiles
		blocked := true
		removeTakenPromptAndFiles = func(f *folderSource, ctx context.Context, name string) error {
			if blocked {
				return os.ErrPermission
			}
			return original(f, ctx, name)
		}
		t.Cleanup(func() { removeTakenPromptAndFiles = original })
		first, err := triggered(e, "manual")
		must(t, err)
		first.Finished = time.Now()
		blocked = false
		write(t, path, "After")
		e.mu.Lock()
		second, err := e.trigger("manual", time.Now().Add(time.Minute))
		e.mu.Unlock()
		must(t, err)
		archived, readErr := os.ReadFile(filepath.Join(e.s.folder("archive"), second.ID, second.Steps[0].Name))
		if len(second.Steps) != 1 || readErr != nil || string(archived) != "After" {
			t.Fatalf("changed run = %+v", second)
		}
	})

	t.Run("committed claim survives crash before finish", func(t *testing.T) {
		root := t.TempDir()
		inbox := filepath.Join(root, "inbox")
		must(t, os.Mkdir(inbox, 0750))
		write(t, filepath.Join(inbox, "1a-once.md"), "Once")
		e, src := folderClaimEngine(t, root)
		start := sourceStart{Token: "committed", Instance: "one", Trigger: "manual"}
		lease, err := src.Begin(context.Background(), start)
		must(t, err)
		entry := folderClaimEntry(t, src, "1a-once.md")
		_, err = claimCollectedSource(context.Background(), src, lease, []sourceEntry{entry})
		must(t, err)
		closeFolderLock(lease.state.(*folderLease).lock)

		reopened, err := openFolderSource(src.Config(), sourceEnv{Settings: e.s, StateDir: filepath.Join(e.s.folder("results"), ".sources", "shared")})
		must(t, err)
		next, err := reopened.Begin(context.Background(), sourceStart{Token: "next", Instance: "one", Committed: map[string]bool{"committed": true}})
		must(t, err)
		reopened.Finish(context.Background(), next, false, nil)
		if _, err := os.Stat(filepath.Join(inbox, "1a-once.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("committed prompt survived crash recovery: %v", err)
		}
	})

	t.Run("changed files are not removed", func(t *testing.T) {
		root := t.TempDir()
		inbox := filepath.Join(root, "inbox")
		must(t, os.Mkdir(inbox, 0750))
		name := "1a-files.md"
		write(t, filepath.Join(inbox, name), "Files")
		files := filepath.Join(inbox, filesFolder(name))
		must(t, os.Mkdir(files, 0750))
		path := filepath.Join(files, "note.txt")
		write(t, path, "before")
		_, src := folderClaimEngine(t, root)
		lease, err := src.Begin(context.Background(), sourceStart{Token: "files", Instance: "one"})
		must(t, err)
		entry := folderClaimEntry(t, src, name)
		_, err = claimCollectedSource(context.Background(), src, lease, []sourceEntry{entry})
		must(t, err)
		write(t, path, "after")

		left := src.Finish(context.Background(), lease, true, []sourceEntry{entry})
		if len(left) != 1 || left[0].Why != "changed" {
			t.Fatalf("changed files result = %+v", left)
		}
		if raw, err := os.ReadFile(path); err != nil || string(raw) != "after" {
			t.Fatalf("changed files were removed: %q, %v", raw, err)
		}
		if _, err := os.Stat(filepath.Join(inbox, name)); err != nil {
			t.Fatalf("prompt with changed files was removed: %v", err)
		}
	})
}

func folderClaimEntry(t *testing.T, src source, name string) sourceEntry {
	t.Helper()
	entries, err := src.List(context.Background())
	must(t, err)
	for _, entry := range entries {
		if entry.Name == name {
			_, current, err := src.Read(context.Background(), entry)
			must(t, err)
			return current
		}
	}
	t.Fatalf("source entry %s not found", name)
	return sourceEntry{}
}

func folderClaimEngine(t *testing.T, root string) (*engine, source) {
	t.Helper()
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	e := idleEngine(t, s)
	config := sourceConfig{
		ID: "shared", Kind: "folder", Enabled: true, ScheduleByName: true,
		Snapshot: "move", Timeout: time.Second,
		Fields: map[string]any{"path": root, "inbox": "inbox", "outputs": ""},
	}
	src, err := openFolderSource(config, sourceEnv{Settings: s, StateDir: filepath.Join(s.folder("results"), ".sources", "shared")})
	must(t, err)
	e.sources.Store(replaceTestSource(e.currentSources(), src))
	return e, src
}

func replaceTestSource(current *sourceSet, src source) *sourceSet {
	next := &sourceSet{list: append([]source(nil), current.list...), byID: map[string]source{}}
	for id, existing := range current.byID {
		next.byID[id] = existing
	}
	for i, existing := range next.list {
		if existing.Config().ID == src.Config().ID {
			next.list[i] = src
			next.byID[src.Config().ID] = src
			return next
		}
	}
	next.list = append(next.list, src)
	next.byID[src.Config().ID] = src
	return next
}
