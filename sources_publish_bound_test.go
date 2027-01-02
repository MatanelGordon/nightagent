package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// failTry makes one try of the copy of p fail (or succeed, when the source has
// no error) and waits until it is over. The due time is cleared first, so that
// no real waiting is needed.
func failTry(e *engine, p *step) {
	e.mu.Lock()
	p.Publish.Next = time.Time{}
	e.dispatch(time.Now())
	e.mu.Unlock()
	e.tasks.Wait()
}

func publishOf(e *engine, p *step) publishState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return *p.Publish
}

// rowOfFailures puts the copy of p in the middle of a row of failures.
func rowOfFailures(t *testing.T, e *engine, r *run, p *step, tries int, first time.Time) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	p.Publish = &publishState{State: "queued", Next: time.Now().Add(time.Hour), Tries: tries, Error: "earlier", First: first}
	must(t, e.persist(r))
}

func TestPublishGivesUpAfterTries(t *testing.T) {
	e, src, r, p := publishTestRun(t, "tries")
	src.publishErr = errors.New("storage is down")
	first := time.Now().Add(-time.Hour)
	rowOfFailures(t, e, r, p, maxPublishTries-2, first)
	failTry(e, p)
	got := publishOf(e, p)
	if got.State != "queued" || got.Tries != maxPublishTries-1 || got.Next.IsZero() {
		t.Fatalf("after failure %d = %+v, want it queued with a next try", maxPublishTries-1, got)
	}
	failTry(e, p)
	got = publishOf(e, p)
	if got.State != "failed" || got.Tries != maxPublishTries || !got.Next.IsZero() || got.Error != "storage is down" || !got.First.Equal(first) {
		t.Fatalf("after failure %d = %+v, want failed, no next try, the last error and the first time", maxPublishTries, got)
	}
	if saved := savedPublish(t, e, r); saved.State != "failed" || saved.Tries != maxPublishTries {
		t.Fatalf("saved copy = %+v", saved)
	}
	// Nothing is tried for a copy that gave up.
	dispatchPublishTest(e, time.Now().Add(365*24*time.Hour))
	e.tasks.Wait()
	if publishOf(e, p).Tries != maxPublishTries || len(src.published) != 0 {
		t.Fatalf("a failed copy was tried again: %+v", publishOf(e, p))
	}
}

func TestPublishGivesUpAfterSevenDays(t *testing.T) {
	e, src, r, p := publishTestRun(t, "days")
	src.publishErr = errors.New("permission denied")
	rowOfFailures(t, e, r, p, 3, time.Now().Add(-maxPublishAge+time.Hour))
	failTry(e, p)
	if got := publishOf(e, p); got.State != "queued" || got.Tries != 4 {
		t.Fatalf("a try within the time limit = %+v, want it queued", got)
	}
	rowOfFailures(t, e, r, p, 3, time.Now().Add(-maxPublishAge-time.Minute))
	failTry(e, p)
	got := publishOf(e, p)
	if got.State != "failed" || got.Tries != 4 || !got.Next.IsZero() || got.Error != "permission denied" {
		t.Fatalf("a try after the time limit = %+v, want failed after 4 tries", got)
	}
}

func TestPublishGivesUpOnlyAfterATry(t *testing.T) {
	t.Run("a copy that is past its time limit and works is copied", func(t *testing.T) {
		e, src, r, p := publishTestRun(t, "works")
		rowOfFailures(t, e, r, p, 3, time.Now().Add(-2*maxPublishAge))
		failTry(e, p)
		if got := publishOf(e, p); got.State != "done" || len(src.published) != 1 {
			t.Fatalf("copy = %+v, published %d", got, len(src.published))
		}
	})
	t.Run("a source that is off tries nothing and ends nothing", func(t *testing.T) {
		e, src, r, p := publishTestRun(t, "off")
		rowOfFailures(t, e, r, p, maxPublishTries+5, time.Now().Add(-2*maxPublishAge))
		src.config.Enabled = false
		before := publishOf(e, p)
		before.Next = time.Time{} // failTry makes it due
		failTry(e, p)
		if got := publishOf(e, p); got != before || len(src.published) != 0 {
			t.Fatalf("copy while the source is off = %+v, want %+v", got, before)
		}
		src.config.Enabled = true
		src.publishErr = errors.New("still down")
		failTry(e, p)
		if got := publishOf(e, p); got.State != "failed" || got.Tries != maxPublishTries+6 {
			t.Fatalf("copy after one try with the source on = %+v, want failed", got)
		}
	})
}

func TestPublishGivesUpNotForAStop(t *testing.T) {
	e, src, r, p := publishTestRun(t, "stop")
	blocked, reached := make(chan struct{}), make(chan struct{}, 1)
	src.slow, src.reached = blocked, reached
	rowOfFailures(t, e, r, p, maxPublishTries-1, time.Now().Add(-2*maxPublishAge))
	dispatchPublishTest(e, time.Now().Add(2*time.Hour))
	waitReached(t, reached)
	e.shutdown("signal", nil) // ends the try that is blocked and waits for it
	got := publishOf(e, p)
	if got.State != "queued" || got.Tries != maxPublishTries-1 {
		t.Fatalf("copy cut short by the stop = %+v, want it queued with the same tries", got)
	}
}

