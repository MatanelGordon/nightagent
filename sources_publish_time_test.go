package main

import (
	"errors"
	"testing"
	"time"
)

// The limit by time counts the time in which a copy is tried, not the time in
// which nothing is tried (source off, service stopped).
func TestPublishTimeWithoutTriesDoesNotCount(t *testing.T) {
	if maxPublishAge != 4*24*time.Hour {
		t.Fatalf("maxPublishAge = %s, want 4 days", maxPublishAge)
	}
	t.Run("a source that was off for eight days", func(t *testing.T) {
		e, src, r, p := publishTestRun(t, "offdays")
		src.publishErr = errors.New("not ready yet")
		first := time.Now().Add(-8 * 24 * time.Hour)
		e.mu.Lock()
		p.Publish = &publishState{State: "queued", Next: first.Add(time.Minute), Tries: 1, Error: "earlier", First: first}
		must(t, e.persist(r))
		e.mu.Unlock()
		src.config.Enabled = false
		dispatchPublishTest(e, time.Now())
		e.tasks.Wait()
		if got := publishOf(e, p); got.Tries != 1 || !got.First.Equal(first) {
			t.Fatalf("copy while the source is off = %+v", got)
		}
		src.config.Enabled = true
		dispatchPublishTest(e, time.Now())
		e.tasks.Wait()
		got := publishOf(e, p)
		if got.State != "queued" || got.Tries != 2 || time.Since(got.First) > time.Hour {
			t.Fatalf("first try after eight days off = %+v, want queued with try 2 and a first time that moved on", got)
		}
	})
	t.Run("a copy that is tried at once keeps its first time", func(t *testing.T) {
		e, src, r, p := publishTestRun(t, "nowait")
		src.publishErr = errors.New("down")
		first := time.Now().Add(-time.Hour)
		rowOfFailures(t, e, r, p, 2, first)
		failTry(e, p)
		if got := publishOf(e, p); !got.First.Equal(first) {
			t.Fatalf("first time = %s, want %s", got.First, first)
		}
	})
}

// stopNow ends the engine's stop channel by hand, the way shutdown does, so that
// the stop comes while the end of a try waits for e.mu.
func stopNow(e *engine) {
	e.ending.Do(func() { close(e.stop) })
}

func TestPublishTryThatEndsWhileTheServiceStops(t *testing.T) {
	setTimeout := func(t *testing.T, d time.Duration) {
		earlier := publishTimeout
		publishTimeout = d
		t.Cleanup(func() { publishTimeout = earlier })
	}
	// try holds e.mu from the start of the try until the stop is over, so
	// that the end of the try meets a closed stop channel.
	try := func(t *testing.T, e *engine, src *memorySource, pause func(blocked chan struct{})) {
		blocked, reached := make(chan struct{}), make(chan struct{}, 1)
		src.slow, src.reached = blocked, reached
		e.mu.Lock()
		e.dispatch(time.Now().Add(2 * time.Hour))
		waitReached(t, reached)
		pause(blocked)
		stopNow(e)
		time.Sleep(100 * time.Millisecond) // the stop reaches the context of the try
		e.mu.Unlock()
		e.tasks.Wait()
	}
	t.Run("a try that reached its own time limit counts", func(t *testing.T) {
		setTimeout(t, 30*time.Millisecond)
		e, src, r, p := publishTestRun(t, "deadline")
		rowOfFailures(t, e, r, p, maxPublishTries-1, time.Now().Add(-time.Hour))
		try(t, e, src, func(chan struct{}) { time.Sleep(300 * time.Millisecond) })
		if got := publishOf(e, p); got.State != "failed" || got.Tries != maxPublishTries {
			t.Fatalf("copy whose try ran out of time when the service stopped = %+v, want failed after %d tries", got, maxPublishTries)
		}
	})
	t.Run("a try that worked is done", func(t *testing.T) {
		e, src, r, p := publishTestRun(t, "worked")
		rowOfFailures(t, e, r, p, 3, time.Now().Add(-time.Hour))
		try(t, e, src, func(blocked chan struct{}) { close(blocked); time.Sleep(100 * time.Millisecond) })
		if got := publishOf(e, p); got.State != "done" || len(src.published) != 1 {
			t.Fatalf("copy that worked when the service stopped = %+v, published %d", got, len(src.published))
		}
	})
}

