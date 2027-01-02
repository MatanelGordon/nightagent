package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A prompt without files is queued, and its folder comes after that. The copy in
// the queue has no files, so what came later is not the copy's and must stay.
func TestFolderBesideQueuedPrompt(t *testing.T) {
	exists := func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	}
	start := func(t *testing.T, beside func(inbox string)) (*run, *capturedEvents, string) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-x.md": "the text"})
		e := idleEngine(t, s)
		if answer := send(e, "POST", "/api/queue", `{"source":"","file":"1a-x.md","new_chain":true}`, nil); answer.Code != 201 {
			t.Fatalf("queue = %d %s", answer.Code, answer.Body)
		}
		inbox := s.folder("inbox")
		beside(inbox)
		log := captureEvents(t)
		r, err := triggered(e, "manual")
		must(t, err)
		return r, log, inbox
	}

	t.Run("a folder added after the copy stays", func(t *testing.T) {
		r, log, inbox := start(t, func(inbox string) {
			dir := filepath.Join(inbox, "1a-x.files")
			must(t, os.Mkdir(dir, 0750))
			write(t, filepath.Join(dir, "data.txt"), "never ran")
		})
		if len(r.Steps) != 1 || r.Steps[0].Files != nil {
			t.Fatalf("steps = %+v", r.Steps)
		}
		if raw, err := os.ReadFile(filepath.Join(inbox, "1a-x.files", "data.txt")); err != nil || string(raw) != "never ran" {
			t.Fatalf("the file was removed: %q, %v", raw, err)
		}
		if !exists(filepath.Join(inbox, "1a-x.md")) {
			t.Fatal("the prompt was removed")
		}
		kept := log.named("prompt.kept")
		if len(kept) != 1 || kept[0].Data["file"] != "1a-x.md" || kept[0].Data["why"] != "changed" {
			t.Fatalf("prompt.kept = %+v", kept)
		}
	})

	t.Run("no folder: the original goes, the neighbours stay", func(t *testing.T) {
		r, _, inbox := start(t, func(inbox string) {
			must(t, os.Mkdir(filepath.Join(inbox, "other.files"), 0750))
			write(t, filepath.Join(inbox, "other.files", "a.txt"), "a")
			write(t, filepath.Join(inbox, "notes.txt"), "notes")
		})
		if len(r.Steps) != 1 {
			t.Fatalf("steps = %+v", r.Steps)
		}
		if exists(filepath.Join(inbox, "1a-x.md")) {
			t.Fatal("the original stayed")
		}
		if !exists(filepath.Join(inbox, "other.files", "a.txt")) || !exists(filepath.Join(inbox, "notes.txt")) {
			t.Fatal("a neighbour was removed")
		}
	})
}

// After a crash the claim is all a start has. The original of a queued copy
// lists no files, and files beside it came later.
func TestFolderBesideClaimAfterCrash(t *testing.T) {
	crash := func(t *testing.T, copied bool, put string) (inbox string) {
		root := t.TempDir()
		inbox = filepath.Join(root, "inbox")
		must(t, os.Mkdir(inbox, 0750))
		write(t, filepath.Join(inbox, "1a-once.md"), "Once")
		files := filepath.Join(inbox, "1a-once.files")
		putFiles := func() {
			must(t, os.Mkdir(files, 0750))
			write(t, filepath.Join(files, "data.txt"), "late")
		}
		if put == "before" {
			putFiles()
		}
		e, src := folderClaimEngine(t, root)
		lease, err := src.Begin(context.Background(), sourceStart{Token: "committed", Instance: "one", Trigger: "manual"})
		must(t, err)
		entry := folderClaimEntry(t, src, "1a-once.md")
		entry.Files, entry.Copied = nil, copied
		_, err = claimCollectedSource(context.Background(), src, lease, []sourceEntry{entry})
		must(t, err)
		if put == "after" {
			putFiles()
		}
		closeFolderLock(lease.state.(*folderLease).lock)

		reopened, err := openFolderSource(src.Config(), sourceEnv{Settings: e.s, StateDir: filepath.Join(e.s.folder("results"), ".sources", "shared")})
		must(t, err)
		next, err := reopened.Begin(context.Background(), sourceStart{Token: "next", Instance: "one", Committed: map[string]bool{"committed": true}})
		must(t, err)
		reopened.Finish(context.Background(), next, false, nil)
		return inbox
	}
	gone := func(path string) bool {
		_, err := os.Stat(path)
		return errors.Is(err, os.ErrNotExist)
	}

	for _, put := range []string{"before", "after"} {
		t.Run("files put "+put+" the claim of a queued original stay", func(t *testing.T) {
			inbox := crash(t, true, put)
			if gone(filepath.Join(inbox, "1a-once.md")) || gone(filepath.Join(inbox, "1a-once.files", "data.txt")) {
				t.Fatal("the prompt or its files were removed")
			}
		})
	}
	t.Run("a queued original goes when nothing came beside it", func(t *testing.T) {
		if inbox := crash(t, true, "never"); !gone(filepath.Join(inbox, "1a-once.md")) {
			t.Fatal("the prompt stayed")
		}
	})
	t.Run("an ordinary prompt takes the files that are there", func(t *testing.T) {
		inbox := crash(t, false, "before")
		if !gone(filepath.Join(inbox, "1a-once.md")) || !gone(filepath.Join(inbox, "1a-once.files")) {
			t.Fatal("the prompt or its files stayed")
		}
	})
}

