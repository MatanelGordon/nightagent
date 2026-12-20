package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// The answers of api/logs that read the log: the places of the long requests,
// a range and the full text of a row as they are sent.

// blockedWriter keeps a response waiting until the test lets it go.
type blockedWriter struct {
	header  http.Header
	code    int
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockedWriter) Header() http.Header { return b.header }
func (b *blockedWriter) WriteHeader(code int) {
	if b.code == 0 {
		b.code = code
	}
}
func (b *blockedWriter) Write(p []byte) (int, error) {
	b.WriteHeader(200)
	b.once.Do(func() { close(b.started) })
	<-b.release
	return len(p), nil
}

// TestLogsAPILimit lets four range, download or ZIP requests run at once, not five.
func TestLogsAPILimit(t *testing.T) {
	e, _, ask := logsFixture(t, "", nil)
	handler := e.handler()
	target := "/api/logs/range?from=2026-12-18T17:00&app=1"
	var waiting []*blockedWriter
	done := make(chan struct{}, logsSlots)
	for i := 0; i < logsSlots; i++ {
		w := &blockedWriter{header: http.Header{}, started: make(chan struct{}), release: make(chan struct{})}
		waiting = append(waiting, w)
		go func() {
			handler.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
			done <- struct{}{}
		}()
		select {
		case <-w.started:
		case <-time.After(5 * time.Second):
			t.Fatal("a range request did not begin to answer")
		}
	}
	for _, path := range []string{target, "/api/logs/download?run=" + logsTestRun, "/api/logs/download?from=2026-12-18T17:00&app=1&format=jsonl"} {
		response := ask("GET", path)
		var answer struct{ Error string }
		_ = json.Unmarshal(response.Body.Bytes(), &answer)
		if response.Code != 429 || answer.Error == "" {
			t.Errorf("a fifth request %s gave %d %q", path, response.Code, answer.Error)
		}
	}
	for _, path := range []string{"/api/logs", "/api/logs/events", "/api/logs/size?from=2026-12-18T17:00&app=1"} {
		if response := ask("GET", path); response.Code != 200 {
			t.Errorf("%s waits for the long requests: %d", path, response.Code)
		}
	}
	close(waiting[0].release)
	<-done
	if response := ask("GET", target); response.Code != 200 || !strings.Contains(response.Body.String(), `"end":true`) {
		t.Errorf("after one ended: %d %s", response.Code, response.Body)
	}
	for _, w := range waiting[1:] {
		close(w.release)
		<-done
	}
	if len(logsBusy) != 0 {
		t.Errorf("%d places are still taken", len(logsBusy))
	}
}

