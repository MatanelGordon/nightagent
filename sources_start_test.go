package main

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"
)

func TestSourcesStart(t *testing.T) {
	t.Run("remote collection releases the engine lock", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		slow := make(chan struct{})
		reached := make(chan struct{}, 1)
		src := newMemorySource(sourceConfig{
			ID: "remote", Kind: "memory", Enabled: true, ScheduleByName: true,
			Snapshot: "move", Timeout: 2 * time.Second,
		})
		src.prompts["1a-remote.md"] = []byte("Remote work")
		src.slow, src.reached = slow, reached
		e := withSources(t, s, src)

		type result struct {
			run *run
			err error
		}
		started := make(chan result, 1)
		go func() {
			e.mu.Lock()
			r, err := e.trigger("manual", time.Now())
			e.mu.Unlock()
			started <- result{run: r, err: err}
		}()

		select {
		case <-reached:
		case <-time.After(time.Second):
			close(slow)
			<-started
			t.Fatal("remote source was not contacted")
		}

		competing := make(chan error, 1)
		go func() {
			e.mu.Lock()
			_, err := e.trigger("manual", time.Now())
			e.mu.Unlock()
			competing <- err
		}()
		select {
		case err := <-competing:
			var refused *startError
			if !errors.As(err, &refused) || refused.Reason != "run_active" {
				close(slow)
				<-started
				t.Fatalf("competing start = %v", err)
			}
		case <-time.After(time.Second):
			close(slow)
			<-started
			t.Fatal("engine lock stayed held during remote collection")
		}

		close(slow)
		got := <-started
		must(t, got.err)
		if got.run == nil || got.run.Token == "" {
			t.Fatalf("collected run = %+v", got.run)
		}
		var persisted run
		raw, err := os.ReadFile(e.statePath(got.run.ID))
		must(t, err)
		must(t, json.Unmarshal(raw, &persisted))
		if persisted.Token != got.run.Token {
			t.Fatalf("persisted token = %q, want %q", persisted.Token, got.run.Token)
		}
	})
}
