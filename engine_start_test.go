package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// serve takes the lock and opens the log before it listens. When its context
// ends it stops the web server, then the engine, and gives the lock back.
func TestServeStops(t *testing.T) {
	got := captureEvents(t)
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	lockPath := filepath.Join(s.folder("results"), ".nightagent.lock")
	free := func() bool {
		lock, err := lockFile(lockPath)
		if err == nil {
			lock.Close()
		}
		return err == nil
	}
	addresses := make(chan string, 1)
	listen := func(network, address string) (net.Listener, error) {
		if free() {
			t.Error("serve listens before it holds the lock")
		}
		listener, err := net.Listen(network, "127.0.0.1:0")
		if err == nil {
			addresses <- listener.Addr().String()
		}
		return listener, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, s, listen) }()
	address := <-addresses
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if response, err := http.Get("http://" + address + "/healthz"); err == nil {
			response.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the service did not answer")
		}
	}
	cancel()
	select {
	case err := <-done:
		must(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not end")
	}
	if !free() {
		t.Error("the lock was not given back")
	}
	if stopped := got.named("service.stopped"); len(stopped) != 1 || stopped[0].Data["mode"] != "serve" || stopped[0].Data["reason"] != "signal" {
		t.Errorf("stopped: %+v", stopped)
	}
	// A port that cannot be had ends the start, and the lock is free again.
	refused := errors.New("address already in use")
	if err := serve(context.Background(), s, func(string, string) (net.Listener, error) { return nil, refused }); !errors.Is(err, refused) {
		t.Fatalf("serve gave %v", err)
	}
	if failed := got.named("service.failed"); len(failed) != 1 || failed[0].Data["phase"] != "start" || !free() || len(got.named("service.stopped")) != 1 {
		t.Errorf("failed: %+v", failed)
	}
	// So does a share that cannot be used, before any port is asked for.
	must(t, os.RemoveAll(s.folder("archive")))
	write(t, s.folder("archive"), "a file in place of the archive")
	if err := serve(context.Background(), s, func(string, string) (net.Listener, error) { t.Error("listened without a share"); return nil, refused }); err == nil {
		t.Fatal("serve started without a share")
	}
}

// run-now starts the inbox, waits for its run and stops.
func TestRunNowFinishes(t *testing.T) {
	got := captureEvents(t)
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	output := captureOutput(t, func() { must(t, runNow(context.Background(), s)) })
	if !strings.Contains(output, "Started ") || !strings.Contains(output, "Finished ") {
		t.Fatalf("output: %q", output)
	}
	if stopped := got.named("service.stopped"); len(stopped) != 1 || stopped[0].Data["mode"] != "run-now" || stopped[0].Data["reason"] != "finished" {
		t.Errorf("stopped: %+v", stopped)
	}
	if err := runNow(context.Background(), s); err == nil || !strings.Contains(err.Error(), "no runnable prompts") {
		t.Fatalf("an empty inbox gave %v", err)
	}
	lock, err := lockFile(filepath.Join(s.folder("results"), ".nightagent.lock"))
	must(t, err)
	lock.Close()
	// A signal stops the run and the process, and the step runs again at the next start.
	prompts(t, s, map[string]string{"1a-sleep.md": "[SLEEP:5s] Work slowly"})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(500*time.Millisecond, cancel)
	output = captureOutput(t, func() {
		if err := runNow(ctx, s); !errors.Is(err, context.Canceled) {
			t.Errorf("a signal gave %v", err)
		}
	})
	if stopped := got.named("service.stopped"); len(stopped) != 3 || stopped[2].Data["reason"] != "signal" || strings.Contains(output, "Finished") {
		t.Errorf("stopped: %+v, output %q", stopped, output)
	}
	// A share that cannot be used ends it before the lock.
	broken := testSettings(t, nil)
	must(t, os.RemoveAll(broken.folder("inbox")))
	write(t, broken.folder("inbox"), "a file in place of the inbox")
	if err := runNow(context.Background(), broken); err == nil {
		t.Fatal("a broken share was accepted")
	}
}

// run-now hands its start to the service that owns the share.
func TestRunNowAsksService(t *testing.T) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	e := engineFor(t, s)
	defer e.close()
	server := httptest.NewServer(e.handler())
	defer server.Close()
	_, text, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	must(t, err)
	port, err := strconv.Atoi(text)
	must(t, err)
	e.mu.Lock()
	s.values["server"]["bind"], s.values["server"]["port"] = "0.0.0.0", port
	e.mu.Unlock()
	if err := runNow(context.Background(), s); err == nil || !strings.Contains(err.Error(), "server rejected run request: 409") {
		t.Fatalf("an empty inbox gave %v", err)
	}
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	if output := captureOutput(t, func() { must(t, runNow(context.Background(), s)) }); !strings.Contains(output, "Run queued in the NightAgent service") {
		t.Fatalf("output: %q", output)
	}
}

// newEngine takes the lock, opens the log and recovers the runs, in this order.
// A run.json that cannot be read ends it in service.failed, and the lock is free.
func TestEngineRecoveryFails(t *testing.T) {
	got := captureEvents(t)
	s := testSettings(t, nil)
	state := filepath.Join(s.folder("results"), "2026-12-18_1700", ".state")
	must(t, os.MkdirAll(state, 0750))
	write(t, filepath.Join(state, "run.json"), "{")
	if _, err := newEngine(s); err == nil {
		t.Fatal("a damaged run.json was accepted")
	}
	if failed := got.named("service.failed"); len(failed) != 1 || failed[0].Data["phase"] != "start" {
		t.Errorf("failed: %+v", failed)
	}
	lock, err := lockFile(filepath.Join(s.folder("results"), ".nightagent.lock"))
	must(t, err)
	lock.Close()
}
