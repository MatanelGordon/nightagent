package main

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// framePrefix is how stack traces name this package, such as "nightagent.".
var framePrefix = strings.TrimSuffix(runtime.FuncForPC(reflect.ValueOf(stackNamed).Pointer()).Name(), "stackNamed")

func stackNamed() {}

// loopWaits reports where the dispatch loop of e is parked on a mutex: atTop
// when it waits for the lock at the start of an iteration, elsewhere when it
// waits inside a call it makes. Both are false while it is not parked so.
func loopWaits(e *engine) (atTop, elsewhere bool) {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	loop := fmt.Sprintf("%s(*engine).loop(%p", framePrefix, e)
	for _, g := range strings.Split(string(buf), "\n\n") {
		if !strings.Contains(g, loop) {
			continue
		}
		lines := strings.Split(g, "\n")
		if !strings.Contains(lines[0], "[sync.Mutex.Lock") {
			return false, false
		}
		for _, line := range lines[1:] {
			if strings.HasPrefix(line, framePrefix) {
				return strings.HasPrefix(line, loop), !strings.HasPrefix(line, loop)
			}
		}
	}
	return false, false
}

// holdLockWhileLoopWaits returns holding e.mu, with the dispatch loop woken and
// parked on that lock at the start of an iteration. A loop that reads the time
// before it takes the lock has read it by then.
func holdLockWhileLoopWaits(t *testing.T, e *engine) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		e.mu.Lock()
		e.notify()
		for wait := time.Now().Add(100 * time.Millisecond); time.Now().Before(wait); time.Sleep(time.Millisecond) {
			atTop, elsewhere := loopWaits(e)
			if atTop {
				return
			}
			if elsewhere {
				break
			}
		}
		e.mu.Unlock()
	}
	t.Fatal("the dispatch loop never waited for the engine lock")
}

func TestDispatchTimeUnderLock(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	first, firstBody := queuePost(t, e, queueUpload("plan.md", "Plan", `"new_chain":true`))
	planID := queuePostedID(t, first, firstBody)
	join, joinBody := queuePost(t, e, queueUpload("merge.md", "Merge", fmt.Sprintf(`"after":[%q]`, planID)))
	queuePostedID(t, join, joinBody)
	r := startQueuedNight(t, e)
	e.mu.Lock()
	plan, merge := r.getStep("plan.md"), r.getStep("merge.md")
	plan.Next = time.Now().Add(time.Hour) // nothing starts until the test ends plan.md
	e.mu.Unlock()
	e.startLoop()

	// plan.md ends under the lock while the loop waits for it, as a step that
	// finishes during the wait does; the join it releases starts after that.
	holdLockWhileLoopWaits(t, e)
	transition(r, plan, change{state: "done", save: func() error { return e.persist(r) }}, time.Now())
	finished := plan.Finished
	e.mu.Unlock()

	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		e.mu.Lock()
		started := merge.Started
		e.mu.Unlock()
		if !started.IsZero() {
			if started.Before(finished) {
				t.Fatalf("merge.md started at %s, before plan.md finished at %s", started, finished)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("merge.md never started")
		}
	}
	if got := finish(t, e, r.ID, ended); got.getStep("merge.md").Status != "done" {
		t.Fatalf("merge.md ended as %s", got.getStep("merge.md").Status)
	}
}
