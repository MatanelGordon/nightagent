package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

// waitFolders waits until no folder operation runs any more.
func waitFolders(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for _, gate := range []*folderGate{folderTests, folderWork} {
		for {
			gate.mu.Lock()
			left := len(gate.ops)
			gate.mu.Unlock()
			if left == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d folder operations still run", left)
			}
			time.Sleep(time.Millisecond)
		}
	}
}

func TestSourceFolderCheckOfAStuckFolder(t *testing.T) {
	root, _ := sharedInbox(t, nil)
	config := sourceConfig{ID: "team", Kind: "folder", Enabled: true, Fields: map[string]any{"path": root, "inbox": "inbox", "outputs": ""}}
	open := func() source { // Every test of a draft opens the source again.
		src, err := openFolderSource(config, sourceEnv{Settings: quietSettings(t, nil)})
		must(t, err)
		return src
	}
	var calls syncatomic.Int32
	stuck, original := make(chan struct{}), readFolder
	var restore sync.Once
	readFolder = func(dir string) ([]fs.DirEntry, error) { calls.Add(1); <-stuck; return original(dir) }
	recovered := func() { restore.Do(func() { close(stuck) }) }
	t.Cleanup(func() { recovered(); waitFolders(t); readFolder = original })

	for i := 0; i < 5; i++ {
		limit := 5 * time.Second
		if i == 0 {
			limit = 50 * time.Millisecond
		}
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		started := time.Now()
		health := open().Check(ctx)
		cancel()
		last := health.Checks[len(health.Checks)-1]
		if health.OK || last.Name != checkList || !strings.Contains(last.Detail, filepath.Join(root, "inbox")) {
			t.Fatalf("check %d = %+v", i, health)
		}
		if i > 0 && (time.Since(started) > time.Second || !strings.Contains(last.Detail, "does not respond")) {
			t.Fatalf("check %d took %s and says %q", i, time.Since(started), last.Detail)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d listings hang, want 1", n)
	}
	recovered()
	deadline := time.Now().Add(2 * time.Second)
	for !open().Check(context.Background()).OK {
		if time.Now().After(deadline) {
			t.Fatal("the folder answers again and the check still fails")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSourceFolderGate(t *testing.T) {
	ctx := context.Background()
	t.Run("one at a time", func(t *testing.T) {
		gate := &folderGate{}
		var running, most syncatomic.Int32
		var group sync.WaitGroup
		for i := 0; i < 8; i++ {
			group.Add(1)
			go func() {
				defer group.Done()
				err := gate.answer(ctx, "one", func() error {
					most.Store(max(most.Load(), running.Add(1)))
					time.Sleep(time.Millisecond)
					running.Add(-1)
					return nil
				})
				if err != nil {
					t.Error(err)
				}
			}()
		}
		group.Wait()
		if most.Load() != 1 || len(gate.ops) != 0 {
			t.Fatalf("%d ran at once, %d are remembered", most.Load(), len(gate.ops))
		}
	})
	t.Run("a caller that leaves makes nobody else fail", func(t *testing.T) {
		gate := &folderGate{}
		canceled, cancel := context.WithCancel(ctx)
		slow := make(chan struct{})
		if err := gate.answer(canceled, "one", func() error { cancel(); <-slow; return nil }); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled = %v", err)
		}
		time.AfterFunc(20*time.Millisecond, func() { close(slow) })
		if err := gate.answer(ctx, "one", func() error { return nil }); err != nil {
			t.Fatalf("the next caller = %v", err)
		}
	})
	t.Run("bounded in total", func(t *testing.T) {
		gate := &folderGate{max: 3}
		stuck := make(chan struct{})
		defer close(stuck)
		for i := 0; i < 5; i++ {
			short, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
			err := gate.answer(short, fmt.Sprint(i), func() error { <-stuck; return nil })
			cancel()
			if full := errors.Is(err, errFoldersBusy); full != (i >= 3) {
				t.Fatalf("folder %d = %v", i, err)
			}
		}
	})
}
