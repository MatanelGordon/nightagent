package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSourceHealth(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	originalUseNow, originalListNow := sourceUseNow, sourceListingNow
	sourceUseNow = func() time.Time { return now }
	sourceListingNow = func() time.Time { return now }
	t.Cleanup(func() {
		sourceUseNow = originalUseNow
		sourceListingNow = originalListNow
	})

	t.Run("threshold failure and recovery", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		src := newMemorySource(sourceConfig{ID: "health", Kind: "memory", Enabled: true, Timeout: 30 * time.Second})
		e := withSources(t, s, src)
		if status := sourceHealthStatus(t, e, src.Config()); status["health"] != "unknown" {
			t.Fatalf("initial health = %v", status)
		}

		started := now
		now = now.Add(15 * time.Second)
		e.recordSourceUse(src, started, nil)
		status := sourceHealthStatus(t, e, src.Config())
		if status["health"] != "ok" || status["last_read_ms"] != int64(15000) {
			t.Fatalf("half-time health = %v", status)
		}

		started = now
		now = now.Add(15*time.Second + time.Nanosecond)
		e.recordSourceUse(src, started, nil)
		if status = sourceHealthStatus(t, e, src.Config()); status["health"] != "slow" {
			t.Fatalf("over-half health = %v", status)
		}

		started = now
		now = now.Add(time.Second)
		e.recordSourceUse(src, started, errors.New("connection failed"))
		if status = sourceHealthStatus(t, e, src.Config()); status["health"] != "down" || status["last_error"] != "connection failed" {
			t.Fatalf("failed health = %v", status)
		}

		started = now
		now = now.Add(time.Second)
		e.recordSourceUse(src, started, nil)
		if status = sourceHealthStatus(t, e, src.Config()); status["health"] != "ok" || status["last_error"] != "connection failed" {
			t.Fatalf("recovered health = %v", status)
		}

		off := src.Config()
		off.Enabled = false
		if status = sourceHealthStatus(t, e, off); status["health"] != "off" {
			t.Fatalf("disabled health = %v", status)
		}
	})

	t.Run("cache hit and replaced client", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		src := newMemorySource(sourceConfig{
			ID: "cached", Kind: "memory", Enabled: true, Timeout: 30 * time.Second,
			Fields: map[string]any{"refresh_interval": time.Minute},
		})
		e := withSources(t, s, src)
		_, firstAt, err := e.listSourceEntries(context.Background(), "cached", src, false)
		must(t, err)
		first := sourceHealthStatus(t, e, src.Config())
		now = now.Add(30 * time.Second)
		_, cachedAt, err := e.listSourceEntries(context.Background(), "cached", src, false)
		must(t, err)
		second := sourceHealthStatus(t, e, src.Config())
		if !cachedAt.Equal(firstAt) || second["last_read_at"] != first["last_read_at"] {
			t.Fatalf("cache hit changed health: first %v, second %v", first, second)
		}

		replacement := newMemorySource(src.Config())
		e.sources.Store(replaceTestSource(e.currentSources(), replacement))
		started := now
		now = now.Add(time.Second)
		e.recordSourceUse(src, started, errors.New("late old failure"))
		if status := sourceHealthStatus(t, e, replacement.Config()); status["last_error"] == "late old failure" {
			t.Fatalf("replaced client changed health = %v", status)
		}
	})

	t.Run("prompt read counts but invalid content and copies do not", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		src := newMemorySource(sourceConfig{ID: "reads", Kind: "memory", Enabled: true, Timeout: 30 * time.Second})
		src.prompts["valid.md"] = []byte("Valid")
		src.prompts["invalid.md"] = []byte("---\nunknown: true\n---\nInvalid")
		e := withSources(t, s, src)
		_, observed, err := e.waitingSource("reads")
		must(t, err)
		_, _, err = readSourceWaiting(context.Background(), observed, "invalid.md")
		must(t, err)
		if status := sourceHealthStatus(t, e, src.Config()); status["health"] != "unknown" {
			t.Fatalf("invalid prompt changed health = %v", status)
		}
		_, _, err = readSourceWaiting(context.Background(), observed, "valid.md")
		must(t, err)
		if status := sourceHealthStatus(t, e, src.Config()); status["health"] != "ok" {
			t.Fatalf("valid prompt did not change health = %v", status)
		}

		e.mu.Lock()
		e.sourceStates["reads"] = sourceState{}
		e.mu.Unlock()
		must(t, src.Publish(context.Background(), outputSet{}))
		_ = src.Check(context.Background())
		if status := sourceHealthStatus(t, e, src.Config()); status["health"] != "unknown" {
			t.Fatalf("copy or draft test changed health = %v", status)
		}
	})

	t.Run("restart metadata and connection change", func(t *testing.T) {
		root := t.TempDir()
		firstRoot := filepath.Join(root, "first")
		secondRoot := filepath.Join(root, "second")
		for _, dir := range []string{firstRoot, secondRoot} {
			must(t, os.MkdirAll(filepath.Join(dir, "inbox"), 0750))
		}
		file := filepath.Join(root, "nightagent.yaml")
		write(t, file, "sources:\n  - id: shared\n    kind: folder\n    name: First name\n    path: "+firstRoot+"\n")
		s, err := loadSettings(file)
		must(t, err)
		e := &engine{s: s, sourceStates: map[string]sourceState{}}
		must(t, e.reopenSources(s))
		src := e.currentSources().byID["shared"]
		started := now
		now = now.Add(time.Second)
		e.recordSourceUse(src, started, nil)
		must(t, e.reopenSources(s))
		config, _ := s.sourceNamed("shared")
		if status := sourceHealthStatus(t, e, config); status["health"] != "ok" {
			t.Fatalf("metadata reopen lost health = %v", status)
		}
		started = now
		now = now.Add(time.Second)
		e.recordSourceUse(src, started, errors.New("replaced client"))
		if status := sourceHealthStatus(t, e, config); status["health"] != "ok" {
			t.Fatalf("late replaced result changed health = %v", status)
		}

		write(t, file, "sources:\n  - id: shared\n    kind: folder\n    name: First name\n    path: "+secondRoot+"\n")
		changed, err := loadSettings(file)
		must(t, err)
		must(t, e.reopenSources(changed))
		changedConfig, _ := changed.sourceNamed("shared")
		if status := sourceHealthStatus(t, e, changedConfig); status["health"] != "unknown" {
			t.Fatalf("changed connection health = %v", status)
		}

		restarted := &engine{s: changed, sourceStates: map[string]sourceState{}}
		must(t, restarted.reopenSources(changed))
		if status := sourceHealthStatus(t, restarted, changedConfig); status["health"] != "unknown" {
			t.Fatalf("restart health = %v", status)
		}
	})

	t.Run("copies waiting", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		src := publishMemory("copies")
		e := withSources(t, s, src)
		e.runs = []*run{{Steps: []*step{{Source: "copies", Publish: &publishState{State: "queued"}}, {Source: "copies", Publish: &publishState{State: "done"}}}}}
		if status := sourceHealthStatus(t, e, src.Config()); status["copies_waiting"] != 1 {
			t.Fatalf("copies waiting status = %v", status)
		}
	})
}

func sourceHealthStatus(t *testing.T, e *engine, config sourceConfig) map[string]any {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sourceStatusLocked(config)
}
