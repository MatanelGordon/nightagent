package main

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// markerDate is what the slow marker of these tests says.
const markerDate = "2026-12-01T00:00:00Z"

const markerWait = 5 * time.Second

type markerGate struct {
	reading chan struct{}
	answer  chan struct{}
}

// slowMarker stops each read of results/.history-since until the test answers,
// as a share that is slow to answer would. A FIFO cannot do this reliably on
// Darwin, where its reader can miss the writer's close and wait forever for EOF.
func slowMarker(t *testing.T) *markerGate {
	t.Helper()
	marker := &markerGate{reading: make(chan struct{}), answer: make(chan struct{})}
	previous := readHistorySince
	readHistorySince = func(string) ([]byte, error) {
		select {
		case marker.reading <- struct{}{}:
		case <-time.After(markerWait):
			return nil, errors.New("test timed out reporting a history marker read")
		}
		select {
		case <-marker.answer:
			return []byte(markerDate), nil
		case <-time.After(markerWait):
			return nil, errors.New("test timed out waiting for a history marker answer")
		}
	}
	t.Cleanup(func() { readHistorySince = previous })
	return marker
}

// answerMarker waits until a request reads the slow marker, checks that e.mu
// is free while the request waits for it, and answers with the date. It reports
// whether the marker was read within wait.
func answerMarker(t *testing.T, e *engine, marker *markerGate, path string, wait time.Duration) bool {
	t.Helper()
	select {
	case <-marker.reading:
	case <-time.After(wait):
		return false
	}
	if e.mu.TryLock() {
		e.mu.Unlock()
	} else {
		t.Errorf("%s holds e.mu while it reads %s", path, historySinceFile)
	}
	select {
	case marker.answer <- struct{}{}:
		return true
	case <-time.After(wait):
		t.Errorf("%s did not accept the %s answer", path, historySinceFile)
		return false
	}
}

// sendAsync sends a request on its own goroutine.
func sendAsync(e *engine, path string) <-chan *httptest.ResponseRecorder {
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- send(e, "GET", path, "", nil) }()
	return done
}

func awaitResponse(t *testing.T, done <-chan *httptest.ResponseRecorder, path string) *httptest.ResponseRecorder {
	t.Helper()
	select {
	case response := <-done:
		return response
	case <-time.After(markerWait):
		t.Fatalf("%s did not answer within %s", path, markerWait)
		return nil
	}
}

// TestHistoryMarkerUnlocked: the history reads and the retention round look at
// results/.history-since without e.mu, so a slow share holds up only them, and
// a download does not look at it at all.
func TestHistoryMarkerUnlocked(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	id := finishedHistoryRun(t, e, time.Now(), "manual", historyInboxPrompt(s, "1a-slow.md", "Slow"))
	marker := slowMarker(t)
	for _, path := range []string{"/api/history", "/api/history/" + id + "/1a-slow.md"} {
		done := sendAsync(e, path)
		if !answerMarker(t, e, marker, path, markerWait) {
			t.Fatalf("%s did not read %s", path, historySinceFile)
		}
		if response := awaitResponse(t, done, path); response.Code != 200 || !strings.Contains(response.Body.String(), `"removes_at":"`) {
			t.Errorf("%s answered %d %s", path, response.Code, response.Body)
		}
	}

	swept := make(chan struct{})
	go func() { e.removeOldPrompts(time.Now()); close(swept) }()
	if !answerMarker(t, e, marker, "the retention round", markerWait) {
		t.Fatalf("the retention round did not read %s", historySinceFile)
	}
	select {
	case <-swept:
	case <-time.After(markerWait):
		t.Fatalf("the retention round did not finish within %s", markerWait)
	}

	path := "/api/history/" + id + "/1a-slow.md/raw"
	done := sendAsync(e, path)
	select {
	case response := <-done:
		if response.Code != 200 || response.Body.String() != "Slow" {
			t.Errorf("%s answered %d %s", path, response.Code, response.Body)
		}
	case <-time.After(2 * time.Second):
		t.Errorf("%s waits for %s", path, historySinceFile)
		if answerMarker(t, e, marker, path, markerWait) {
			awaitResponse(t, done, path)
		}
	}
}
