package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The rows of section 3 of tests.md that log-service causes: the service,
// requests, settings, prompts and the connection tests. The schedules are in
// recurring_events_test.go.

var _ = addEventCases(
	eventCase{event: "service.started", variant: "serve", cause: startServe},
	eventCase{event: "service.started", variant: "run-now", cause: finishRunNow},
	eventCase{event: "service.stopped", variant: "signal", cause: func(t *testing.T, got *capturedEvents) { stopBySignal(t, got, 1) }},
	eventCase{event: "service.stopped", variant: "finished", cause: finishRunNow},
	eventCase{event: "service.failed", variant: "port_taken", cause: failPortTaken},
	eventCase{event: "service.failed", variant: "listener_closed", cause: failListenerClosed},
	eventCase{event: "service.failed", variant: "share_held", cause: failShareHeld},
	eventCase{event: "service.failed", variant: "run_unreadable", cause: failRunUnreadable},
	eventCase{event: "server.problem", cause: serverPanics},
	eventCase{event: "schedule.unavailable", cause: recurringUnavailable},
)

// startServe: service.started has the real port, and comes after the port is open.
func startServe(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) {
		c["report"]["url"] = ""
		c["server"]["base_path"] = "/night"
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opened := false
	service := startService(t, ctx, s, func() { opened = true })
	started, ok := got.waitFor("service.started", 5*time.Second)
	if !ok || !opened {
		t.Fatal("no service.started after the port was open")
	}
	address := service.listener.Addr().String()
	if started.Data["mode"] != "serve" || started.Data["address"] != address || started.Data["version"] != version || started.Data["runs"] != 0 || started.Data["previous_stop"] == "" {
		t.Errorf("started: %+v", started.Data)
	}
	if want := "NightAgent " + version + " listening on " + address + "/night"; started.Message != want {
		t.Errorf("message %q, want %q", started.Message, want)
	}
	cancel()
	must(t, service.wait(t))
}

// finishRunNow: run-now writes service.started without an address, and ends
// with service.stopped, reason finished.
func finishRunNow(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	captureOutput(t, func() { must(t, runNow(context.Background(), s)) })
	started := got.named("service.started")
	if len(started) != 1 || started[0].Data["mode"] != "run-now" || started[0].Data["address"] != "" {
		t.Fatalf("started: %+v", started)
	}
	stopped := wantLast(t, got, "service.stopped")
	if stopped.Data["mode"] != "run-now" || stopped.Data["reason"] != "finished" {
		t.Errorf("stopped: %+v", stopped.Data)
	}
	if len(runsOnShare(s)) != 1 {
		t.Errorf("runs: %v", runsOnShare(s))
	}
	wantShareFree(t, s)
}

// stopBySignal sends SIGTERM to the service, as systemd does, once or more.
func stopBySignal(t *testing.T, got *capturedEvents, times int) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	ctx, stop := stopContext()
	defer stop()
	service := startService(t, ctx, s, nil)
	if _, ok := got.waitFor("service.started", 5*time.Second); !ok {
		t.Fatal("no service.started")
	}
	must(t, syscall.Kill(os.Getpid(), syscall.SIGTERM))
	<-ctx.Done()
	for i := 1; i < times; i++ {
		must(t, syscall.Kill(os.Getpid(), syscall.SIGTERM))
	}
	must(t, service.wait(t))
	stopped := wantLast(t, got, "service.stopped")
	if stopped.Data["mode"] != "serve" || stopped.Data["reason"] != "signal" {
		t.Errorf("stopped: %+v", stopped.Data)
	}
	if failed := got.named("service.failed"); len(failed) != 0 {
		t.Errorf("a stop by signal also failed: %+v", failed)
	}
	wantShareFree(t, s)
}

// wantFailed fails unless service.failed is the one last record, in this
// phase, and no service.stopped was written.
func wantFailed(t *testing.T, got *capturedEvents, phase string) {
	t.Helper()
	failed := wantLast(t, got, "service.failed")
	if failed.Data["phase"] != phase {
		t.Errorf("phase %v, want %s", failed.Data["phase"], phase)
	}
	if stopped := got.named("service.stopped"); len(stopped) != 0 {
		t.Errorf("both service.failed and service.stopped: %+v", stopped)
	}
}

