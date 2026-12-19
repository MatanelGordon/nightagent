package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

// The order of start and stop of the service, and what each way to end it
// leaves in the log. The events themselves are in eventcalls_service_test.go.

// testService is serve running in the background on a free port of 127.0.0.1.
type testService struct {
	listener net.Listener
	result   chan error
	url      string
}

// startService runs serve until ctx ends. listen, if not nil, is called before
// the port is opened.
func startService(t *testing.T, ctx context.Context, s *settings, before func()) *testService {
	t.Helper()
	opened := make(chan net.Listener, 1)
	service := &testService{result: make(chan error, 1)}
	go func() {
		service.result <- serve(ctx, s, func(network, _ string) (net.Listener, error) {
			if before != nil {
				before()
			}
			l, err := net.Listen(network, "127.0.0.1:0")
			if err == nil {
				opened <- l
			}
			return l, err
		})
	}()
	select {
	case service.listener = <-opened:
	case err := <-service.result:
		t.Fatalf("serve ended before it listened: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not open its port")
	}
	service.url = "http://" + service.listener.Addr().String() + s.str("server", "base_path")
	return service
}

// wait returns what serve returned.
func (service *testService) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-service.result:
		return err
	case <-time.After(15 * time.Second):
		t.Fatal("serve did not end")
		return nil
	}
}

// watchEvents calls see with every record of the rest of the test, as it is
// written. see runs under the log's own lock, so it must not write a record.
func watchEvents(t *testing.T, see func(record)) {
	events.mu.Lock()
	previous := events.seen
	events.seen = func(r record) {
		see(r)
		if previous != nil {
			previous(r)
		}
	}
	events.mu.Unlock()
	t.Cleanup(func() {
		events.mu.Lock()
		events.seen = previous
		events.mu.Unlock()
	})
}

// lockedBuffer is a journal that the test reads while the log writes it.
type lockedBuffer struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

// asNewProcess gives the rest of the test a log that was never opened, as a
// second process has. What it writes still reaches the capture of the test.
// It returns the journal of that log.
func asNewProcess(t *testing.T) *lockedBuffer {
	journal := &lockedBuffer{}
	fresh := newEventLog(journal)
	previous := events
	previous.mu.Lock()
	fresh.seen = previous.seen
	previous.mu.Unlock()
	events = fresh
	t.Cleanup(func() { events = previous })
	return journal
}

// nightlyDueNow makes the nightly start due in the current minute, in UTC. Near
// the end of a minute it waits for the next one, so that the start stays due
// while the service starts.
func nightlyDueNow(c config) {
	now := time.Now().UTC()
	if next := now.Truncate(time.Minute).Add(time.Minute); next.Sub(now) < 5*time.Second {
		time.Sleep(next.Sub(now))
		now = next
	}
	c["schedule"]["timezone"] = "UTC"
	c["schedule"]["days"] = slices.Clone(weekdays)
	c["schedule"]["start"] = now.Format("15:04")
}

// runsOnShare lists the runs in the results folder.
func runsOnShare(s *settings) []string {
	var found []string
	entries, _ := os.ReadDir(s.folder("results"))
	for _, entry := range entries {
		if entry.IsDir() && safeName(entry.Name()) {
			found = append(found, entry.Name())
		}
	}
	return found
}

// wantShareFree fails unless the lock of the results folder can be taken.
func wantShareFree(t *testing.T, s *settings) {
	t.Helper()
	lock, err := lockFile(filepath.Join(s.folder("results"), ".nightagent.lock"))
	if err != nil {
		t.Fatalf("the share is still locked: %v", err)
	}
	lock.Close()
}

// wantLast fails unless the last record is the only one of its event.
func wantLast(t *testing.T, got *capturedEvents, event string) record {
	t.Helper()
	all := got.all()
	if len(all) == 0 || all[len(all)-1].Event != event || len(got.named(event)) != 1 {
		t.Fatalf("want one %s as the last record, got %v", event, eventNames(all))
	}
	return all[len(all)-1]
}

func eventNames(records []record) []string {
	var names []string
	for _, r := range records {
		names = append(names, r.Event)
	}
	return names
}

// runningStep asks the service for its status until a step runs.
func runningStep(t *testing.T, url string) (id, name string) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		response, err := http.Get(url + "/api/status")
		if err != nil {
			continue
		}
		var status struct{ Runs []run }
		err = json.NewDecoder(response.Body).Decode(&status)
		response.Body.Close()
		if err != nil {
			continue
		}
		for _, r := range status.Runs {
			for _, p := range r.Steps {
				if p.Status == "running" {
					return r.ID, p.Name
				}
			}
		}
	}
	t.Fatal("no step began to run")
	return "", ""
}