// A changed connection starts a fresh row of tries for every copy of the
// source that waits, not only for one that gave up.
func TestPublishChangedConnectionStartsAFreshRow(t *testing.T) {
	t.Run("a copy that waits with tries", func(t *testing.T) {
		e, settingsOf := connectionEngine(t, "team")
		root := t.TempDir()
		must(t, e.reopenSources(settingsOf(sourceYAML(root, "30s", "team"))))
		p := e.runs[0].Steps[0]
		p.Publish = &publishState{State: "queued", Tries: maxPublishTries - 1, Error: "expired key", First: time.Now().Add(-time.Hour)}
		must(t, e.persist(e.runs[0]))
		must(t, e.reopenSources(settingsOf(sourceYAML(root, "45s", "team"))))
		want := publishState{State: "queued", Error: "expired key"}
		if *p.Publish != want {
			t.Fatalf("copy after the change = %+v, want %+v", p.Publish, want)
		}
		if saved := savedPublish(t, e, e.runs[0]); saved != want {
			t.Fatalf("saved copy = %+v, want %+v", saved, want)
		}
	})
	t.Run("a copy that runs with the old connection at the last try", func(t *testing.T) {
		e, src, r, p := publishTestRun(t, "team")
		blocked, reached := make(chan struct{}), make(chan struct{}, 1)
		src.slow, src.reached = blocked, reached
		src.publishErr = errors.New("the key expired")
		rowOfFailures(t, e, r, p, maxPublishTries-1, time.Now().Add(-time.Hour))
		dispatchPublishTest(e, time.Now().Add(2*time.Hour))
		waitReached(t, reached)
		config := src.Config()
		config.Fields = map[string]any{"outputs": "outputs", "token": "new"}
		e.mu.Lock()
		e.sources.Store(replaceTestSource(e.currentSources(), newMemorySource(config)))
		e.mu.Unlock()
		close(blocked)
		e.tasks.Wait()
		got := publishOf(e, p)
		if got.State != "queued" || got.Tries != 0 || !got.First.IsZero() || got.Next.After(time.Now()) {
			t.Fatalf("copy after the old connection failed at try %d = %+v, want a fresh row, due now", maxPublishTries, got)
		}
	})
}

// A restart gives a copy that gave up one more try: the way to use a password
// that was put right in the environment. It keeps its tries, so one more
// failure ends it again.
func TestPublishGivesUpThenARestartTriesOnceMore(t *testing.T) {
	e, src, r, p := publishTestRun(t, "restart")
	src.publishErr = errors.New("expired key")
	first := time.Now().Add(-time.Hour).Truncate(time.Second)
	e.mu.Lock()
	p.Publish = &publishState{State: "failed", Tries: maxPublishTries, Error: "expired key", First: first}
	must(t, e.persist(r))
	e.runs = nil
	must(t, e.recover())
	p = e.getRun(r.ID).getStep(p.Name)
	e.mu.Unlock()
	got := publishOf(e, p)
	if got.State != "queued" || got.Tries != maxPublishTries || !got.First.Equal(first) || got.Next.After(time.Now()) {
		t.Fatalf("failed copy after a restart = %+v, want queued, due, with its tries and first time", got)
	}
	if saved := savedPublish(t, e, e.runs[0]); saved.State != "queued" {
		t.Fatalf("saved copy = %+v", saved)
	}
	failTry(e, p)
	if got = publishOf(e, p); got.State != "failed" || got.Tries != maxPublishTries+1 {
		t.Fatalf("one more failure = %+v, want failed again", got)
	}
}

func TestSourceStatusCountsCopiesThatGaveUp(t *testing.T) {
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	src := publishMemory("gaveup")
	e := withSources(t, s, src)
	e.runs = []*run{{Steps: []*step{
		{Source: "gaveup", Publish: &publishState{State: "queued"}},
		{Source: "gaveup", Publish: &publishState{State: "failed"}},
		{Source: "gaveup", Publish: &publishState{State: "failed"}},
		{Source: "other", Publish: &publishState{State: "failed"}},
		{Source: "gaveup", Publish: &publishState{State: "done"}},
	}}}
	status := sourceHealthStatus(t, e, src.Config())
	if status["copies_waiting"] != 1 || status["copies_failed"] != 2 {
		t.Fatalf("status = %v, want 1 copy waiting and 2 that gave up", status)
	}
}
