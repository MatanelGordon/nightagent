package main

import (
	"testing"
	"time"
)

// Copy now on a waiting copy that is overdue moves the first failure on by the
// overdue time, as the scheduler does: the time in which nothing was tried
// must not count, whichever way the copy is started.
func TestPublishCopyNowMovesFirstOnByTheOverdueTime(t *testing.T) {
	e, _, r, p := publishTestRun(t, "overdue")
	now := time.Now().Truncate(time.Second)
	first := now.Add(-8 * 24 * time.Hour)
	next := first.Add(time.Minute)
	e.mu.Lock()
	p.Publish = &publishState{State: "queued", Next: next, Tries: 1, Error: "earlier", First: first}
	must(t, e.persist(r))
	_, err := e.copyNow(r.ID, p.Name, now)
	e.mu.Unlock()
	must(t, err)
	want := first.Add(now.Sub(next))
	if got := publishOf(e, p); got.Tries != 1 || !got.First.Equal(want) || !got.Next.Equal(now) {
		t.Fatalf("copy after Copy now = %+v, want first %s, next %s and one try", got, want, now)
	}
	if saved := savedPublish(t, e, r); !saved.First.Equal(want) {
		t.Fatalf("saved first = %s, want %s", saved.First, want)
	}
}

// A copy that runs when the connection changes gets its fresh row at once, so
// that a stop or a crash in that try cannot bring the old count back.
func TestPublishChangedConnectionResetsARunningCopy(t *testing.T) {
	e, settingsOf := connectionEngine(t, "team")
	root := t.TempDir()
	must(t, e.reopenSources(settingsOf(sourceYAML(root, "30s", "team"))))
	p := e.runs[0].Steps[0]
	p.Publish = &publishState{State: "publishing", Tries: maxPublishTries - 1, Error: "expired key", First: time.Now().Add(-time.Hour)}
	must(t, e.persist(e.runs[0]))
	must(t, e.reopenSources(settingsOf(sourceYAML(root, "45s", "team"))))
	want := publishState{State: "publishing", Error: "expired key"}
	if *p.Publish != want {
		t.Fatalf("running copy after the change = %+v, want %+v", p.Publish, want)
	}
	if saved := savedPublish(t, e, e.runs[0]); saved != want {
		t.Fatalf("saved copy = %+v, want %+v", saved, want)
	}
	// With nothing to reset, nothing is written.
	must(t, e.reopenSources(settingsOf(sourceYAML(root, "60s", "team"))))
	if *p.Publish != want {
		t.Fatalf("running copy after a second change = %+v, want %+v", p.Publish, want)
	}
}

// A copy that was running when the service ended without a stop: how long the
// service was off is not known, so its first failure is dropped. The try counts:
// a service that is killed in every try would otherwise never come to an end.
func TestPublishRecoverOfARunningCopyDropsFirst(t *testing.T) {
	e, _, r, p := publishTestRun(t, "crash")
	e.mu.Lock()
	p.Publish = &publishState{State: "publishing", Tries: 3, Error: "earlier", First: time.Now().Add(-5 * 24 * time.Hour)}
	must(t, e.persist(r))
	e.runs = nil
	must(t, e.recover())
	p = e.getRun(r.ID).getStep(p.Name)
	e.mu.Unlock()
	got := publishOf(e, p)
	if got.State != "queued" || got.Tries != 4 || !got.First.IsZero() || got.Next.After(time.Now()) {
		t.Fatalf("running copy after a restart = %+v, want queued, due, 4 tries and no first time", got)
	}
}

// A copy that still works after the connection changed went to the old place, so
// the new one gets the answers too. Without answers at the new one it is done.
func TestPublishThatWorksWithTheOldConnectionIsMadeAgain(t *testing.T) {
	for _, test := range []struct{ name, outputs, state string }{
		{"another answers folder", "elsewhere", "queued"},
		{"no answers folder any more", "", "done"},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, src, r, p := publishTestRun(t, "team")
			blocked, reached := make(chan struct{}), make(chan struct{}, 1)
			src.slow, src.reached = blocked, reached
			rowOfFailures(t, e, r, p, 3, time.Now().Add(-time.Hour))
			dispatchPublishTest(e, time.Now().Add(2*time.Hour))
			waitReached(t, reached)
			config := src.Config()
			config.Fields = map[string]any{"outputs": test.outputs}
			corrected := newMemorySource(config)
			e.mu.Lock()
			e.sources.Store(replaceTestSource(e.currentSources(), corrected))
			e.mu.Unlock()
			close(blocked)
			e.tasks.Wait()
			got := publishOf(e, p)
			if got.State != test.state || got.Error != "" {
				t.Fatalf("copy after the old connection worked = %+v, want %s without an error", got, test.state)
			}
			if test.state == "done" {
				return
			}
			if got.Tries != 0 || !got.First.IsZero() || got.Next.After(time.Now()) {
				t.Fatalf("copy to the new place = %+v, want a fresh row, due now", got)
			}
			dispatchPublishTest(e, time.Now())
			e.tasks.Wait()
			if got := publishOf(e, p); got.State != "done" || len(corrected.published) != 1 {
				t.Fatalf("copy = %+v, %d copies at the new place, want it done there", got, len(corrected.published))
			}
		})
	}
}

// A rerun removes the old answer, so its copy goes too: Copy now would say
// "Copied" with nothing to copy.
func TestPublishStateGoesWithTheAnswerOfARerun(t *testing.T) {
	e, _, r, p := publishTestRun(t, "again")
	e.mu.Lock()
	defer e.mu.Unlock()
	p.Attempts = 1
	p.Publish = &publishState{State: "failed", Tries: maxPublishTries, Error: "storage is down"}
	must(t, e.persist(r))
	must(t, e.control(r, p, "rerun"))
	if p.Publish != nil {
		t.Fatalf("copy after a rerun = %+v, want none", p.Publish)
	}
	if _, err := e.copyNow(r.ID, p.Name, time.Now()); err == nil {
		t.Fatal("Copy now was accepted without an answer")
	}
}

// History is encoded after the lock is released, so it must not share the state
// that a copy writes to.
func TestHistoryHasItsOwnCopyOfThePublishState(t *testing.T) {
	e, _, r, p := publishTestRun(t, "view")
	e.mu.Lock()
	defer e.mu.Unlock()
	entry := historyView(e.s, r, p, time.Time{}, false)
	p.Publish.State = "publishing"
	if entry.Publish == nil || entry.Publish.State != "queued" {
		t.Fatalf("history entry = %+v, want the state of the moment it was made", entry.Publish)
	}
}
