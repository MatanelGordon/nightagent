package main

import (
	"bytes"
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestLogUIFilters(t *testing.T) {
	at := func(minutes int) time.Time { return logReadTestDay.Add(time.Duration(minutes) * time.Minute) }
	e, s := logReadTestEngine(t)
	parsed, err := e.logsQuery(url.Values{"from": {"2026-12-18T17:00"}, "app": {"1"}, "ui": {"1"}}, s, "range")
	must(t, err)
	if !parsed.App || !parsed.UI {
		t.Fatalf("app and UI query: %+v", parsed)
	}
	if _, err := e.logsQuery(url.Values{"from": {"2026-12-18T17:00"}, "ui": {"yes"}}, s, "range"); err == nil {
		t.Fatal("an invalid UI source was accepted")
	}
	lines := []string{
		logReadTestRecord(at(0), "run.started", where{}, "app one", fields{"trigger": "manual", "steps": 1, "chains": 1}),
		logReadTestRecord(at(1), "ui.notice", where{}, "ui one", fields{"page": "#runs", "err": "ui one"}),
		logReadTestRecord(at(2), "request.handled", where{}, "app two", fields{"method": "GET", "path": "/api/status", "status": 200, "duration_ms": 1}),
		logReadTestRecord(at(3), "ui.error", where{}, "ui two", fields{"page": "#runs", "err": "ui two"}),
	}
	logReadTestFile(t, s, at(0), lines...)

	read := func(q logQuery) ([]logRow, logEnd) {
		_, rows, end := logReadTestRange(t, e, q)
		return rows, end
	}
	app, _ := read(logQuery{From: at(0), App: true})
	ui, _ := read(logQuery{From: at(0), UI: true})
	both, first := read(logQuery{From: at(0), App: true, UI: true, MaxRows: 2})
	if logReadTestMessages(app) != "app one app two" || logReadTestMessages(ui) != "ui one ui two" || logReadTestMessages(both) != "app one ui one" {
		t.Fatalf("app=%q ui=%q both=%q", logReadTestMessages(app), logReadTestMessages(ui), logReadTestMessages(both))
	}
	for _, row := range append(app, ui...) {
		want := ""
		if strings.HasPrefix(row.Event, "ui.") {
			want = "ui"
		}
		if row.Origin != want {
			t.Errorf("%s origin %q, want %q", row.Event, row.Origin, want)
		}
		if !strings.HasPrefix(row.Ref, "a:") {
			t.Errorf("%s ref %q", row.Event, row.Ref)
		}
	}
	if len(first.Last) != 1 {
		t.Fatalf("app and UI were not one source: %+v", first)
	}
	after, err := parseLogRef(first.Last[0])
	must(t, err)
	rest, end := read(logQuery{From: at(0), App: true, UI: true, After: []logRef{after}})
	if logReadTestMessages(rest) != "app two ui two" || len(end.Last) != 1 {
		t.Fatalf("after UI row: %q %+v", logReadTestMessages(rest), end)
	}

	uiSize, err := e.logSize(logQuery{From: at(0), UI: true})
	must(t, err)
	if uiSize.Rows != 2 || len(uiSize.Sources) != 1 || uiSize.Sources[0].Source != "ui" {
		t.Fatalf("UI size: %+v", uiSize)
	}
	download := httptest.NewRecorder()
	out := logDownloadOpen(download, "application/x-ndjson", "test.jsonl")
	file := &logDownloadRange{out: out, format: "jsonl", zone: time.UTC, q: logQuery{From: at(0), UI: true}}
	ended, err := e.logRange(context.Background(), file.q, file.row)
	must(t, err)
	must(t, file.end(ended))
	must(t, out.buf.Flush())
	if text := download.Body.String(); !strings.Contains(text, "ui one") || !strings.Contains(text, "ui two") || strings.Contains(text, "app one") || strings.Contains(text, "app two") {
		t.Fatalf("UI download:\n%s", text)
	}
}

func TestLogUILevel(t *testing.T) {
	var journal bytes.Buffer
	l := newEventLog(&journal)
	l.level = "error"
	l.emit(uiRequestFailed, where{}, "request failed", fields{"method": "GET", "path": "/api/status", "status": 500, "page": "#runs", "err": "request failed"})
	l.emit(uiNotice, where{}, "notice", fields{"page": "#runs", "err": "notice"})
	l.emit(uiError, where{}, "uncaught", fields{"page": "#runs", "err": "uncaught"})
	if text := journal.String(); strings.Contains(text, "ui.request_failed") || strings.Contains(text, "ui.notice") || !strings.Contains(text, "ui.error") {
		t.Fatalf("error level wrote %q", text)
	}
}
