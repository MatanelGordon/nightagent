package main

import (
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// markerDate is what the slow marker of these tests says.
const markerDate = "2026-12-01T00:00:00Z"

// slowMarker puts a FIFO in place of results/.history-since: a read of it
// waits until the test writes the date, as on a share that is slow to answer.
func slowMarker(t *testing.T, s *settings) string {
	t.Helper()
	marker := filepath.Join(s.folder("results"), historySinceFile)
	must(t, syscall.Mkfifo(marker, 0600))
	return marker
}

// answerMarker waits until a request opens the slow marker, checks that e.mu
// is free while the request waits for it, and writes the date. It reports
// whether the marker was opened within wait.
func answerMarker(t *testing.T, e *engine, marker, path string, wait time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(wait)
	w, err := os.OpenFile(marker, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	for errors.Is(err, syscall.ENXIO) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		w, err = os.OpenFile(marker, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	}
	if errors.Is(err, syscall.ENXIO) {
		return false
	}
	must(t, err)
	defer w.Close()
	free := false
	for end := time.Now().Add(time.Second); !free && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if free = e.mu.TryLock(); free {
			e.mu.Unlock()
		}
	}
	if !free {
		t.Errorf("%s holds e.mu while it reads %s", path, historySinceFile)
	}
	_, err = w.WriteString(markerDate)
	must(t, err)
	return true
}

// sendAsync sends a request on its own goroutine.
func sendAsync(e *engine, path string) <-chan *httptest.ResponseRecorder {
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- send(e, "GET", path, "", nil) }()
	return done
}

// TestHistoryMarkerUnlocked: the history reads and the retention round look at
// results/.history-since without e.mu, so a slow share holds up only them, and
// a download does not look at it at all.
func TestHistoryMarkerUnlocked(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	id := finishedHistoryRun(t, e, time.Now(), "manual", historyInboxPrompt(s, "1a-slow.md", "Slow"))
	marker := slowMarker(t, s)
	for _, path := range []string{"/api/history", "/api/history/" + id + "/1a-slow.md"} {
		done := sendAsync(e, path)
		if !answerMarker(t, e, marker, path, 5*time.Second) {
			t.Fatalf("%s did not read %s", path, historySinceFile)
		}
		if response := <-done; response.Code != 200 || !strings.Contains(response.Body.String(), `"removes_at":"`) {
			t.Errorf("%s answered %d %s", path, response.Code, response.Body)
		}
	}

	swept := make(chan struct{})
	go func() { e.removeOldPrompts(time.Now()); close(swept) }()
	if !answerMarker(t, e, marker, "the retention round", 5*time.Second) {
		t.Fatalf("the retention round did not read %s", historySinceFile)
	}
	<-swept

	path := "/api/history/" + id + "/1a-slow.md/raw"
	done := sendAsync(e, path)
	select {
	case response := <-done:
		if response.Code != 200 || response.Body.String() != "Slow" {
			t.Errorf("%s answered %d %s", path, response.Code, response.Body)
		}
	case <-time.After(2 * time.Second):
		t.Errorf("%s waits for %s", path, historySinceFile)
		answerMarker(t, e, marker, path, 5*time.Second)
		<-done
	}
}
