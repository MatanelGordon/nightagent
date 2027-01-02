package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The queue can change while a slow source is read. Whatever happens to the
// copy that is queued, the original is removed only once its text is in a run.
func TestSourcesHoldChangesDuringCollection(t *testing.T) {
	entry := func(n int, from, body string) queuedTestPrompt {
		queued := queuedPrompt(n, "queued.md", "queued", from, "1a-held.md", body)
		queued.entry.Source = "remote"
		return queued
	}
	remove := func(t *testing.T, e *engine, id string) {
		_, err := e.queueRemove([]string{id}, false)
		must(t, err)
	}
	for _, test := range []struct {
		name    string
		change  func(*testing.T, *engine, string)
		refused bool // the first start has to be tried again
		stays   bool // the original waits after everything
		runs    int  // how often its text runs
	}{
		{"nothing", func(*testing.T, *engine, string) {}, false, false, 1},
		{"entry removed", remove, true, false, 1},
		{"entry added again", func(t *testing.T, e *engine, id string) {
			remove(t, e, id)
			withQueue(t, e, entry(2, "source", "Held"))
		}, false, false, 1},
		{"entry added again from the history", func(t *testing.T, e *engine, id string) {
			remove(t, e, id)
			withQueue(t, e, entry(2, "history", "Held"))
		}, true, true, 1},
		{"entry added again with another text", func(t *testing.T, e *engine, id string) {
			remove(t, e, id)
			withQueue(t, e, entry(2, "source", "Another"))
		}, true, false, 1},
		{"source removed with its entries", func(t *testing.T, e *engine, id string) {
			remove(t, e, id)
			current := e.currentSources()
			next := &sourceSet{byID: map[string]source{}}
			for _, src := range current.list {
				if src.Config().ID != "remote" {
					next.list, next.byID[src.Config().ID] = append(next.list, src), src
				}
			}
			e.sources.Store(next)
		}, false, true, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
			src := namedMemorySource("remote", 2*time.Second)
			src.prompts["1a-held.md"], src.prompts["2a-other.md"] = []byte("Held"), []byte("Other")
			slow, reached := make(chan struct{}), make(chan struct{}, 1)
			src.slow, src.reached = slow, reached
			// A second source, so that a run is made whatever happens to the first.
			good := namedMemorySource("good", 2*time.Second)
			good.prompts["3a-good.md"] = []byte("Good")
			e := withSources(t, s, src, good)
			e.mu.Lock()
			first := entry(1, "source", "Held")
			withQueue(t, e, first)
			e.mu.Unlock()

			started := make(chan error, 1)
			go func() { _, err := triggered(e, "manual"); started <- err }()
			waitReached(t, reached)
			e.mu.Lock()
			test.change(t, e, first.entry.ID)
			e.mu.Unlock()
			close(slow)
			err := <-started
			var failed *startError
			if refused := errors.As(err, &failed) && failed.Busy; refused != test.refused || err != nil && !refused {
				t.Errorf("first start = %v, want it to be tried again: %t", err, test.refused)
			}
			if test.refused {
				if _, err = triggered(e, "manual"); err != nil {
					t.Fatalf("second start = %v", err)
				}
			}
			ran := 0
			for _, r := range e.runs {
				for _, p := range r.Steps {
					raw, err := os.ReadFile(filepath.Join(s.folder("archive"), r.ID, p.Name))
					must(t, err)
					if string(raw) == "Held" {
						ran++
					}
				}
			}
			src.mu.Lock()
			_, stays := src.prompts["1a-held.md"]
			src.mu.Unlock()
			if ran != test.runs || stays != test.stays {
				t.Fatalf("the text ran %d times and its original stays: %t, want %d and %t", ran, stays, test.runs, test.stays)
			}
		})
	}
}

// sharedInbox is a folder with these prompts that several instances use.
func sharedInbox(t *testing.T, prompts map[string]string) (root, inbox string) {
	t.Helper()
	root = t.TempDir()
	inbox = filepath.Join(root, "inbox")
	must(t, os.Mkdir(inbox, 0750))
	for name, body := range prompts {
		write(t, filepath.Join(inbox, name), body)
	}
	return root, inbox
}

func inboxNames(t *testing.T, inbox string) []string {
	t.Helper()
	entries, err := os.ReadDir(inbox)
	must(t, err)
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func claimFiles(t *testing.T, inbox string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(inbox, ".nightagent-claims-*.json"))
	must(t, err)
	return files
}