// TestLogsAPIAnswers sends on what the reader gives: a range in parts with its
// state first and its end last, a range cut off when the reader fails, and the
// full text of a row in parts or as a file.
func TestLogsAPIAnswers(t *testing.T) {
	got := captureEvents(t)
	ranged := func(rows int, fail error) logsReader {
		return func(ctx context.Context, q logQuery, each func(logRow) error) (logEnd, error) {
			if err := each(logRow{State: &logRangeState{Runs: []logRunState{{Run: logsTestRun}}, Steps: []logStepState{}}}); err != nil {
				return logEnd{}, err
			}
			for i := 0; i < rows; i++ {
				if err := each(logRow{Ref: fmt.Sprintf("a:20261218T170000.000Z:%d", i), TS: int64(i), Event: "step.done", Message: strings.Repeat("x", 300)}); err != nil {
					return logEnd{}, err
				}
			}
			if fail != nil {
				return logEnd{}, fail
			}
			return logEnd{End: true, Rows: rows, Last: []string{fmt.Sprintf("a:20261218T170000.000Z:%d", rows-1)}}, nil
		}
	}
	request := httptest.NewRequest("GET", "/api/logs/range?from=2026-12-18T17:00&app=1", nil)
	response := httptest.NewRecorder()
	logsStreamRange(response, request, logQuery{}, ranged(1000, nil))
	lines := strings.Split(strings.TrimSuffix(response.Body.String(), "\n"), "\n")
	if response.Code != 200 || len(lines) != 1002 || !strings.HasPrefix(lines[0], `{"state":{"runs":[{"run":"`+logsTestRun) ||
		lines[1001] != `{"end":true,"rows":1000,"damaged":0,"last":["a:20261218T170000.000Z:999"]}` || !response.Flushed ||
		response.Header().Get("Content-Type") != "application/x-ndjson; charset=utf-8" {
		t.Fatalf("%d with %d lines, flushed %t: %.200s … %s", response.Code, len(lines), response.Flushed, lines[0], lines[len(lines)-1])
	}
	if lines[1] != `{"ref":"a:20261218T170000.000Z:0","event":"step.done","message":"`+strings.Repeat("x", 300)+`"}` {
		t.Errorf("a row is %s", lines[1])
	}
	// The reader fails after the answer began: it ends without its end line.
	response = httptest.NewRecorder()
	logsStreamRange(response, request, logQuery{}, ranged(1000, errors.New("the share is gone")))
	lines = strings.Split(strings.TrimSuffix(response.Body.String(), "\n"), "\n")
	if response.Code != 200 || len(lines) != 1001 || strings.Contains(lines[1000], `"end"`) {
		t.Errorf("a range that failed in its middle: %d with %d lines, the last %.80s", response.Code, len(lines), lines[len(lines)-1])
	}
	// It fails before: an answer with the status of the error.
	for _, c := range []struct {
		err    error
		status int
	}{{logsMistake("after names a file that is not a log file"), 400}, {errLogGone, 404}, {errors.New("read logs: input/output error"), 500}} {
		response = httptest.NewRecorder()
		logsStreamRange(response, request, logQuery{}, ranged(3, c.err))
		var answer struct{ Error string }
		if json.Unmarshal(response.Body.Bytes(), &answer); response.Code != c.status || answer.Error != c.err.Error() {
			t.Errorf("%v gave %d %s", c.err, response.Code, response.Body)
		}
	}
	// The failure in the middle, with the status that was sent, and the one before the answer.
	if failed := got.named("request.failed"); len(failed) != 2 || failed[0].Data["status"] != 200 || failed[1].Data["status"] != 500 || failed[1].Data["path"] != "/api/logs/range" || failed[1].Data["method"] != "GET" {
		t.Errorf("request.failed came as %+v", failed)
	}
	// The full text of a row, by characters, in parts or as a file.
	text := []rune(strings.Repeat("שורה ארוכה 🌙 ", 30000))
	parts := 0
	read := func(fail int) logsTexts {
		return func(ref, view string) (string, error) {
			parts++
			if parts == fail {
				return "", errLogGone
			}
			return string(text), nil
		}
	}
	raw := httptest.NewRequest("GET", "/api/logs/raw?ref=a:20261218T170000.000Z:5", nil)
	response = httptest.NewRecorder()
	logsRawAnswer(response, raw, logsRawAsk{ref: "a:20261218T170000.000Z:5", view: "text", offset: 6000, length: 6000}, read(0))
	var part logText
	if json.Unmarshal(response.Body.Bytes(), &part); response.Code != 200 || part.Text != string(text[6000:12000]) || part.Next != 12000 || part.Total != len(text) {
		t.Errorf("a part: %d, next %d of %d", response.Code, part.Next, part.Total)
	}
	// A download reads the text once, and a row that is gone is a 404 before its first byte.
	parts = 0
	response = httptest.NewRecorder()
	logsRawAnswer(response, raw, logsRawAsk{ref: "a:20261218T170000.000Z:5", view: "line", length: 6000, download: true}, read(0))
	if response.Code != 200 || response.Body.String() != string(text) || parts != 1 || response.Header().Get("Content-Disposition") != `attachment; filename="nightagent-line.txt"` {
		t.Errorf("the download: %d, %d of %d characters in %d reads, %q", response.Code, utf8.RuneCount(response.Body.Bytes()), len(text), parts, response.Header().Get("Content-Disposition"))
	}
	parts = 0
	response = httptest.NewRecorder()
	logsRawAnswer(response, raw, logsRawAsk{ref: "a:20261218T170000.000Z:5", view: "text", length: 6000, download: true}, read(1))
	if response.Code != 404 || response.Header().Get("Content-Disposition") != "" {
		t.Errorf("a download whose row is gone: %d, %q", response.Code, response.Header().Get("Content-Disposition"))
	}
	parts = 0
	response = httptest.NewRecorder()
	logsRawAnswer(response, raw, logsRawAsk{ref: "a:20261218T170000.000Z:5", view: "text", length: 6000}, read(1))
	if response.Code != 404 {
		t.Errorf("a row whose file is gone: %d", response.Code)
	}
}

// logsTestFlushes counts the parts that an answer sent on at once.
type logsTestFlushes struct {
	*httptest.ResponseRecorder
	flushes int
}

func (w *logsTestFlushes) Flush() {
	w.flushes++
	w.ResponseRecorder.Flush()
}

