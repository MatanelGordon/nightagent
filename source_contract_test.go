package main

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"
)

func TestSourceRegistry(t *testing.T) {
	kind := sourceKind{Name: "contract-test", Label: "Contract test", Remote: true}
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

func runSourceContract(t *testing.T, src source) {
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

	must(t, src.Put(ctx, "files.md", []byte("files"), true))
	must(t, src.PutFile(ctx, "files.md", "data.txt", stringsReader("data"), 10))
	entries, err = src.List(ctx)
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

	if health := src.Check(ctx); !health.OK || len(health.Checks) == 0 {
		t.Fatalf("Check = %+v", health)
	}

	must(t, src.Put(ctx, "lease.md", []byte("lease"), true))
	must(t, src.PutFile(ctx, "lease.md", "kept.txt", stringsReader("kept"), 10))
	listed, err := src.List(ctx)
	must(t, err)
	var leased sourceEntry
	for _, entry := range listed {
		if entry.Name == "lease.md" {
			_, leased, err = src.Read(ctx, entry)
			must(t, err)
		}
	}
	lease, err := src.Begin(ctx, sourceStart{Token: "contract", Instance: "one"})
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
	if _, _, err := src.Read(ctx, leased); !errors.Is(err, errPromptGone) || src.HasFiles("lease.md") {
		t.Fatalf("committed move left prompt or files: %v, files %t", err, src.HasFiles("lease.md"))
	}
	must(t, src.Publish(ctx, outputSet{}))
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
}
