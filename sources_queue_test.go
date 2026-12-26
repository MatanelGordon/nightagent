package main

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"testing"
	"time"
)

// Scheduling a waiting prompt of a remote source, one or all of them.
func schedulingWays(e *engine) map[string]func() bool {
	return map[string]func() bool{
		"one": func() bool {
			answer := send(e, http.MethodPost, "/api/queue", `{"source":"remote","file":"1a-one.md","new_chain":true}`, nil)
			return answer.Code == http.StatusCreated
		},
		"import": func() bool {
			_, _, err := e.queueImport(context.Background(), "remote", "import", false, time.Now())
			return err == nil
		},
	}
}

func slowNamed(t *testing.T) (*engine, *memorySource) {
	t.Helper()
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	src := namedMemorySource("remote", 2*time.Second)
	src.prompts["1a-one.md"] = []byte("One")
	return withSources(t, s, src), src
}

func TestSourcesSchedulingBlocksAStartFromItsFirstRead(t *testing.T) {
	for _, way := range []string{"one", "import"} {
		t.Run(way, func(t *testing.T) {
			e, src := slowNamed(t)
			slow, reached := make(chan struct{}), make(chan struct{}, 1)
			src.slow, src.reached = slow, reached
			scheduled := make(chan bool, 1)
			go func() { scheduled <- schedulingWays(e)[way]() }()
			waitReached(t, reached)
			started := make(chan error, 1)
			go func() { _, err := triggered(e, "manual"); started <- err }()
			select {
			case err := <-started:
				var failed *startError
				if !errors.As(err, &failed) || !failed.Busy {
					t.Errorf("start = %v, want it to wait for the scheduling", err)
				}
				close(slow)
			case <-time.After(300 * time.Millisecond):
				t.Error("a start collected while the prompt was being read")
				close(slow)
				t.Logf("that start ended with %v", <-started)
			}
			if !<-scheduled {
				t.Error("the prompt was not scheduled")
			}
		})
	}
}

// finishingSource holds a start at the moment when its run exists and its
// prompts are not removed yet.
type finishingSource struct {
	*memorySource
	reached, hold chan struct{}
}

func (f finishingSource) Finish(ctx context.Context, lease sourceLease, committed bool, taken []sourceEntry) []sourceLeft {
	close(f.reached)
	<-f.hold
	return f.memorySource.Finish(ctx, lease, committed, taken)
}

func TestSourcesSchedulingAPromptThatJustRan(t *testing.T) {
	for _, way := range []string{"one", "import"} {
		t.Run(way, func(t *testing.T) {
			s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
			src := finishingSource{memorySource: namedMemorySource("remote", 2*time.Second), reached: make(chan struct{}), hold: make(chan struct{})}
			src.prompts["1a-one.md"] = []byte("One")
			e := withSources(t, s, src)
			started := make(chan error, 1)
			go func() { _, err := triggered(e, "manual"); started <- err }()
			<-src.reached
			if schedulingWays(e)[way]() || len(e.queue.Entries) != 0 {
				t.Error("a prompt that a run has was scheduled as well")
			}
			close(src.hold)
			must(t, <-started)
			src.prompts["1a-one.md"] = []byte("One") // Put there again, it can be scheduled again.
			if !schedulingWays(e)[way]() {
				t.Error("the same text was not scheduled later")
			}
		})
	}
}

func TestSourcesSchedulingFromAFolderThatHangs(t *testing.T) {
	root, _ := sharedInbox(t, map[string]string{"1a-one.md": "One"})
	e, src := folderClaimEngine(t, root)
	folder := src.(*folderSource)
	folder.config.ID, folder.config.Timeout = "remote", 50*time.Millisecond
	e.sources.Store(replaceTestSource(&sourceSet{byID: map[string]source{}}, folder))
	stuck, original := make(chan struct{}), readFolder
	readFolder = func(dir string) ([]fs.DirEntry, error) { <-stuck; return original(dir) }
	defer func() { close(stuck); waitFolders(t); readFolder = original }()
	for way, schedule := range schedulingWays(e) {
		over := make(chan bool, 1)
		go func() { over <- schedule() }()
		select {
		case ok := <-over:
			if ok {
				t.Errorf("%s: scheduled from a folder that hangs", way)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: the request hangs with its folder", way)
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.queueStaging != 0 {
		t.Errorf("queueStaging = %d, so nights still wait", e.queueStaging)
	}
}
