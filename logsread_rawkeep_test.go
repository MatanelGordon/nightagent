package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// The full text of a long row is read and hidden once: its parts and its
// download come from it, and a file that changed makes it again. Raw requests
// make at most four texts at once, and a download takes a place of the four.

// logRawTestBig is a step log with a tool result of n bytes, then a short line.
func logRawTestBig(t *testing.T, s *settings, at where, n int) string {
	t.Helper()
	encoded, err := json.Marshal(strings.Repeat("output of a long build ", n/23))
	must(t, err)
	big := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"x","content":` + string(encoded) + `,"is_error":false}]}}`
	path := logReadTestSession(t, s, at, []string{big, "[stderr] after it"}, []int64{logReadTestDay.UnixMilli(), logReadTestDay.UnixMilli() + 1}, time.Time{})
	return path
}

func logRawTestForget() {
	logRawKept.Lock()
	logRawKept.entries = nil
	logRawKept.Unlock()
}

func TestLogRawOnce(t *testing.T) {
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
	path := logRawTestBig(t, s, place, 3<<20)
	ref := logRef{Run: place.Run, Step: place.Step, Offset: 0, Part: 0}.String()
	info, err := os.Stat(path)
	must(t, err)
	logRawTestForget()
	t.Cleanup(logRawTestForget)

	for _, view := range []string{"line", "text"} {
		before := logReadBytes.Load()
		response := httptest.NewRecorder()
		logsRawAnswer(response, httptest.NewRequest("GET", "/api/logs/raw", nil), logsRawAsk{ref: ref, view: view, download: true}, e.logRawText)
		if read := logReadBytes.Load() - before; response.Code != 200 || response.Body.Len() < 3<<20-1<<10 || read > info.Size()+64<<10 { // once, and the start of the line after it
			t.Errorf("view=%s: a download of a line of %d bytes read %d bytes, sent %d", view, info.Size(), read, response.Body.Len())
		}
		whole := response.Body.String()
		before = logReadBytes.Load()
		var parts strings.Builder
		for offset := 0; ; {
			part, err := e.logRaw(ref, view, offset, logsRawLength)
			must(t, err)
			parts.WriteString(part.Text)
			if offset = part.Next; offset == 0 || offset > 5*logsRawLength {
				break
			}
		}
		if read := logReadBytes.Load() - before; read > 64<<10 || !strings.HasPrefix(whole, parts.String()) {
			t.Errorf("view=%s: six parts read %d bytes again", view, read)
		}
	}
	// A log that grew gives the same text without reading the line again.
	logReadTestAppend(t, path, logReadTestDay.UnixMilli()+2, "[stderr] a new line")
	before := logReadBytes.Load()
	if _, err := e.logRaw(ref, "text", 0, 10); err != nil || logReadBytes.Load()-before > 64<<10 {
		t.Errorf("after the log grew: %v, read %d", err, logReadBytes.Load()-before)
	}
	// A log made again gives its new text.
	must(t, os.Remove(path))
	logReadTestSession(t, s, place, []string{`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"x","content":"the new text","is_error":false}]}}`}, []int64{logReadTestDay.UnixMilli()}, time.Time{})
	if part, err := e.logRaw(ref, "text", 0, 100); err != nil || part.Text != "the new text" {
		t.Errorf("a log made again gave %q, %v", part.Text, err)
	}
}

// TestLogRawPlaces: a download of a full text takes a place of the four long
// requests, and a part waits for one of the places of raw requests.
func TestLogRawPlaces(t *testing.T) {
	_, s, ask := logsFixture(t, "", nil)
	logReadTestSession(t, s, where{Run: logsTestRun, Step: logsTestStep}, []string{"[stderr] a line"}, []int64{logReadTestDay.UnixMilli()}, time.Time{})
	target := "/api/logs/raw?ref=" + logRef{Run: logsTestRun, Step: logsTestStep}.String()
	for i := 0; i < logsSlots; i++ {
		logsBusy <- struct{}{}
	}
	download, part := ask("GET", target+"&download=1"), ask("GET", target)
	for i := 0; i < logsSlots; i++ {
		<-logsBusy
	}
	if download.Code != http.StatusTooManyRequests || part.Code != 200 {
		t.Errorf("with four long requests: download %d, part %d %s", download.Code, part.Code, part.Body)
	}
	for i := 0; i < logsSlots; i++ {
		logsRawPlaces <- struct{}{}
	}
	done := make(chan int)
	go func() { done <- ask("GET", target).Code }()
	select {
	case code := <-done:
		t.Fatalf("a part did not wait for a place: %d", code)
	case <-time.After(100 * time.Millisecond):
	}
	<-logsRawPlaces
	select {
	case code := <-done:
		if code != 200 {
			t.Errorf("the part that waited: %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a part goes on waiting when a place is free")
	}
	for i := 1; i < logsSlots; i++ {
		<-logsRawPlaces
	}
	if len(logsRawPlaces) != 0 || len(logsBusy) != 0 {
		t.Errorf("places still taken: raw %d, long %d", len(logsRawPlaces), len(logsBusy))
	}
}
