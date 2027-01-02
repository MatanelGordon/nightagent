package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEnqueuePromptSources(t *testing.T) {
	s := quietSettings(t, nil)
	memory := newMemorySource(sourceConfig{ID: "remote", Kind: "memory", Enabled: true, ScheduleByName: true, Snapshot: "move", Timeout: time.Second, Fields: map[string]any{}})
	e := withSources(t, s, memory)
	ctx := context.Background()

	files := filepath.Join(t.TempDir(), "files")
	must(t, os.Mkdir(files, 0750))
	write(t, filepath.Join(files, "data.txt"), "context")
	must(t, e.enqueuePrompt(ctx, "remote", "1a-work.md", []byte("work"), files, false))
	entries, err := memory.List(ctx)
	must(t, err)
	if len(entries) != 1 || entries[0].Name != "1a-work.md" || memoryFileText(memory, "1a-work.md", "data.txt") != "context" {
		t.Fatalf("memory source = %+v, files %q", entries, memoryFileText(memory, "1a-work.md", "data.txt"))
	}
	if err = e.enqueuePrompt(ctx, "remote", "1a-work.md", []byte("replace"), "", false); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("taken name = %v", err)
	}
	if err = e.enqueuePrompt(ctx, "remote", "01a-other.md", []byte("other"), "", false); !errors.Is(err, errPositionTaken) {
		t.Fatalf("taken position = %v", err)
	}

	for name, config := range map[string]sourceConfig{
		"disabled":  {ID: "disabled", Kind: "memory", Enabled: false, Timeout: time.Second, Fields: map[string]any{}},
		"read-only": {ID: "read-only", Kind: "memory", Enabled: true, ReadOnly: true, Timeout: time.Second, Fields: map[string]any{}},
	} {
		t.Run(name, func(t *testing.T) {
			other := newMemorySource(config)
			local := &engine{s: s}
			local.sources.Store(&sourceSet{list: []source{other}, byID: map[string]source{config.ID: other}})
			if err := local.enqueuePrompt(ctx, config.ID, "2a-work.md", []byte("work"), "", false); !errors.Is(err, errSourceGone) {
				t.Fatalf("enqueue = %v", err)
			}
		})
	}
	if err := e.enqueuePrompt(ctx, "gone", "2a-work.md", []byte("work"), "", false); !errors.Is(err, errSourceGone) {
		t.Fatalf("gone source = %v", err)
	}

	memory.mu.Lock()
	memory.down = true
	memory.mu.Unlock()
	if err := e.enqueuePrompt(ctx, "remote", "2a-work.md", []byte("work"), "", false); !errors.Is(err, errSourceUnavailable) {
		t.Fatalf("down source = %v", err)
	}
}