// dieAfterCommit starts a run whose process ends once run.json exists.
func dieAfterCommit(t *testing.T, e *engine) {
	t.Helper()
	original := saveNewRun
	defer func() { saveNewRun = original }()
	saveNewRun = func(e *engine, r *run) error {
		must(t, original(e, r))
		return errors.New("the process ends here")
	}
	if _, err := triggered(e, "manual"); err == nil {
		t.Fatal("the start did not end early")
	}
}

func nothingToStart(err error) bool {
	var failed *startError
	return errors.As(err, &failed) && failed.Reason == "nothing"
}

func reopenShared(t *testing.T, e *engine, root string) *engine {
	t.Helper()
	config := e.currentSources().byID["shared"].Config()
	s := e.s
	e.close()
	again := idleEngine(t, s)
	src, err := openFolderSource(config, sourceEnv{Settings: s, StateDir: filepath.Join(s.folder("results"), ".sources", "shared")})
	must(t, err)
	again.sources.Store(replaceTestSource(again.currentSources(), src))
	for _, r := range again.runs {
		r.Finished = time.Now()
	}
	return again
}

func TestSourcesSharedFolderClaims(t *testing.T) {
	t.Run("a run of an instance that died is not run by another", func(t *testing.T) {
		got := captureEvents(t)
		root, inbox := sharedInbox(t, map[string]string{"1a-once.md": "Once"})
		a, _ := folderClaimEngine(t, root)
		b, _ := folderClaimEngine(t, root)
		dieAfterCommit(t, a)
		if _, err := triggered(b, "manual"); !nothingToStart(err) {
			t.Fatalf("the other instance = %v, want nothing to start", err)
		}
		files := claimFiles(t, inbox)
		if len(files) != 1 {
			t.Fatalf("claim files = %q", files)
		}
		last := b.sourceStates["shared"].LastStart
		if last == nil || last.Held != 1 || len(last.HeldBy) != 1 || !strings.Contains(last.HeldBy[0], files[0]) {
			t.Fatalf("last start = %+v, want the claim file named", last)
		}
		named := false
		for _, r := range got.named("source.collected") {
			// A long message is cut, and the temporary folder of the development archive is long.
			_, path, _ := strings.Cut(r.Message, "claim file ")
			shown, cut := strings.CutSuffix(path, "…")
			named = named || path == files[0] || cut && shown != "" && len([]rune(r.Message)) == maxMessageChars && strings.HasPrefix(files[0], shown)
		}
		if !named {
			t.Fatalf("no record names the claim file: %+v", got.named("source.collected"))
		}

		a = reopenShared(t, a, root)
		if _, err := triggered(a, "manual"); !nothingToStart(err) {
			t.Fatalf("the owner = %v, want nothing to start", err)
		}
		if names := inboxNames(t, inbox); len(names) != 0 {
			t.Fatalf("the owner left %q", names)
		}
	})

	t.Run("a prompt put in its place is free", func(t *testing.T) {
		root, inbox := sharedInbox(t, map[string]string{"1a-once.md": "Once"})
		a, _ := folderClaimEngine(t, root)
		b, _ := folderClaimEngine(t, root)
		dieAfterCommit(t, a)
		write(t, filepath.Join(inbox, "1a-once.md"), "Another prompt")
		r, err := triggered(b, "manual")
		must(t, err)
		if len(r.Steps) != 1 {
			t.Fatalf("steps = %+v", r.Steps)
		}
	})

	t.Run("a start that died before its run gives its prompts back", func(t *testing.T) {
		root, _ := sharedInbox(t, map[string]string{"1a-once.md": "Once"})
		a, src := folderClaimEngine(t, root)
		b, _ := folderClaimEngine(t, root)
		instance, err := sourceInstance(a.s)
		must(t, err)
		lease, err := src.Begin(context.Background(), sourceStart{Token: "no-run", Instance: instance})
		must(t, err)
		_, err = claimCollectedSource(context.Background(), src, lease, []sourceEntry{folderClaimEntry(t, src, "1a-once.md")})
		must(t, err)
		src.(*folderSource).abandon(lease)
		if _, err = triggered(b, "manual"); !nothingToStart(err) {
			t.Fatalf("the other instance = %v, want nothing to start", err)
		}
		if _, err = triggered(a, "manual"); err != nil {
			t.Fatalf("the owner = %v, want a run", err)
		}
	})

	t.Run("a damaged claim file holds the source", func(t *testing.T) {
		got := captureEvents(t)
		root, inbox := sharedInbox(t, map[string]string{"1a-once.md": "Once"})
		b, _ := folderClaimEngine(t, root)
		for _, damaged := range []string{"", "{", "{}", `{"instance":"other","taken":[{"name":"../x","digest":"1"}]}`} {
			path := filepath.Join(inbox, ".nightagent-claims-other.json")
			write(t, path, damaged)
			if r, err := triggered(b, "manual"); err == nil {
				t.Fatalf("with %q the prompt ran: %+v", damaged, r.Steps)
			}
			skipped := got.named("source.skipped")
			if len(skipped) == 0 || !strings.Contains(fieldText(skipped[len(skipped)-1].Data["err"]), path) {
				t.Fatalf("with %q no record names the file: %+v", damaged, skipped)
			}
			must(t, os.Remove(path))
		}
		if _, err := triggered(b, "manual"); err != nil {
			t.Fatalf("after the file was removed: %v", err)
		}
	})

	t.Run("a ledger of an earlier release is settled", func(t *testing.T) {
		root, inbox := sharedInbox(t, map[string]string{"1a-ran.md": "Ran", "2a-new.md": "New"})
		e, src := folderClaimEngine(t, root)
		entry := folderClaimEntry(t, src, "1a-ran.md")
		raw, err := json.Marshal(map[string]any{"taken": []folderTaken{{Name: entry.Name, Size: entry.Size, ChangedNS: entry.Changed.UnixNano(), Digest: entry.Digest}}})
		must(t, err)
		old := filepath.Join(e.s.folder("results"), ".sources", "shared", "taken.json")
		must(t, os.MkdirAll(filepath.Dir(old), 0750))
		write(t, old, string(raw))
		r, err := triggered(e, "manual")
		must(t, err)
		if len(r.Steps) != 1 || r.Steps[0].File != "2a-new.md" {
			t.Fatalf("steps = %+v", r.Steps)
		}
		if names := inboxNames(t, inbox); len(names) != 0 {
			t.Fatalf("inbox = %q", names)
		}
		if _, err = os.Stat(old); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("the old ledger stays: %v", err)
		}
	})

	t.Run("claims that both instances wrote run nowhere", func(t *testing.T) {
		// As on a share without working locks: b claims between a's Begin and a's claim.
		root, inbox := sharedInbox(t, map[string]string{"1a-once.md": "Once"})
		_, a := folderClaimEngine(t, root)
		_, b := folderClaimEngine(t, root)
		ctx := context.Background()
		first, err := a.Begin(ctx, sourceStart{Token: "a", Instance: "a"})
		must(t, err)
		must(t, os.Remove(filepath.Join(inbox, ".nightagent-claim.lock")))
		second, err := b.Begin(ctx, sourceStart{Token: "b", Instance: "b"})
		must(t, err)
		entry := folderClaimEntry(t, a, "1a-once.md")
		if lost, err := claimCollectedSource(ctx, b, second, []sourceEntry{entry}); err != nil || len(lost) != 0 {
			t.Fatalf("b: lost %v, %v", lost, err)
		}
		if lost, err := claimCollectedSource(ctx, a, first, []sourceEntry{entry}); err != nil || len(lost) != 1 {
			t.Fatalf("a: lost %v, %v, want the prompt of b", lost, err)
		}
	})

	t.Run("a source that keeps its prompts sees the claims of others", func(t *testing.T) {
		root, _ := sharedInbox(t, map[string]string{"1a-once.md": "Once"})
		a, _ := folderClaimEngine(t, root)
		b, src := folderClaimEngine(t, root)
		dieAfterCommit(t, a)
		config := src.Config()
		config.Snapshot = "keep"
		keeps, err := openFolderSource(config, sourceEnv{Settings: b.s, StateDir: t.TempDir()})
		must(t, err)
		b.sources.Store(replaceTestSource(b.currentSources(), keeps))
		if _, err = triggered(b, "manual"); !nothingToStart(err) {
			t.Fatalf("the other instance = %v, want nothing to start", err)
		}
	})

	t.Run("the ID of the source changes", func(t *testing.T) {
		root, inbox := sharedInbox(t, map[string]string{"1a-once.md": "Once"})
		a, src := folderClaimEngine(t, root)
		dieAfterCommit(t, a)
		config := src.Config()
		config.ID = "renamed"
		renamed, err := openFolderSource(config, sourceEnv{Settings: a.s, StateDir: t.TempDir()})
		must(t, err)
		again := reopenShared(t, a, t.TempDir())
		set := &sourceSet{list: []source{renamed}, byID: map[string]source{"renamed": renamed}}
		again.sources.Store(set)
		if _, err = triggered(again, "manual"); !nothingToStart(err) {
			t.Fatalf("start = %v, want nothing to start", err)
		}
		if names := inboxNames(t, inbox); !slices.Contains(names, "1a-once.md") || len(claimFiles(t, inbox)) != 1 {
			t.Fatalf("inbox = %q", names)
		}
	})

	t.Run("machines that round the time of a file differently", func(t *testing.T) {
		root, inbox := sharedInbox(t, map[string]string{"1a-once.md": "Once"})
		a, src := folderClaimEngine(t, root)
		b, _ := folderClaimEngine(t, root)
		entry := folderClaimEntry(t, src, "1a-once.md")
		dieAfterCommit(t, a)
		info, err := os.Stat(claimFiles(t, inbox)[0])
		must(t, err)
		if info.Mode().Perm() != 0644 {
			t.Errorf("mode = %v, so another account cannot read it", info.Mode())
		}
		path := filepath.Join(inbox, "1a-once.md")
		must(t, os.Chtimes(path, time.Time{}, entry.Changed.Add(1500*time.Millisecond)))
		if _, err := triggered(b, "manual"); !nothingToStart(err) {
			t.Fatalf("with a rounded time = %v, want nothing to start", err)
		}
		must(t, os.Chtimes(path, time.Time{}, entry.Changed.Add(time.Minute)))
		if _, err := triggered(b, "manual"); err != nil {
			t.Fatalf("a later copy of the same text = %v, want a run", err)
		}
	})

	t.Run("the default inbox", func(t *testing.T) {
		a := idleEngine(t, quietSettings(t, nil))
		b := idleEngine(t, quietSettings(t, func(c config) { c["folders"]["inbox"] = a.s.folder("inbox") }))
		if a.s.folder("inbox") != b.s.folder("inbox") {
			t.Fatal("the inboxes differ")
		}
		write(t, filepath.Join(a.s.folder("inbox"), "1a-once.md"), "Once")
		dieAfterCommit(t, a)
		if _, err := triggered(b, "manual"); !nothingToStart(err) {
			t.Fatalf("the other instance = %v, want nothing to start", err)
		}
	})
}

