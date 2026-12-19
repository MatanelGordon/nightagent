package main

import (
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestEventLogFold: repeats of a folding event within ten minutes become one
// more record with repeats, since and until; everything that differs is apart.
func TestEventLogFold(t *testing.T) {
	noon := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	failed := func(l *testLog, run string, status int) {
		l.emit(reportFailed, where{Run: run, Step: "s"}, fmt.Sprintf("The report failed at %s", l.clock.now().Format("15:04:05")), fields{"retry_at": l.clock.now().Add(5 * time.Minute), "calls": 1, "status": status, "err": "KV cache full"})
	}
	l := openTestLog(t, noon, nil)
	for i := 0; i < 12; i++ {
		l.clock.set(noon.Add(time.Duration(i) * 49 * time.Second))
		failed(l, "r", 500)
		l.emit(stepRetrying, where{Run: "r", Step: "s"}, "Retries", fields{"phase": "run", "failures": i + 1, "max_retries": 12, "retry_at": noon, "err": "failed"})
		if i == 5 {
			failed(l, "r", 503)
			failed(l, "r2", 500)
		}
	}
	l.tick(noon.Add(10*time.Minute - time.Millisecond))
	if got := l.records(t); len(got) != 15 {
		t.Errorf("%d records before ten minutes", len(got))
	}
	l.clock.set(noon.Add(10 * time.Minute))
	l.tick(l.clock.now())
	records := l.records(t)
	var folded, retrying int
	for _, r := range records {
		switch {
		case r["event"] == "step.retrying":
			retrying++
		case r["repeats"] != nil:
			folded++
			if r["repeats"] != 11.0 || r["since"] != "2026-12-18T12:00:49.000Z" || r["until"] != "2026-12-18T12:08:59.000Z" || r["message"] != "The report failed at 12:08:59" || r["time"] != "2026-12-18T12:10:00.000Z" || r["run"] != "r" || dataOf(r)["status"] != 500.0 {
				t.Errorf("folded: %v", r)
			}
		}
	}
	if retrying != 12 || folded != 1 || len(records) != 16 {
		t.Errorf("%d records, %d of step.retrying, %d folded", len(records), retrying, folded)
	}
	// After the ten minutes the next one is written at once again.
	l.clock.add(time.Minute)
	failed(l, "r", 500)
	if got := l.records(t); got[len(got)-1]["repeats"] != nil || got[len(got)-1]["event"] != "report.failed" {
		t.Errorf("the next one: %v", got[len(got)-1])
	}

	t.Run("the service stops in between", func(t *testing.T) {
		l := openTestLog(t, noon, nil)
		for i := 0; i < 3; i++ {
			l.clock.add(time.Second)
			failed(l, "r", 500)
		}
		l.close(serviceStopped, "NightAgent stopped", fields{"mode": "serve", "reason": "signal", "uptime_s": 3})
		records := l.records(t)
		if got := recordEvents(records); got != "report.failed report.failed service.stopped" || records[1]["repeats"] != 2.0 {
			t.Errorf("records: %v", records)
		}
	})
}

// TestEventLogFoldServerProblem: the same crash in a request folds, although
// net/http names another client port, goroutine and stack values each time.
// The record keeps the whole text, stack included.
func TestEventLogFoldServerProblem(t *testing.T) {
	noon := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	s := testSettings(t, nil)
	useEvents(t, s, noon, nil)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	srv := &http.Server{ErrorLog: serverLog, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buffer := make([]byte, 1+len(r.URL.Path)) // other values in the stack each time
		panic(fmt.Sprintf("the same bug %d", len(buffer)/1000))
	})}
	go srv.Serve(listener)
	defer srv.Close()
	for i := 0; i < 3; i++ {
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
		if response, err := client.Get(fmt.Sprintf("http://%s/%d", listener.Addr(), i)); err == nil {
			response.Body.Close()
		}
	}
	srv.Close()
	events.close(serviceStopped, "NightAgent stopped", fields{"mode": "serve", "reason": "signal", "uptime_s": 1})
	var problems []map[string]any
	for _, name := range (&testLog{eventLog: events, folder: s.folder("logs")}).names(t) {
		for _, line := range fileLines(t, filepath.Join(s.folder("logs"), name)) {
			if r := parseRecord(t, line); r["event"] == "server.problem" {
				problems = append(problems, r)
			}
		}
	}
	if len(problems) != 2 || problems[1]["repeats"] != 2.0 {
		t.Fatalf("want one record and one with repeats 2, got %d: %v", len(problems), problems)
	}
	if err := fieldText(dataOf(problems[0])["err"]); !strings.Contains(err, "panic serving 127.0.0.1:") || !strings.Contains(err, "goroutine ") {
		t.Errorf("the record lost the text of net/http: %q", err)
	}
	// An address of IPv6 folds too, and another crash does not.
	key := func(err string) string {
		return serverProblem.foldKey(where{}, foldData(record{def: serverProblem, Data: fields{"err": err}}))
	}
	if key("http: panic serving [::1]:50001: boom\ngoroutine 7 [running]:") != key("http: panic serving [::1]:50002: boom\ngoroutine 9 [running]:") {
		t.Error("the same crash over IPv6 has two keys")
	}
	if key("http: panic serving [::1]:50001: boom") == key("http: panic serving [::1]:50001: bang") || key("http: panic serving [::1]:50001: boom") == key("http: panic serving [::2]:50001: boom") {
		t.Error("two crashes have one key")
	}
}
