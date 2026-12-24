package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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

	t.Run("collection token belongs only to its run", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		slow := make(chan struct{})
		reached := make(chan struct{}, 1)
		src := namedMemorySource("remote", 2*time.Second)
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
		<-reached

		e.mu.Lock()
		other, err := e.createRun(time.Now(), []prompt{{Name: "prompt.md", Chain: "other", Raw: []byte("Other")}}, &origin{ScheduleID: "other"}, nil, "recurring")
		must(t, err)
		other.Finished = time.Now()
		must(t, e.persist(other))
		e.mu.Unlock()
		close(slow)

		collected := <-started
		must(t, collected.err)
		if other.Token != "" {
			t.Fatalf("unrelated run token = %q", other.Token)
		}
		if collected.run == nil || collected.run.Token == "" || collected.run.Token == other.Token {
			t.Fatalf("collected run = %+v, unrelated = %+v", collected.run, other)
		}
	})

	t.Run("queue is rechecked after remote collection", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		slow := make(chan struct{})
		reached := make(chan struct{}, 1)
		src := namedMemorySource("remote", 2*time.Second)
		raw := []byte("Remote work")
		src.prompts["1a-remote.md"] = raw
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
		<-reached

		e.mu.Lock()
		queued := queuedPrompt(1, "queued.md", "queued", "source", "1a-remote.md", string(raw))
		queued.entry.Source = "remote"
		withQueue(t, e, queued)
		e.mu.Unlock()
		close(slow)

		got := <-started
		must(t, got.err)
		if len(got.run.Steps) != 1 || got.run.Steps[0].Entry != queued.entry.ID {
			t.Fatalf("scheduled prompt ran twice: %+v", got.run.Steps)
		}
		if _, err := os.Stat(filepath.Join(s.folder("archive"), got.run.ID, got.run.Steps[0].Name)); err != nil {
			t.Fatalf("queued prompt was not archived: %v", err)
		}
	})

	t.Run("history queue releases collected claims", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		slow := make(chan struct{})
		reached := make(chan struct{}, 1)
		src := namedMemorySource("remote-history", 2*time.Second)
		raw := []byte("Remote work")
		src.prompts["1a-remote.md"] = raw
		src.prompts["1b-later.md"] = []byte("Later work")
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
		<-reached

		e.mu.Lock()
		queued := queuedPrompt(2, "rerun.md", "rerun", "history", "1a-remote.md", string(raw))
		queued.entry.Source = "remote-history"
		withQueue(t, e, queued)
		e.mu.Unlock()
		close(slow)

		got := <-started
		var refused *startError
		if !errors.As(got.err, &refused) || refused.Reason != "run_active" || got.run != nil {
			t.Fatalf("history queue did not defer collected start: run %+v, err %#v", got.run, got.err)
		}
		src.mu.Lock()
		held := len(src.held)
		left := len(src.prompts)
		src.mu.Unlock()
		if held != 0 || left != 2 || len(e.queue.Entries) != 1 || e.queue.Entries[0].ID != queued.entry.ID {
			t.Fatalf("deferred source has %d held, %d prompts, queue %+v", held, left, e.queue.Entries)
		}
	})

	t.Run("queue staging defers the collected start", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		slow := make(chan struct{})
		reached := make(chan struct{}, 1)
		src := namedMemorySource("remote", 2*time.Second)
		src.prompts["1a-remote.md"] = []byte("Remote work")
		src.slow, src.reached = slow, reached
		e := withSources(t, s, src)

		started := make(chan error, 1)
		go func() {
			e.mu.Lock()
			_, err := e.trigger("manual", time.Now())
			e.mu.Unlock()
			started <- err
		}()
		<-reached
		e.mu.Lock()
		e.queueStaging++
		e.mu.Unlock()
		close(slow)

		err := <-started
		var refused *startError
		if !errors.As(err, &refused) || refused.Reason != "run_active" {
			t.Fatalf("start during queue staging = %#v", err)
		}
		src.mu.Lock()
		_, waiting := src.prompts["1a-remote.md"]
		src.mu.Unlock()
		if !waiting {
			t.Fatal("deferred start removed its source prompt")
		}
	})
}