// failPortTaken: the test holds the port. Nothing is started, not even a due
// nightly run.
func failPortTaken(t *testing.T, got *capturedEvents) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer held.Close()
	s := testSettings(t, func(c config) {
		c["report"]["url"] = ""
		c["server"]["bind"] = "127.0.0.1"
		c["server"]["port"] = held.Addr().(*net.TCPAddr).Port
		nightlyDueNow(c)
	})
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	if err := serve(context.Background(), s, net.Listen); err == nil {
		t.Fatal("serve started on a port that is taken")
	}
	wantFailed(t, got, "start")
	if len(got.named("service.started")) != 0 || len(runsOnShare(s)) != 0 {
		t.Errorf("work began without a port: %v, runs %v", eventNames(got.all()), runsOnShare(s))
	}
	wantShareFree(t, s)
}

// failListenerClosed: the listener is closed under the running service.
func failListenerClosed(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	service := startService(t, context.Background(), s, nil)
	if _, ok := got.waitFor("service.started", 5*time.Second); !ok {
		t.Fatal("no service.started")
	}
	service.listener.Close()
	if err := service.wait(t); err == nil {
		t.Fatal("serve ended without an error")
	}
	wantFailed(t, got, "running")
	wantShareFree(t, s)
}

// failShareHeld: another engine holds the share, so this one has no log files
// and writes to the journal only.
func failShareHeld(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	holder, err := newEngine(s)
	must(t, err)
	defer holder.shutdown("finished", nil)
	before := folderState(t, s.folder("logs"))
	journal := asNewProcess(t)
	if err := serve(context.Background(), s, net.Listen); err == nil {
		t.Fatal("serve started on a share that another engine holds")
	}
	wantFailed(t, got, "start")
	if !strings.Contains(journal.String(), "ERROR service.failed") {
		t.Errorf("journal: %q", journal.String())
	}
	if after := folderState(t, s.folder("logs")); after != before {
		t.Errorf("the log folder changed from %q to %q", before, after)
	}
}

// folderState names every file of a folder with its size.
func folderState(t *testing.T, dir string) string {
	t.Helper()
	var state []string
	filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			if info, err := entry.Info(); err == nil {
				state = append(state, fmt.Sprintf("%s %d %s", path, info.Size(), info.ModTime()))
			}
		}
		return nil
	})
	return strings.Join(state, "\n")
}

// failRunUnreadable: a run.json that cannot be read stops the start.
func failRunUnreadable(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	state := filepath.Join(s.folder("results"), "2026-12-18_1700", ".state")
	must(t, os.MkdirAll(state, 0750))
	write(t, filepath.Join(state, "run.json"), "{")
	if err := serve(context.Background(), s, net.Listen); err == nil {
		t.Fatal("serve started with a damaged run")
	}
	wantFailed(t, got, "start")
	wantShareFree(t, s)
}

// serverPanics: net/http writes a crash in a request with its stack in one
// message, which becomes one record.
func serverPanics(t *testing.T, got *capturedEvents) {
	stack := strings.Repeat("net/http.(*conn).serve.func1()\n\t/usr/lib/go/src/net/http/server.go:1898 +0xbe\n", 60)
	serverLog.Printf("http: panic serving 192.0.2.1:4242: boom\ngoroutine 7 [running]:\n%s", stack)
	problems := got.named("server.problem")
	if len(problems) != 1 {
		t.Fatalf("%d records for one crash", len(problems))
	}
	if p := problems[0]; strings.Contains(p.Message, "\n") || !strings.Contains(p.Message, "boom") || !strings.Contains(fieldText(p.Data["err"]), "goroutine 7") {
		t.Errorf("problem: %q %q", p.Message, p.Data["err"])
	}
}

// recurringUnavailable: a file in place of the scheduled folder turns recurring
// prompts off, while the service starts and the inbox works.
func recurringUnavailable(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) {
		c["report"]["url"] = ""
		c["recurring"]["enabled"] = true
	})
	must(t, os.RemoveAll(s.folder("scheduled")))
	write(t, s.folder("scheduled"), "not a folder")
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service := startService(t, ctx, s, nil)
	if _, ok := got.waitFor("schedule.unavailable", 5*time.Second); !ok {
		t.Fatal("no schedule.unavailable")
	}
	if len(got.named("service.started")) != 1 {
		t.Error("the service did not start")
	}
	request, err := http.NewRequest("POST", service.url+"/api/runs", strings.NewReader("{}"))
	must(t, err)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	must(t, err)
	response.Body.Close()
	if response.StatusCode != 201 {
		t.Errorf("the inbox did not start: %d", response.StatusCode)
	}
	cancel()
	must(t, service.wait(t))
}