func TestS3BesideQueuedPrompt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const (
		prompt = "team/inbox/1a-one.md"
		late   = "team/inbox/1a-one.files/late.txt"
	)
	// A start with only queued copies never refreshes the claims.
	open := func(t *testing.T, later bool) (*fakeS3, *s3Source, sourceLease) {
		fake := newFakeS3(t)
		fake.put(prompt, "One")
		src := testS3Source(t, fake)
		entries := readAll(t, ctx, src)
		entries[0].Copied = true
		lease, err := src.Begin(ctx, sourceStart{Token: "one", Instance: "instance"})
		must(t, err)
		lost, err := claimCollectedSource(ctx, src, lease, entries)
		if err != nil || len(lost) != 0 {
			t.Fatalf("claim = %+v, %v", lost, err)
		}
		if later {
			fake.put(late, "late")
		}
		return fake, src, lease
	}
	for _, later := range []bool{true, false} {
		name, stay := "nothing came later", []string(nil)
		if later {
			name, stay = "files came later", []string{late, prompt}
		}
		check := func(t *testing.T, fake *fakeS3, src *s3Source) {
			t.Helper()
			if keys := fake.keys("team/"); !slices.Equal(keys, stay) {
				t.Errorf("objects = %q, want %q", keys, stay)
			}
			if claims := src.claimsLeft(t, ctx); len(claims) != 0 {
				t.Errorf("claims left = %q", claims)
			}
		}
		t.Run("finish, "+name, func(t *testing.T) {
			fake, src, lease := open(t, later)
			entries := readAll(t, ctx, src)
			entries[0].Copied = true
			left := src.Finish(ctx, lease, true, entries)
			if later && (len(left) != 1 || left[0].Why != "changed") || !later && len(left) != 0 {
				t.Errorf("left = %+v", left)
			}
			check(t, fake, src)
		})
		t.Run("after a crash, "+name, func(t *testing.T) {
			fake, _, _ := open(t, later)
			next := testS3Source(t, fake)
			_, err := next.Begin(ctx, sourceStart{Token: "two", Instance: "instance", Committed: map[string]bool{"one": true}})
			must(t, err)
			if len(next.held) != 0 {
				t.Errorf("held = %v", next.held)
			}
			check(t, fake, next)
		})
	}
}

// Files that came beside a queued original free it for another NightAgent, also
// while the start that claimed it still copies the files of other prompts. The
// refresh of that start must not write over the claim of the new owner.
func TestS3BesideQueuedPromptTakenOver(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fake := newFakeS3(t)
	fake.put("team/inbox/1a-one.md", "One")
	fake.put("team/inbox/1b-two.md", "Two")
	first, second := testS3Source(t, fake), testS3Source(t, fake)
	entries := readAll(t, ctx, first)
	entries[0].Copied = true
	lease, err := first.Begin(ctx, sourceStart{Token: "one", Instance: "instance"})
	must(t, err)
	lost, err := claimCollectedSource(ctx, first, lease, entries)
	if err != nil || len(lost) != 0 {
		t.Fatalf("claim = %+v, %v", lost, err)
	}
	fake.put("team/inbox/1a-one.files/late.txt", "late")

	theirs, err := second.Begin(ctx, sourceStart{Token: "two", Instance: "another"})
	must(t, err)
	lost, err = claimCollectedSource(ctx, second, theirs, readAll(t, ctx, second)[:1])
	if err != nil || len(lost) != 0 {
		t.Fatalf("the second claim = %+v, %v", lost, err)
	}
	must(t, refreshCollectedClaim(ctx, first, lease, entries))
	for _, left := range first.Finish(ctx, lease, true, entries) {
		if left.Name != "1a-one.md" || left.Why != "changed" {
			t.Errorf("left = %+v", left)
		}
	}
	claims := second.claimsLeft(t, ctx)
	if len(claims) != 1 || !strings.Contains(claims[0], "1a-one.md") {
		t.Fatalf("claims = %q, want the one of the second NightAgent", claims)
	}
}

func TestRevalidateHoldsCopyFiles(t *testing.T) {
	_, src := folderClaimEngine(t, t.TempDir())
	one := &filesManifest{Count: 1, Bytes: 1, Digest: "a"}
	other := &filesManifest{Count: 2, Bytes: 2, Digest: "b"}
	for name, test := range map[string]struct {
		mine, copy *filesManifest
		again      bool
	}{
		"other files": {one, other, true},
		"no files":    {one, nil, true},
		"same files":  {one, &filesManifest{Count: 1, Bytes: 1, Digest: "a"}, false},
		"both none":   {nil, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			p := prompt{Name: "shared.1a-x.md", Source: "shared", File: "1a-x.md", Raw: []byte("text"), Files: test.mine}
			entry := sourceEntry{Name: "1a-x.md", Digest: digest([]byte("text")), Files: test.mine}
			item := &sourceCollection{source: src, prompts: []prompt{p}, taken: []sourceEntry{entry}, chains: []string{"c"}}
			holds := map[sourceHold]sourceHoldState{
				{source: "shared", file: "1a-x.md", digest: digest([]byte("text"))}: {remove: true, files: test.copy},
			}
			if got := item.revalidateHolds(sourceHolds{queue: holds}); got != test.again {
				t.Fatalf("again = %v, want %v", got, test.again)
			}
			if test.again {
				return
			}
			if len(item.prompts) != 0 || len(item.taken) != 1 || !item.taken[0].Copied || item.chains[0] != "" {
				t.Fatalf("prompts %+v, taken %+v, chains %q", item.prompts, item.taken, item.chains)
			}
		})
	}
}
