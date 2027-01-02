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
// service was off is not known, so its first failure is dropped. Its tries stay
// and still bound the row.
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
	if got.State != "queued" || got.Tries != 3 || !got.First.IsZero() || got.Next.After(time.Now()) {
		t.Fatalf("running copy after a restart = %+v, want queued, due, 3 tries and no first time", got)
	}
}