func TestPublishGivesUpWithACopyFromBefore(t *testing.T) {
	e, src, r, p := publishTestRun(t, "saved")
	src.publishErr = errors.New("storage is down")
	must(t, os.WriteFile(e.statePath(r.ID), savedRunWith(t, e, r, func(p *step) {
		p.Publish = &publishState{State: "queued", Tries: 5, Error: "old"}
	}), 0600))
	e.mu.Lock()
	e.runs = nil
	must(t, e.recover())
	p = e.getRun(r.ID).getStep(p.Name)
	e.mu.Unlock()
	if p.Publish.Tries != 5 || !p.Publish.First.IsZero() {
		t.Fatalf("loaded copy = %+v", p.Publish)
	}
	before := time.Now()
	failTry(e, p)
	got := publishOf(e, p)
	if got.State != "queued" || got.Tries != 6 || got.First.Before(before) || got.First.After(time.Now()) {
		t.Fatalf("first failure of a saved copy = %+v, want queued with a first time of now", got)
	}
}

func TestPublishGivesUpFirstTimeIsNotWrittenWhenZero(t *testing.T) {
	raw, err := json.Marshal(publishState{State: "queued"})
	must(t, err)
	if strings.Contains(string(raw), "first_failed") {
		t.Fatalf("a zero first time was written: %s", raw)
	}
}

// savedRunWith is the saved form of r after change was applied to its step, on a
// copy so that the engine's own run is left alone.
func savedRunWith(t *testing.T, e *engine, r *run, change func(*step)) []byte {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	raw, err := json.Marshal(r)
	must(t, err)
	var copy run
	must(t, json.Unmarshal(raw, &copy))
	change(copy.Steps[0])
	raw, err = json.MarshalIndent(&copy, "", "  ")
	must(t, err)
	return raw
}

func TestPublishGivesUpThenCopyNowStartsAFreshRow(t *testing.T) {
	e, src, r, p := publishTestRun(t, "again")
	src.publishErr = errors.New("storage is down")
	rowOfFailures(t, e, r, p, maxPublishTries-1, time.Now().Add(-time.Hour))
	failTry(e, p)
	if publishOf(e, p).State != "failed" {
		t.Fatalf("copy = %+v, want failed", publishOf(e, p))
	}
	response, answer := copyNowRequest(t, e, r.ID, p.Name)
	if response.Code != http.StatusAccepted || answer["publish"] == nil {
		t.Fatalf("Copy now on a failed copy answered %d: %s", response.Code, response.Body.String())
	}
	got := publishOf(e, p)
	if got.State != "queued" || got.Tries != 0 || !got.First.IsZero() || got.Next.After(time.Now()) || got.Error != "storage is down" {
		t.Fatalf("copy after Copy now = %+v, want queued, due, a fresh row and the last error", got)
	}
	if saved := savedPublish(t, e, r); saved.State != "queued" || saved.Tries != 0 {
		t.Fatalf("saved copy = %+v", saved)
	}
	failTry(e, p)
	if got = publishOf(e, p); got.State != "queued" || got.Tries != 1 || got.First.IsZero() {
		t.Fatalf("first failure of the new row = %+v", got)
	}
	src.mu.Lock()
	src.publishErr = nil
	src.mu.Unlock()
	failTry(e, p)
	if publishOf(e, p).State != "done" {
		t.Fatalf("copy after the source works = %+v", publishOf(e, p))
	}
	// The other states stay refused.
	response, answer = copyNowRequest(t, e, r.ID, p.Name)
	if response.Code != http.StatusConflict || answer["code"] != "copy_not_pending" {
		t.Fatalf("Copy now on a done copy answered %d: %s", response.Code, response.Body.String())
	}
}

func TestPublishGivesUpThenAChangedConnectionStartsAFreshRow(t *testing.T) {
	e, settingsOf := connectionEngine(t, "team")
	root := t.TempDir()
	must(t, e.reopenSources(settingsOf(sourceYAML(root, "30s", "team"))))
	p := e.runs[0].Steps[0]
	first := time.Now().Add(-time.Hour)
	p.Publish = &publishState{State: "failed", Tries: maxPublishTries, Error: "expired key", First: first}
	must(t, e.persist(e.runs[0]))
	must(t, e.reopenSources(settingsOf(sourceYAML(root, "30s", "team"))))
	if p.Publish.State != "failed" {
		t.Fatalf("a save that changed nothing touched the copy: %+v", p.Publish)
	}
	must(t, e.reopenSources(settingsOf(sourceYAML(root, "45s", "team"))))
	want := publishState{State: "queued", Error: "expired key"}
	if *p.Publish != want {
		t.Fatalf("copy after the change = %+v, want %+v", p.Publish, want)
	}
	if saved := savedPublish(t, e, e.runs[0]); saved != want {
		t.Fatalf("saved copy = %+v, want %+v", saved, want)
	}
}