// The service opens its port and writes service.started before any work
// begins. At the end a request in progress finishes, the running step is
// queued again, and service.stopped is the last record.
func TestServiceOrder(t *testing.T) {
	s := testSettings(t, func(c config) {
		c["report"]["url"] = ""
		nightlyDueNow(c)
	})
	prompts(t, s, map[string]string{"1a-work.md": "[SLEEP:5s] Work through the night"})
	var mu sync.Mutex
	var order []string
	note := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, what)
	}
	watchEvents(t, func(r record) {
		if r.Event != "service.started" && r.Event != "service.stopped" {
			return
		}
		if r.Event == "service.started" && len(runsOnShare(s)) > 0 {
			t.Errorf("a run began before service.started: %v", runsOnShare(s))
		}
		note(r.Event)
	})
	got := captureEvents(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service := startService(t, ctx, s, func() {
		if len(runsOnShare(s)) > 0 {
			t.Errorf("a run began before the port was open: %v", runsOnShare(s))
		}
		note("listening")
	})
	id, name := runningStep(t, service.url)

	response, err := http.Get(service.url + "/api/log/" + id + "/" + name + "/stream")
	must(t, err)
	streamed := make(chan error, 1)
	go func() {
		defer response.Body.Close()
		_, err := io.Copy(io.Discard, response.Body)
		streamed <- err
	}()
	cancel()
	must(t, service.wait(t))
	select {
	case err := <-streamed:
		if err != nil {
			t.Errorf("the live view was cut off instead of ended: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the live view did not end")
	}

	mu.Lock()
	if want := []string{"listening", "service.started", "service.stopped"}; !slices.Equal(order, want) {
		t.Errorf("order %v, want %v", order, want)
	}
	mu.Unlock()
	if stopped := wantLast(t, got, "service.stopped"); stopped.Data["reason"] != "signal" || stopped.Data["mode"] != "serve" {
		t.Errorf("stopped: %+v", stopped.Data)
	}
	var saved run
	b, err := os.ReadFile(filepath.Join(s.folder("results"), id, ".state", "run.json"))
	must(t, err)
	must(t, json.Unmarshal(b, &saved))
	if status := saved.getStep(name).Status; status != "queued" {
		t.Errorf("the interrupted step is %s, want queued", status)
	}
	wantShareFree(t, s)
}

// Each way to end the service leaves one last record, and a port that is
// taken starts no run.
func TestServiceStop(t *testing.T) {
	for name, cause := range map[string]func(*testing.T, *capturedEvents){
		"port taken":           failPortTaken,
		"error while running":  failListenerClosed,
		"signal":               func(t *testing.T, got *capturedEvents) { stopBySignal(t, got, 1) },
		"signal twice":         func(t *testing.T, got *capturedEvents) { stopBySignal(t, got, 2) },
		"run-now finished":     finishRunNow,
		"share held elsewhere": failShareHeld,
	} {
		t.Run(name, func(t *testing.T) { cause(t, captureEvents(t)) })
	}
}

// TestRequestLogPaths: the path of a request in its records is the path alone,
// without the query and without credentials, also with odd names in it.
func TestRequestLogPaths(t *testing.T) {
	got := captureEvents(t)
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	e := engineFor(t, s)
	defer e.close()
	handler := e.handler()
	for _, test := range []struct{ method, target, path string }{
		{"GET", "/api/runs/2026-12-18%201700%20%22%C3%A4%22?token=query-secret", `/api/runs/2026-12-18 1700 "ä"`},
		{"POST", "/api/runs/run%3Fx%3D1/1a%2Fodd%25step.md/retry?step=query-secret", "/api/runs/run?x=1/1a/odd%step.md/retry"},
		{"GET", "/api/prompts/1a-%E2%9C%93%20%3Cb%3E.md?query-secret", "/api/prompts/1a-✓ <b>.md"},
		{"GET", "http://user-name:pass-word@example.test/api/prompts/1a-%0Anew.md#part", "/api/prompts/1a-\nnew.md"},
	} {
		method := test.method
		req, err := http.NewRequest(method, test.target, nil)
		must(t, err)
		req.RemoteAddr = "192.0.2.7:4242"
		req.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(&discardWriter{header: http.Header{}}, req)
		handled := got.named("request.handled")
		if len(handled) == 0 {
			t.Fatalf("%s gave no request.handled", test.target)
		}
		last := handled[len(handled)-1]
		if last.Data["path"] != test.path || last.Data["method"] != method {
			t.Errorf("%s logged %s %q, want %q", test.target, last.Data["method"], last.Data["path"], test.path)
		}
	}
	b, err := json.Marshal(got.all())
	must(t, err)
	for _, text := range []string{"query-secret", "user-name", "pass-word", "#part"} {
		if bytes.Contains(b, []byte(text)) {
			t.Errorf("%s reached the log", text)
		}
	}
}

// discardWriter is a response that nobody reads.
type discardWriter struct {
	header http.Header
	status int
}

func (w *discardWriter) Header() http.Header         { return w.header }
func (w *discardWriter) Write(b []byte) (int, error) { return len(b), nil }
func (w *discardWriter) WriteHeader(status int)      { w.status = status }
