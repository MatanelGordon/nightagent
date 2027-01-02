package main

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSourceRegistry(t *testing.T) {
	kind := sourceKind{Name: "contract-test", Label: "Contract test", Remote: true}
	t.Cleanup(func() { // the registry is global, and the test may run more than once
		sourceKinds.Lock()
		defer sourceKinds.Unlock()
		delete(sourceKinds.items, kind.Name)
	})
	registerSourceKind(kind)
	got, ok := sourceKindNamed(kind.Name)
	if !ok || got.Name != kind.Name || got.Label != kind.Label || !got.Remote {
		t.Fatalf("registered kind = %+v, %v", got, ok)
	}
	if _, ok := sourceKindNamed("missing-kind"); ok {
		t.Fatal("an unknown source kind was found")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("registering a source kind twice did not panic")
		}
	}()
	registerSourceKind(kind)
}

// runSourceContract is the whole contract: the prompts, and the files beside them.
func runSourceContract(t *testing.T, src source) {
	t.Helper()
	ctx := context.Background()
	runPromptContract(t, src)

	must(t, src.Put(ctx, "files.md", []byte("files"), true))
	must(t, src.PutFile(ctx, "files.md", "data.txt", stringsReader("data"), 10))
	entries, err := src.List(ctx)
	must(t, err)
	if len(entries) != 3 || entries[0].Name != "a.md" || entries[1].Name != "b.md" || entries[2].Name != "files.md" {
		t.Fatalf("List after PutFile = %+v", entries)
	}
	if !src.HasFiles("files.md") {
		t.Fatal("HasFiles is false after a fresh listing")
	}
	items, err := src.ListFiles(ctx, "files.md")
	must(t, err)
	if len(items) != 1 || items[0].Path != "data.txt" || items[0].Bytes != 4 {
		t.Fatalf("ListFiles = %+v", items)
	}

	must(t, src.Put(ctx, "lease.md", []byte("lease"), true))
	must(t, src.PutFile(ctx, "lease.md", "kept.txt", stringsReader("kept"), 10))
	runLeaseContract(t, src, "contract-files")
	if src.HasFiles("lease.md") {
		t.Fatal("a committed move left the files of its prompt")
	}
}

// runPromptContract is the part of the contract that every source which writes
// keeps, also one that has no files beside its prompts.
func runPromptContract(t *testing.T, src source) {
	t.Helper()
	ctx := context.Background()
	must(t, src.Put(ctx, "b.md", []byte("second"), true))
	must(t, src.Put(ctx, "a.md", []byte("first"), true))

	entries, err := src.List(ctx)
	must(t, err)
	if len(entries) != 2 || entries[0].Name != "a.md" || entries[1].Name != "b.md" {
		t.Fatalf("List = %+v", entries)
	}
	raw, current, err := src.Read(ctx, entries[0])
	must(t, err)
	if string(raw) != "first" || current.Digest != digest(raw) || current.Size != int64(len(raw)) || current.Version == "" {
		t.Fatalf("Read = %q, %+v", raw, current)
	}
	must(t, src.Put(ctx, "a.md", []byte("changed"), true))
	raw, current, err = src.Read(ctx, entries[0])
	must(t, err)
	if string(raw) != "changed" || current.Digest != digest(raw) {
		t.Fatalf("changed Read = %q, %+v", raw, current)
	}

	must(t, src.Put(ctx, "new.md", []byte("new"), false))
	if err := src.Put(ctx, "new.md", []byte("replace"), false); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("Put without replace = %v", err)
	}
	must(t, src.Put(ctx, "new.md", []byte("replacement"), true))
	entries, err = src.List(ctx)
	must(t, err)
	var replacement sourceEntry
	for _, entry := range entries {
		if entry.Name == "new.md" {
			replacement = entry
		}
	}
	got, _, err := src.Read(ctx, replacement)
	if err != nil || string(got) != "replacement" {
		t.Fatalf("replacement = %q, %v", got, err)
	}
	must(t, src.Remove(ctx, "new.md"))
	if err := src.Remove(ctx, "new.md"); !errors.Is(err, errPromptGone) {
		t.Fatalf("second Remove = %v", err)
	}

	if health := src.Check(ctx); !health.OK || len(health.Checks) == 0 {
		t.Fatalf("Check = %+v", health)
	}

	must(t, src.Put(ctx, "lease.md", []byte("lease"), true))
	runLeaseContract(t, src, "contract")
	runSubsetReleaseContract(t, src)
	must(t, src.Publish(ctx, outputSet{}))
}