func TestPublishGivesUpThenTheSourceIsRemoved(t *testing.T) {
	e, settingsOf := connectionEngine(t, "team")
	must(t, e.reopenSources(settingsOf(sourceYAML(t.TempDir(), "30s", "team"))))
	p := e.runs[0].Steps[0]
	p.Publish = &publishState{State: "failed", Tries: maxPublishTries, Error: "expired key", First: time.Now().Add(-time.Hour)}
	must(t, e.persist(e.runs[0]))
	must(t, e.reopenSources(settingsOf("")))
	if p.Publish.State != "skipped" || p.Publish.Error != errSourceGone.Error() || !p.Publish.Next.IsZero() {
		t.Fatalf("failed copy of a removed source = %+v, want skipped", p.Publish)
	}
	if saved := savedPublish(t, e, e.runs[0]); saved.State != "skipped" {
		t.Fatalf("saved copy = %+v", saved)
	}
}

func TestPublishGivesUpAndSurvivesAReload(t *testing.T) {
	e, src, r, p := publishTestRun(t, "reload")
	first := time.Now().Add(-time.Hour).Truncate(time.Second)
	e.mu.Lock()
	p.Publish = &publishState{State: "failed", Tries: maxPublishTries, Error: "storage is down", First: first}
	must(t, e.persist(r))
	e.runs = nil
	must(t, e.recover())
	p = e.getRun(r.ID).getStep(p.Name)
	e.mu.Unlock()
	got := publishOf(e, p)
	if got.State != "failed" || got.Tries != maxPublishTries || got.Error != "storage is down" || !got.First.Equal(first) || !got.Next.IsZero() {
		t.Fatalf("copy after a reload = %+v", got)
	}
	dispatchPublishTest(e, time.Now().Add(time.Hour))
	e.tasks.Wait()
	if len(src.published) != 0 {
		t.Fatal("a failed copy was tried after a reload")
	}
	// A failed copy of a source that is gone is skipped on load, like a waiting one.
	e.mu.Lock()
	e.sources.Store(&sourceSet{byID: map[string]source{}})
	e.runs = nil
	must(t, e.recover())
	skipped := *e.getRun(r.ID).getStep(p.Name).Publish
	e.mu.Unlock()
	if skipped.State != "skipped" || skipped.Error != errSourceGone.Error() {
		t.Fatalf("failed copy of a removed source after a reload = %+v", skipped)
	}
}

func TestPublishGivesUpEvent(t *testing.T) {
	got := captureEvents(t)
	e, src, r, p := publishTestRun(t, "event")
	src.publishErr = errors.New("storage is down")
	first := time.Now().Add(-3 * time.Hour)
	rowOfFailures(t, e, r, p, maxPublishTries-1, first)
	failTry(e, p)
	gaveUp := got.named("source.publish_gave_up")
	if len(gaveUp) != 1 || gaveUp[0].Level != "error" || len(got.named("source.publish_failed")) != 0 {
		t.Fatalf("events: gave up %+v, failed %+v", gaveUp, got.named("source.publish_failed"))
	}
	record := gaveUp[0]
	if record.Data["source"] != "event" || fmt.Sprint(record.Data["tries"]) != fmt.Sprint(maxPublishTries) || record.Data["err"] == nil || record.Data["first_failed_at"] == nil || record.Data["duration_ms"] == nil {
		t.Fatalf("fields = %+v", record.Data)
	}
	if !strings.Contains(record.Message, "after 100 tries") || !strings.Contains(record.Message, "Copy now") || strings.Contains(record.Message, "tried again") {
		t.Fatalf("message = %q", record.Message)
	}
	// An earlier failure still says that a retry comes.
	rowOfFailures(t, e, r, p, 1, first)
	failTry(e, p)
	if len(got.named("source.publish_failed")) != 1 {
		t.Fatalf("events after an ordinary failure: %+v", got.named("source.publish_failed"))
	}
}

func TestPublishGivesUpThenCopyNowThatCannotBeSavedChangesNothing(t *testing.T) {
	e, _, r, p := publishTestRun(t, "save")
	e.mu.Lock()
	p.Publish = &publishState{State: "failed", Tries: maxPublishTries, Error: "storage is down", First: time.Now().Add(-time.Hour)}
	before := *p.Publish
	must(t, e.persist(r))
	e.mu.Unlock()
	folderInPlace(t, e, r.ID)
	response, _ := copyNowRequest(t, e, r.ID, p.Name)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("save failure answered %d", response.Code)
	}
	if got := publishOf(e, p); got != before {
		t.Fatalf("copy after a refused save = %+v, want %+v", got, before)
	}
}
