package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// dueProject makes a project whose warning would begin at the next sweep of the real clock.
func dueProject(t *testing.T, s *settings) {
	t.Helper()
	e, err := newEngine(s)
	must(t, err)
	addedProject(t, send(e, "POST", "/api/projects", emptyBody("shop", "Shop", map[string]any{"temporary": map[string]int{"days": 7}}), nil), 201)
	e.close()
	old := time.Now().Add(-30 * day).UTC().Truncate(time.Second)
	disk, err := readProjects(s)
	must(t, err)
	disk.Projects[0].Created, disk.Projects[0].Edited = old, old
	must(t, saveProjects(s, disk))
	datedBox(t, filepath.Dir(disk.Projects[0].Path), old)
}

func TestProjectsMayMove(t *testing.T) {
	for name, c := range map[string]struct {
		change func(e *engine)
		open   bool
	}{
		"all is well":                {func(*engine) {}, true},
		"a stop of the service":      {func(e *engine) { close(e.stop) }, false},
		"run-now":                    {func(e *engine) { e.mode = "run-now" }, false},
		"before the schedules":       {func(e *engine) { e.recurring = nil }, false},
		"a faulted queue":            {func(e *engine) { e.queueFault = errors.New("broken") }, false},
		"no queue":                   {func(e *engine) { e.queue = nil }, false},
		"a projects fault":           {func(e *engine) { e.projectsFault = errors.New("broken") }, false},
		"a run state fault":          {func(e *engine) { e.fault = errors.New("broken") }, false},
		"schedules away":             {func(e *engine) { e.recurring.away = true }, false},
		"schedules never read":       {func(e *engine) { e.recurring.scanned, e.recurring.lastScan = time.Time{}, time.Time{} }, false},
		"schedules that went away":   {func(e *engine) { e.recurring.scanned = time.Now().Add(time.Minute) }, false},
		"an outage of the schedules": {func(e *engine) { e.recurring.outage = newScheduleError(503, "storage_unavailable", "away") }, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, nil)
			dueProject(t, s)
			before, got := projectsFile(t, s), captureEvents(t)
			m := servedSchedules(t, s)
			queue := m.e.queue
			m.e.mu.Lock()
			c.change(m.e)
			open := m.e.projectsMayMove()
			m.e.mu.Unlock()
			m.e.sweepProjects(time.Now())
			if begun := len(got.named("project.expiring")); open != c.open || (begun == 1) != c.open || (projectsFile(t, s) != before) != c.open {
				t.Errorf("the gate is open %t, want %t, and %d warnings began", open, c.open, begun)
			}
			m.e.queue = queue
			if name == "a stop of the service" {
				m.e.stop = make(chan struct{}) // for the end of the test engine
			}
		})
	}
}

// The folder of the schedules cannot be read at the last scan.
func TestProjectsMayMoveUnreadableSchedules(t *testing.T) {
	m := servedSchedules(t, quietSettings(t, nil))
	open := func() bool {
		m.e.mu.Lock()
		defer m.e.mu.Unlock()
		return m.e.projectsMayMove()
	}
	if !open() {
		t.Fatal("the gate is closed when all is well")
	}
	must(t, os.Rename(m.root, m.root+"-away"))
	if m.scan(time.Now()); open() {
		t.Error("the gate is open without the folder of the schedules")
	}
	must(t, os.Rename(m.root+"-away", m.root))
	if m.scan(time.Now()); !open() {
		t.Error("the gate stays closed when the folder is back")
	}
}

// Another folder in the place of the opened one, as an empty one where a share was,
// closes the gate at the next scan.
func TestProjectsMayMoveSwappedSchedules(t *testing.T) {
	m := servedSchedules(t, quietSettings(t, nil))
	m.add("nightly", farInterval, "Work")
	m.scan(time.Now())
	open := func() bool {
		m.e.mu.Lock()
		defer m.e.mu.Unlock()
		return m.e.projectsMayMove()
	}
	if !open() {
		t.Fatal("the gate is closed when all is well")
	}
	must(t, os.Rename(m.root, m.root+"-away"))
	must(t, os.Mkdir(m.root, 0750))
	if !open() {
		t.Error("the gate knows more than the last scan")
	}
	if m.scan(time.Now()); open() {
		t.Error("the gate is open with another folder of the schedules")
	}
}

// run-now has a loop with an hourly block, but it knows no schedules.
func TestProjectsMayMoveRunNow(t *testing.T) {
	s := quietSettings(t, nil)
	dueProject(t, s)
	before, got := projectsFile(t, s), captureEvents(t)
	e, err := openEngine(s)
	must(t, err)
	t.Cleanup(e.close)
	eventually(t, "the hourly block", func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return !e.removedAt.IsZero()
	})
	e.sweepProjects(time.Now().Add(365 * day))
	e.close()
	if !e.sweptAt.IsZero() || projectsFile(t, s) != before || len(got.named("project.expiring"))+len(got.named("project.save_failed")) != 0 {
		t.Errorf("run-now swept at %v: %s", e.sweptAt, projectsFile(t, s))
	}
}

// The loop of the service runs before the schedules have loaded. The first sweep
// waits for them, and for no hour after that.
func TestProjectsMayMoveServe(t *testing.T) {
	t.Run("the loop", func(t *testing.T) {
		s := quietSettings(t, nil)
		dueProject(t, s)
		got := captureEvents(t)
		e := idleEngine(t, s)
		e.mode = "serve"
		e.startLoop()
		eventually(t, "the hourly block", func() bool {
			e.mu.Lock()
			defer e.mu.Unlock()
			return !e.removedAt.IsZero()
		})
		e.mu.Lock()
		swept := e.sweptAt
		e.mu.Unlock()
		if !swept.IsZero() || len(got.named("project.expiring")) != 0 {
			t.Fatal("a sweep ran before the schedules")
		}
		must(t, e.startRecurring())
		if _, ok := got.waitFor("project.expiring", 10*time.Second); !ok {
			t.Error("no sweep soon after the schedules")
		}
	})
	t.Run("serve", func(t *testing.T) {
		s := quietSettings(t, nil)
		dueProject(t, s)
		got := captureEvents(t)
		ctx, stop := context.WithCancel(t.Context())
		ended := make(chan error, 1)
		go func() {
			ended <- serve(ctx, s, func(network, _ string) (net.Listener, error) { return net.Listen(network, "127.0.0.1:0") })
		}()
		_, ok := got.waitFor("project.expiring", 10*time.Second)
		stop()
		must(t, <-ended)
		if p := savedProject(t, s, "shop"); !ok || p.Clock == nil || p.Clock.Warning == nil {
			t.Errorf("the service did not warn: %+v", p.Clock)
		}
	})
}