// runLeaseContract claims lease.md, which is there, and finishes its run.
func runLeaseContract(t *testing.T, src source, token string) {
	t.Helper()
	ctx := context.Background()
	listed, err := src.List(ctx)
	must(t, err)
	var leased sourceEntry
	for _, entry := range listed {
		if entry.Name == "lease.md" {
			_, leased, err = src.Read(ctx, entry)
			must(t, err)
		}
	}
	lease, err := src.Begin(ctx, sourceStart{Token: token, Instance: "one"})
	must(t, err)
	lost, err := src.Claim(ctx, lease, []sourceEntry{leased})
	must(t, err)
	if len(lost) != 0 {
		t.Fatalf("Claim lost = %+v", lost)
	}
	if left := src.Finish(ctx, lease, true, []sourceEntry{leased}); len(left) != 0 {
		t.Fatalf("Finish left = %+v", left)
	}
	_, err = src.List(ctx)
	must(t, err)
	if _, _, err := src.Read(ctx, leased); !errors.Is(err, errPromptGone) {
		t.Fatalf("committed move left the prompt: %v", err)
	}
}

// runSubsetReleaseContract gives back one of two claimed prompts. The other one
// stays claimed until the lease is finished.
func runSubsetReleaseContract(t *testing.T, src source) {
	t.Helper()
	ctx := context.Background()
	must(t, src.Put(ctx, "part-a.md", []byte("given back"), true))
	must(t, src.Put(ctx, "part-b.md", []byte("stays claimed"), true))
	read := func() map[string]sourceEntry {
		listed, err := src.List(ctx)
		must(t, err)
		found := map[string]sourceEntry{}
		for _, item := range listed {
			if strings.HasPrefix(item.Name, "part-") {
				_, entry, err := src.Read(ctx, item)
				must(t, err)
				found[item.Name] = entry
			}
		}
		return found
	}
	entries := read()
	back, stays := entries["part-a.md"], entries["part-b.md"]
	lease, err := src.Begin(ctx, sourceStart{Token: "subset", Instance: "one"})
	must(t, err)
	if lost, err := claimCollectedSource(ctx, src, lease, []sourceEntry{back, stays}); err != nil || len(lost) != 0 {
		t.Fatalf("claim: lost %+v, %v", lost, err)
	}
	if left := releaseClaims(ctx, src, lease, []sourceEntry{back}); len(left) != 0 {
		t.Fatalf("release of one left %+v", left)
	}
	// Someone else who starts now may get the first one and never the second.
	if other, err := src.Begin(ctx, sourceStart{Token: "other", Instance: "two"}); err == nil {
		listed, err := src.List(ctx)
		must(t, err)
		var free []sourceEntry
		for _, item := range listed {
			if !item.Held && item.Name == back.Name {
				free = append(free, back)
			} else if !item.Held && item.Name == stays.Name {
				free = append(free, stays)
			}
		}
		lost, err := claimCollectedSource(ctx, src, other, free)
		must(t, err)
		for _, entry := range lost {
			free = slices.DeleteFunc(free, func(item sourceEntry) bool { return item.Name == entry.Name })
		}
		if len(free) != 1 || free[0].Name != back.Name {
			t.Fatalf("another start took %+v, want only %s", free, back.Name)
		}
		if left := src.Finish(ctx, other, false, []sourceEntry{back}); len(left) != 0 {
			t.Fatalf("the other start left %+v", left)
		}
	}
	if left := src.Finish(ctx, lease, true, []sourceEntry{stays}); len(left) != 0 {
		t.Fatalf("Finish left %+v", left)
	}
	entries = read()
	if _, ok := entries["part-a.md"]; !ok || len(entries) != 1 {
		t.Fatalf("after Finish = %+v, want only part-a.md", entries)
	}
	must(t, src.Remove(ctx, "part-a.md"))
}

func stringsReader(value string) *strings.Reader { return strings.NewReader(value) }

func TestSourceContract(t *testing.T) {
	t.Run("folder", func(t *testing.T) {
		s := quietSettings(t, nil)
		config, _ := s.sourceNamed(defaultSourceID)
		src, err := openFolderSource(config, sourceEnv{Settings: s})
		must(t, err)
		runSourceContract(t, src)
	})
	t.Run("memory", func(t *testing.T) {
		src := newMemorySource(sourceConfig{ID: "memory", Kind: "memory", Enabled: true, Snapshot: "move", Timeout: 30 * time.Second, Fields: map[string]any{}})
		runSourceContract(t, src)
	})
	// An SFTP source keeps no files beside its prompts.
	t.Run("sftp", func(t *testing.T) {
		runPromptContract(t, startSFTPClaimServer(t).source(t, nil))
	})
	// A read-only one has the part of the contract that reads, and must refuse
	// every part that writes.
	t.Run("sftp read only", func(t *testing.T) {
		src, server := sftpContractSource(t)
		runReadOnlySourceContract(t, src, server)
	})
}