// A chain that loses a member is given back, and the rest stays claimed.
func TestSourcesDroppedChainKeepsTheLease(t *testing.T) {
	root, inbox := sharedInbox(t, map[string]string{"1a-lost.md": "Lost", "2a-back.md": "Back", "1b-stays.md": "Stays"})
	e, src := folderClaimEngine(t, root)
	other, _ := folderClaimEngine(t, root)
	losing := losingFolder{folderSource: src.(*folderSource), lose: filepath.Join(inbox, "1a-lost.md")}
	e.sources.Store(replaceTestSource(e.currentSources(), losing))
	original := saveNewRun
	t.Cleanup(func() { saveNewRun = original })
	saveNewRun = func(e *engine, r *run) error {
		saveNewRun = original // The other instance starts now, before the first one ends.
		if r, err := triggered(other, "manual"); err == nil {
			t.Errorf("the other instance took %+v", r.Steps)
		}
		files := claimFiles(t, inbox)
		if len(files) != 1 {
			t.Fatalf("claim files = %q", files)
		}
		raw, err := os.ReadFile(files[0])
		must(t, err)
		if text := string(raw); !strings.Contains(text, "1b-stays.md") || strings.Contains(text, "2a-back.md") {
			t.Errorf("claims = %s", text)
		}
		return original(e, r)
	}
	r, err := triggered(e, "manual")
	must(t, err)
	if len(r.Steps) != 1 || r.Steps[0].File != "1b-stays.md" {
		t.Fatalf("steps = %+v", r.Steps)
	}
	if names := inboxNames(t, inbox); !slices.Equal(names, []string{"2a-back.md"}) {
		t.Fatalf("inbox = %q, want only the member that was given back", names)
	}
}

// losingFolder loses one prompt between its read and its claim.
type losingFolder struct {
	*folderSource
	lose string
}

func (l losingFolder) claimCollected(ctx context.Context, lease sourceLease, entries []sourceEntry) ([]sourceEntry, error) {
	if err := os.Remove(l.lose); err != nil {
		return nil, err
	}
	return l.folderSource.claimCollected(ctx, lease, entries)
}
