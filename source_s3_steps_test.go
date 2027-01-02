package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// runS3Steps does what several NightAgents do in one bucket. It is the same for
// the fake server and for a real one. open gives a new source on one empty
// prefix each time. Nothing is left there at the end.
func runS3Steps(t *testing.T, ctx context.Context, open func() *s3Source) {
	t.Helper()
	first, second := open(), open()
	put := func(name, text string) {
		t.Helper()
		must(t, first.Put(ctx, name, []byte(text), true))
	}
	putFiles := func(name string, paths ...string) {
		t.Helper()
		for _, path := range paths {
			must(t, first.PutFile(ctx, name, path, stringsReader("file "+path), 100))
		}
	}
	// waiting is the only prompt, as src lists it.
	waiting := func(src *s3Source, name string) sourceEntry {
		t.Helper()
		listed, err := src.List(ctx)
		if err != nil || len(listed) != 1 || listed[0].Name != name {
			t.Fatalf("listed = %+v, %v, want %s", listed, err, name)
		}
		return listed[0]
	}
	wantObjects := func(want ...string) {
		t.Helper()
		if names := objectNames(t, ctx, first); !slices.Equal(names, want) {
			t.Fatalf("objects = %q, want %q", names, want)
		}
	}

	// A rename takes the files along, and leaves neither the old name nor a claim.
	put("1a-old.md", "Old text")
	putFiles("1a-old.md", "a.txt", "sub/b.txt")
	must(t, first.renamePrompt(ctx, "one", waiting(first, "1a-old.md"), "1b-new.md", []byte("New text"), true))
	wantObjects("inbox/1b-new.files/a.txt", "inbox/1b-new.files/sub/b.txt", "inbox/1b-new.md")
	renamed := waiting(first, "1b-new.md")
	raw, _, err := first.Read(ctx, renamed)
	if err != nil || string(raw) != "New text" {
		t.Fatalf("the renamed prompt = %q, %v", raw, err)
	}
	to := filepath.Join(t.TempDir(), "files")
	_, err = first.CopyFiles(ctx, "1b-new.md", to, filesLimits{MaxCount: 10, MaxBytes: 100})
	must(t, err)
	if fileText(t, filepath.Join(to, "a.txt")) != "file a.txt" || fileText(t, filepath.Join(to, "sub", "b.txt")) != "file sub/b.txt" {
		t.Fatal("the renamed prompt has other files")
	}

	// A deletion is for the version that was listed.
	put("1b-new.md", "Newer text")
	if err = first.removeListed(ctx, "one", renamed); !errors.Is(err, errDeleteChanged) {
		t.Fatalf("deletion of a replaced prompt = %v", err)
	}
	must(t, first.removeListed(ctx, "one", waiting(first, "1b-new.md")))
	wantObjects()

	// A claim of another NightAgent holds the prompt until another one, or other files,
	// are in its place. With other files the claim has the same name and is replaced.
	for _, replace := range []func(){
		func() { put("1a-one.md", "A new text") },
		func() { putFiles("1a-one.md", "two.txt") },
	} {
		put("1a-one.md", "One")
		putFiles("1a-one.md", "one.txt")
		lease, entries := collectS3(t, ctx, first, "earlier")
		_, err = second.Begin(ctx, sourceStart{Token: "look", Instance: "another"})
		must(t, err)
		if !waiting(second, "1a-one.md").Held {
			t.Fatal("a prompt that another NightAgent claimed is free")
		}
		replace()
		theirs, err := second.Begin(ctx, sourceStart{Token: "later", Instance: "another"})
		must(t, err)
		if waiting(second, "1a-one.md").Held {
			t.Fatal("the new version is held by the claim of the old one")
		}
		taken := readAll(t, ctx, second)
		lost, err := claimCollectedSource(ctx, second, theirs, taken)
		if err != nil || len(lost) != 0 {
			t.Fatalf("claim of the new prompt: lost %+v, %v", lost, err)
		}
		taken[0].Files, err = second.CopyFiles(ctx, taken[0].Name, filepath.Join(t.TempDir(), "files"), filesLimits{MaxCount: 10, MaxBytes: 100})
		must(t, err)
		must(t, refreshCollectedClaim(ctx, second, theirs, taken))
		if left := first.Finish(ctx, lease, true, entries); len(left) != 1 || left[0].Why != "changed" {
			t.Fatalf("the first owner left %+v", left)
		}
		if !slices.Contains(objectNames(t, ctx, first), "inbox/1a-one.md") {
			t.Fatal("the first owner removed the new prompt")
		}
		if left := second.Finish(ctx, theirs, true, taken); len(left) != 0 {
			t.Fatalf("the new owner left %+v", left)
		}
	}

	// Of two that claim one prompt at the same moment, one gets it.
	put("1a-both.md", "Both")
	type claimed struct {
		src     *s3Source
		lease   sourceLease
		entries []sourceEntry
		lost    []sourceEntry
		err     error
	}
	both := []*claimed{{src: open()}, {src: open()}}
	for i, one := range both {
		name := []string{"one", "another"}[i]
		one.lease, err = one.src.Begin(ctx, sourceStart{Token: "both-" + name, Instance: name})
		must(t, err)
		one.entries = readAll(t, ctx, one.src)
		if len(one.entries) != 1 {
			t.Fatalf("%s read %+v", name, one.entries)
		}
	}
	done, start := make(chan struct{}), make(chan struct{})
	for _, one := range both {
		go func() {
			defer func() { done <- struct{}{} }()
			<-start
			one.lost, one.err = claimCollectedSource(ctx, one.src, one.lease, one.entries)
		}()
	}
	close(start)
	<-done
	<-done
	must(t, errors.Join(both[0].err, both[1].err))
	if len(both[0].lost)+len(both[1].lost) != 1 {
		t.Fatalf("lost: %+v and %+v, want one of them", both[0].lost, both[1].lost)
	}
	for _, one := range both {
		won := len(one.lost) == 0
		mine := one.entries
		if !won {
			mine = nil
		}
		if left := one.src.Finish(ctx, one.lease, won, mine); len(left) != 0 {
			t.Fatalf("won %t, left %+v", won, left)
		}
	}
	wantObjects()
}

// objectNames are the objects of the source, without its prefix.
func objectNames(t *testing.T, ctx context.Context, src *s3Source) []string {
	t.Helper()
	objects, err := src.client.List(ctx, src.root, "")
	must(t, err)
	var names []string
	for _, object := range objects {
		names = append(names, strings.TrimPrefix(object.Key, src.root))
	}
	slices.Sort(names)
	return names
}

func TestS3Steps(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fake := newFakeS3(t)
	runS3Steps(t, ctx, func() *s3Source { return testS3Source(t, fake) })
	if keys := fake.keys(""); len(keys) != 0 {
		t.Fatalf("objects = %q", keys)
	}
}
