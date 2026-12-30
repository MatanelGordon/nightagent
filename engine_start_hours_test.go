package main

import (
	"context"
	"sync"
	"testing"
	"time"
)

// waitingSource answers its first List only when the test lets it, as a
// folder on a slow file server.
type waitingSource struct {
	*memorySource
	once          *sync.Once
	hang, reached chan struct{}
}

func (w waitingSource) List(ctx context.Context) ([]sourceEntry, error) {
	w.once.Do(func() {
		close(w.reached)
		<-w.hang
	})
	return w.memorySource.List(ctx)
}

// TestStartHoursChangedWhileCollecting: the working hours are changed while a
// start of the chain collects its prompts with the lock released. Outside the
// new hours it makes no run and its prompts stay in their source, and they
// start when the hours hold again.
func TestStartHoursChangedWhileCollecting(t *testing.T) {
	s := quietSettings(t, func(c config) {
		c["folders"]["schedule_by_name"] = false
		c["schedule"]["days"] = everyDay
		c["schedule"]["start"] = "00:00"
		c["schedule"]["stop_after"] = "07:30"
		c["schedule"]["windows"] = []string{"Sat 08:00-14:00", "Sun 08:00-14:00"}
	})
	now := saturday(s, "09:00:00")
	later := *s
	later.windows = s.windows[1:]
	if _, open := s.hoursAt(now); !open {
		t.Fatal("the hours of the test are closed at its start")
	}
	if _, open := later.hoursAt(now); open {
		t.Fatal("the changed hours of the test are still open")
	}
	slow := waitingSource{memorySource: namedMemorySource("slow", 5*time.Second), once: &sync.Once{}, hang: make(chan struct{}), reached: make(chan struct{})}
	slow.prompts["1a-work.md"] = []byte("Work")
	e := withSources(t, s, slow)
	got := captureEvents(t)

	done := make(chan struct{})
	go func() {
		chainTick(e, now)
		close(done)
	}()
	select {
	case <-slow.reached:
	case <-time.After(5 * time.Second):
		close(slow.hang)
		t.Fatal("the start did not ask its source")
	}
	e.mu.Lock()
	e.s = &later
	e.mu.Unlock()
	close(slow.hang)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the start did not end")
	}

	wantChainRuns(t, e, 0)
	slow.mu.Lock()
	_, waits := slow.prompts["1a-work.md"]
	slow.mu.Unlock()
	if !waits {
		t.Fatal("the prompt left its source without a run")
	}
	if refused := got.named("run.not_started"); len(refused) != 0 {
		t.Fatalf("the start that the hours ended wrote %d records", len(refused))
	}

	// Inside the hours again, the same prompt starts.
	e.mu.Lock()
	e.s = s
	e.mu.Unlock()
	chainTick(e, now.Add(time.Minute))
	wantChainRuns(t, e, 1, "slow.1a-work.md")
}