// TestLogsAPIFlush sends each part of a range, a download and a ZIP on at once,
// also through the writer of the service, which remembers the status: an
// answer of about 800 KB is sent in many parts, not at its end.
func TestLogsAPIFlush(t *testing.T) {
	e, s, _ := logsFixture(t, "", nil)
	at := time.Now().Add(-30 * time.Minute)
	var lines []string
	for i := 0; i < 2000; i++ {
		var message strings.Builder
		for j := 0; j < 5; j++ { // as little to compress as a log has, for the ZIP
			fmt.Fprintf(&message, "%x", sha256.Sum256([]byte(fmt.Sprint(i, j))))
		}
		lines = append(lines, logReadTestRecord(at.Add(time.Duration(i)*time.Millisecond), "run.started", where{Run: logsTestRun}, message.String(), nil))
	}
	logReadTestFile(t, s, at, lines...)
	from := url.QueryEscape(at.Add(-time.Minute).Format(time.RFC3339))
	handler := e.handler()
	for _, path := range []string{"/api/logs/range?app=1&from=" + from, "/api/logs/download?format=jsonl&app=1&from=" + from, "/api/logs/download?run=" + logsTestRun} {
		w := &logsTestFlushes{ResponseRecorder: httptest.NewRecorder()}
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if parts := w.Body.Len() / logsFlushBytes; w.Code != 200 || parts < 4 || w.flushes < parts {
			t.Errorf("%s: %d, %d bytes sent in %d parts", path, w.Code, w.Body.Len(), w.flushes)
		}
		t.Logf("%s: %d bytes in %d parts", path, w.Body.Len(), w.flushes)
	}
}

// logsTestFailing reads 1,000 rows of 300 characters and then fails.
func logsTestFailing(fail error) logsReader {
	return func(ctx context.Context, q logQuery, each func(logRow) error) (logEnd, error) {
		for i := 0; i < 1000; i++ {
			if err := each(logRow{Ref: fmt.Sprintf("a:20261218T170000.000Z:%d", i), TS: int64(i) + 1, Event: "step.done", Message: strings.Repeat("x", 300)}); err != nil {
				return logEnd{}, err
			}
		}
		return logEnd{}, fail
	}
}

// logsTestCanceled reads the state line, and then the client goes away while
// the reader still reads, before the first part was sent.
func logsTestCanceled(cancel context.CancelFunc) logsReader {
	return func(ctx context.Context, q logQuery, each func(logRow) error) (logEnd, error) {
		if err := each(logRow{State: &logRangeState{}}); err != nil {
			return logEnd{}, err
		}
		if err := each(logRow{Ref: "a:20261218T170000.000Z:0", TS: 1, Event: "step.done", Message: "one"}); err != nil {
			return logEnd{}, err
		}
		cancel() // Stop, or a new range, while a session before from is read
		return logEnd{}, ctx.Err()
	}
}

// TestLogsAPIBroken writes request.failed when reading fails after the answer
// began, which then only ends short, and not when the client went away:
// neither while it is sent nor before its first part.
func TestLogsAPIBroken(t *testing.T) {
	read := errors.New("read nightagent-20261218T150000.000Z.jsonl: input/output error")
	cases := []struct {
		name string
		send func(w http.ResponseWriter, ctx context.Context, read logsReader)
	}{
		{"range", func(w http.ResponseWriter, ctx context.Context, read logsReader) {
			logsStreamRange(w, httptest.NewRequest("GET", "/api/logs/range?from=2026-12-18T17:00&app=1", nil).WithContext(ctx), logQuery{}, read)
		}},
		{"download", func(w http.ResponseWriter, ctx context.Context, read logsReader) {
			request := httptest.NewRequest("GET", "/api/logs/download?from=2026-12-18T17:00&app=1&format=text", nil).WithContext(ctx)
			logDownloadFile(w, request, logQuery{From: logReadTestDay, Format: "text"}, time.UTC, read)
		}},
	}
	for _, c := range cases {
		got := captureEvents(t)
		response := httptest.NewRecorder()
		c.send(response, context.Background(), logsTestFailing(read))
		failed := got.named("request.failed")
		if response.Code != 200 || response.Body.Len() < 64<<10 || len(failed) != 1 || failed[0].Data["status"] != 200 || !strings.Contains(failed[0].Message, "input/output error") {
			t.Errorf("%s: %d with %d bytes, request.failed %+v", c.name, response.Code, response.Body.Len(), failed)
		}
		gone := captureEvents(t)
		ctx, cancel := context.WithCancel(context.Background())
		c.send(&logDownloadTestGone{header: http.Header{}, cancel: cancel}, ctx, logsTestFailing(read))
		if ctx.Err() == nil || len(gone.named("request.failed")) != 0 {
			t.Errorf("%s: a client that went away gave %+v", c.name, gone.named("request.failed"))
		}
		early := captureEvents(t)
		ctx, cancel = context.WithCancel(context.Background())
		response = httptest.NewRecorder()
		c.send(response, ctx, logsTestCanceled(cancel))
		if failed := early.named("request.failed"); len(failed) != 0 || response.Body.Len() != 0 {
			t.Errorf("%s: a client that went away before the first part gave %q and %+v", c.name, response.Body, failed)
		}
	}
}
