package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

const day = 24 * time.Hour

// clockStart is when the projects of these tests are made. It is after every real
// time, so that what a test does to a file counts only when the test dates it.
var clockStart = time.Date(2035, 3, 1, 12, 0, 0, 0, time.UTC)

// clockTest is a service with the temporary project shop, whose sweeps run only
// when the test says so, at a time that the test chooses.
type clockTest struct {
	*testing.T
	e   *engine
	s   *settings
	got *capturedEvents
	now time.Time
}

// servedSchedules is an engine as the service has it once the schedules have
// loaded, without its loops.
func servedSchedules(t *testing.T, s *settings) *manualScheduler {
	t.Helper()
	must(t, s.prepareScheduled())
	m := manual(t, s)
	m.e.mode = "serve"
	m.scan(time.Now())
	return m
}

// newClockTest makes the project with this many days. All in its box has the
// time of its create.
func newClockTest(t *testing.T, days int, extra func(config)) *clockTest {
	t.Helper()
	c := &clockTest{T: t, s: quietSettings(t, extra), now: clockStart}
	previous, took := projectNow, sweepTook
	t.Cleanup(func() { projectNow, sweepTook = previous, took })
	projectNow, sweepTook = func() time.Time { return c.now }, func(time.Time) time.Duration { return 0 }
	m := servedSchedules(t, c.s)
	c.e = m.e
	addedProject(t, send(c.e, "POST", "/api/projects", emptyBody("shop", "Shop", map[string]any{"temporary": map[string]int{"days": days}}), nil), 201)
	c.write("old.txt", "old")
	datedBox(t, c.box(), clockStart)
	c.got = captureEvents(t)
	return c
}

func (c *clockTest) box() string {
	return filepath.Join(resolvedFolder(c.s.folder("projects")), "shop")
}

// write makes a file of the project. Its time is that of the real clock, until
// the test dates it.
func (c *clockTest) write(name, text string) {
	c.Helper()
	write(c.T, filepath.Join(c.box(), "work", name), text)
}

// date gives something in the folder work a time after the start.
func (c *clockTest) date(name string, after time.Duration) {
	c.Helper()
	at := clockStart.Add(after)
	must(c.T, os.Chtimes(filepath.Join(c.box(), "work", name), at, at))
}

// datedBox gives everything in a box one time.
func datedBox(t *testing.T, box string, at time.Time) {
	t.Helper()
	must(t, filepath.WalkDir(box, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, at, at)
	}))
}

// sweep is a sweep at this time after the start.
func (c *clockTest) sweep(after time.Duration) {
	c.now = clockStart.Add(after)
	c.e.sweepProjects(c.now)
}

func (c *clockTest) status() projectStatus {
	c.Helper()
	items := projectsList(c.T, c.e).Items
	if len(items) != 1 {
		c.Fatalf("the list has %d projects", len(items))
	}
	return items[0].Status
}

// put changes the project over the API.
func (c *clockTest) put(more map[string]any) {
	c.Helper()
	changedProject(c.T, putProject(c.T, c.e, "shop", changeBody("Shop", filepath.Join(c.box(), "work"), more)))
}

func (c *clockTest) warnDays(days int) { c.e.s.values["projects"]["warn_days"] = days }

// measures sets whether the folder can be read from now on.
func (c *clockTest) measures(works bool) {
	previous := projectWalked
	c.Cleanup(func() { projectWalked = previous })
	projectWalked = func(string) error {
		if works {
			return nil
		}
		return fs.ErrPermission
	}
}

// warning changes the saved warning of the project, as a file that was edited by hand.
func (c *clockTest) warning(change func(*projectWarning)) {
	c.Helper()
	c.e.mu.Lock()
	defer c.e.mu.Unlock()
	c.e.projects.Projects = slices.Clone(c.e.projects.Projects)
	clock := *c.e.projects.Projects[0].Clock
	w := *clock.Warning
	change(&w)
	clock.Warning = &w
	c.e.projects.Projects[0].Clock = &clock
}

// clockStep is one sweep, and what it has to leave.
type clockStep struct {
	at     time.Duration    // after the start
	on     bool             // the service ran since the step before, with a sweep each hour
	before func(*clockTest) // what happens just before the sweep, at the same time
	begun  int              // how many warnings began so far
	warned bool             // whether one stands after the sweep
	ends   time.Duration    // expires_at after the start, or 0 when it is not looked at
	trash  time.Duration    // trash_at after the start, or 0 when it is not looked at
	held   string           // a part of the sentence of held, or "" for none
}

func TestProjectLifecycle(t *testing.T) {
	ran := func(c *clockTest) { must(c.T, c.e.projectStarts(savedProject(c.T, c.s, "shop"))) }
	temporary := func(days int) map[string]any { return map[string]any{"temporary": map[string]int{"days": days}} }
	works, broken := func(c *clockTest) { c.measures(true) }, func(c *clockTest) { c.measures(false) }
	warn := func(days int) func(*clockTest) { return func(c *clockTest) { c.warnDays(days) } }
	for name, test := range map[string]struct {
		days  int // 7 when it is 0
		warn  int // 2 when it is 0
		steps []clockStep
	}{
		"active, then warned once": {steps: []clockStep{
			{at: 0, ends: 7 * day, trash: 7 * day},
			{at: 5*day - time.Second, ends: 7 * day, trash: 7 * day},
			{at: 5 * day, begun: 1, warned: true, ends: 7 * day, trash: 7 * day},
			{at: 5*day + time.Hour, begun: 1, warned: true, trash: 7 * day},
			{at: 6 * day, on: true, begun: 1, warned: true},
			{at: 7 * day, on: true, begun: 1, warned: true},
			{at: 8 * day, on: true, begun: 1, warned: true, ends: 7 * day, trash: 7 * day},
		}},
		"a run ends the warning": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true},
			{at: 5*day + 2*time.Hour, before: ran, begun: 1, ends: 12*day + 2*time.Hour, trash: 12*day + 2*time.Hour},
			{at: 10*day + 2*time.Hour, begun: 2, warned: true},
		}},
		"an edit ends the warning": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true},
			{at: 5*day + 2*time.Hour, before: func(c *clockTest) {
				c.put(map[string]any{"temporary": map[string]int{"days": 7}, "description": "More"})
			}, begun: 1, ends: 12*day + 2*time.Hour},
		}},
		"a changed file ends the warning": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true},
			{at: 5*day + 3*time.Hour, before: func(c *clockTest) { c.date("old.txt", 5*day+2*time.Hour) }, begun: 1, warned: true}, // measured once a day
			{at: 6 * day, begun: 1, ends: 12*day + 2*time.Hour},
		}},
		"a deletion ends the warning": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true},
			{at: 6 * day, before: func(c *clockTest) {
				must(c.T, os.Remove(filepath.Join(c.box(), "work", "old.txt")))
				c.date("", 5*day+2*time.Hour)
			}, begun: 1, ends: 12*day + 2*time.Hour},
		}},
		"off for a month before a warning": {steps: []clockStep{
			{at: day, ends: 7 * day},
			{at: 35 * day, begun: 1, warned: true, ends: 7 * day, trash: 37 * day},
			{at: 35*day + time.Hour, begun: 1, warned: true, trash: 37 * day},
		}},
		"off for a month during a warning": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true, trash: 7 * day},
			{at: 35 * day, begun: 2, warned: true, ends: 7 * day, trash: 37 * day},
			{at: 36 * day, on: true, begun: 2, warned: true, trash: 37 * day},
		}},
		"off for a day during a warning": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true},
			{at: 6 * day, begun: 1, warned: true, trash: 8 * day}, // the day without a sweep is given back
			{at: 7*day + time.Second, begun: 2, warned: true, trash: 9*day + time.Second},
		}},
		"off for most of a short warning": {warn: 1, steps: []clockStep{
			{at: 6 * day, begun: 1, warned: true, trash: 7 * day},
			{at: 6*day + time.Hour, begun: 1, warned: true, trash: 7 * day},
			{at: 7*day + 30*time.Minute, begun: 1, warned: true, ends: 7 * day, trash: 7*day + 23*time.Hour + 30*time.Minute},
			{at: 7*day + 31*time.Minute, begun: 1, warned: true, trash: 7*day + 23*time.Hour + 30*time.Minute},
			{at: 7*day + 90*time.Minute, begun: 1, warned: true, trash: 7*day + 23*time.Hour + 30*time.Minute},
		}},
		"off for five minutes during a warning": {warn: 1, steps: []clockStep{
			{at: 6 * day, begun: 1, warned: true, trash: 7 * day},
			{at: 6*day + time.Hour + 5*time.Minute, begun: 1, warned: true, trash: 7 * day},
			{at: 6*day + 3*time.Hour + 5*time.Minute, begun: 1, warned: true, trash: 7 * day},
			{at: 6*day + 5*time.Hour + 6*time.Minute, begun: 1, warned: true, trash: 7*day + 2*time.Hour + time.Minute},
		}},
		// The window opens 23 hours after the daily measurement.
		"a file changed since the last measurement": {steps: []clockStep{
			{at: 4*day + time.Hour, ends: 7 * day},
			{at: 5 * day, before: func(c *clockTest) { c.date("old.txt", 4*day+21*time.Hour) }, ends: 11*day + 21*time.Hour},
		}},
		"measured again before a warning, which fails": {steps: []clockStep{
			{at: 4*day + time.Hour, ends: 7 * day},
			{at: 5 * day, before: broken, ends: 7 * day, trash: 7 * day, held: "could not read"},
			{at: 5*day + time.Hour, before: works, trash: 7*day + time.Hour, held: "2035-03-06 12:00"}, // the next try is a day later
			{at: 6 * day, on: true, begun: 1, warned: true, trash: 8 * day},
		}},
		"a clock that jumps ahead and back": {steps: []clockStep{
			{at: day},
			{at: 60 * day, begun: 1, warned: true, trash: 62 * day},
			{at: day + time.Hour, begun: 1, ends: 7 * day, trash: 7 * day},
			{at: 5 * day, begun: 2, warned: true, trash: 7 * day},
		}},
		"a clock that jumps ahead and back during a warning": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true},
			{at: 60 * day, begun: 2, warned: true, trash: 62 * day},
			{at: 5*day + 2*time.Hour, begun: 3, warned: true, trash: 7*day + 2*time.Hour},
		}},
		"a clock that goes back by an hour": {steps: []clockStep{
			{at: 6 * day, begun: 1, warned: true, trash: 8 * day},
			{at: 6*day - time.Hour, begun: 1, warned: true, trash: 8 * day},
			{at: 6*day - time.Hour - time.Second, begun: 2, warned: true, trash: 8*day - time.Hour - time.Second}, // now it began more than an hour ahead
		}},
		"a warning without its start": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true, trash: 7 * day},
			{at: 8 * day, on: true, before: func(c *clockTest) {
				c.warning(func(w *projectWarning) { w.At = time.Time{} })
				if status := c.status(); *status.Warned || status.TrashAt.Before(c.now) {
					c.Errorf("a warning without its start counts: warned %t, trash_at %s", *status.Warned, status.TrashAt)
				}
			}, begun: 2, warned: true, ends: 7 * day, trash: 10 * day},
		}},
		"a warning with a start that no sweep wrote": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true, trash: 7 * day},
			{at: 8 * day, on: true, before: func(c *clockTest) {
				c.warning(func(w *projectWarning) { w.At = time.Unix(0, 0).UTC() })
			}, begun: 2, warned: true, ends: 7 * day, trash: 10 * day},
		}},
		// The latest activity that does not hold is a day ahead of the start of its warning.
		"a warning that begins a day before its last activity": {days: 1, steps: []clockStep{
			{at: 0, before: func(c *clockTest) { c.date("old.txt", day) }, begun: 1, warned: true, trash: 2 * day},
			{at: time.Hour, begun: 1, warned: true, trash: 2 * day},
		}},
		"a warning that begins long after it was seen": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true, trash: 7 * day},
			{at: 5*day + 3*time.Hour, before: func(c *clockTest) {
				c.warning(func(w *projectWarning) { w.At = c.now })
			}, begun: 2, warned: true, trash: 7*day + 3*time.Hour},
		}},
		// A sweep itself saves a warning that begins an hour after it was seen.
		"a clock that goes back by an hour, then a stop": {steps: []clockStep{
			{at: 6 * day, begun: 1, warned: true, trash: 8 * day},
			{at: 6*day - time.Hour, begun: 1, warned: true, trash: 8 * day},
			{at: 6*day + 2*time.Hour, begun: 1, warned: true, trash: 8*day + 3*time.Hour},
			{at: 6*day + 3*time.Hour, begun: 1, warned: true, trash: 8*day + 3*time.Hour},
		}},
		// The time of the stop is rounded up to the second.
		"a stop that ends between two seconds": {steps: []clockStep{
			{at: 6 * day, begun: 1, warned: true, trash: 8 * day},
			{at: 6*day + 3*time.Hour + 500*time.Millisecond, begun: 1, warned: true, trash: 8*day + 3*time.Hour + time.Second},
			{at: 6*day + 4*time.Hour + 500*time.Millisecond, begun: 1, warned: true, trash: 8*day + 3*time.Hour + time.Second},
		}},
		// Both together make the start a second more than an hour later than SeenAt.
		"a clock that goes back by an hour, then a stop that ends between two seconds": {steps: []clockStep{
			{at: 6 * day, begun: 1, warned: true, trash: 8 * day},
			{at: 6*day - time.Hour, begun: 1, warned: true, trash: 8 * day},
			{at: 6*day + 2*time.Hour + 500*time.Millisecond, begun: 1},
			{at: 6*day + 3*time.Hour + 500*time.Millisecond, begun: 1, warned: true, trash: 8*day + 3*time.Hour + time.Second},
		}},
		"warn_days made shorter": {warn: 5, steps: []clockStep{
			{at: 4 * day, begun: 1, warned: true, trash: 9 * day},
			{at: 5 * day, begun: 1, warned: true},
			{at: 5*day + time.Hour, before: warn(2), begun: 2, warned: true, trash: 7*day + time.Hour},
		}},
		"warn_days made shorter, before its window": {warn: 5, steps: []clockStep{
			{at: 3 * day, begun: 1, warned: true},
			{at: 3*day + time.Hour, before: warn(2), begun: 1, trash: 7 * day},
			{at: 5 * day, begun: 2, warned: true, trash: 7 * day},
		}},
		"warn_days made longer": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true, trash: 7 * day},
			{at: 5*day + time.Hour, before: warn(5), begun: 1, warned: true, trash: 10 * day},
		}},
		"days made shorter": {days: 30, steps: []clockStep{
			{at: 10 * day, ends: 30 * day},
			{at: 10*day + time.Hour, before: func(c *clockTest) { c.put(temporary(3)) }, ends: 13*day + time.Hour},
			{at: 11*day + time.Hour, begun: 1, warned: true, trash: 13*day + time.Hour},
		}},
		"days made shorter than warn_days during a warning": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true},
			{at: 6 * day, before: func(c *clockTest) { c.put(temporary(1)) }, begun: 2, warned: true, ends: 7 * day, trash: 8 * day},
		}},
		"fewer days than warn_days": {days: 1, steps: []clockStep{
			{at: 0, begun: 1, warned: true, ends: day, trash: 2 * day},
			{at: time.Hour, begun: 1, warned: true, ends: day, trash: 2 * day},
		}},
		"a file 23 hours ahead counts as now": {days: 1, steps: []clockStep{
			{at: 0, before: func(c *clockTest) { c.date("old.txt", 23*time.Hour) }, begun: 1, warned: true, ends: day, trash: 2 * day},
			{at: time.Hour, begun: 1, warned: true, ends: day + time.Hour, trash: 2 * day},
			{at: 2 * time.Hour, begun: 1, warned: true, ends: day + 2*time.Hour, trash: 2 * day},
		}},
		"a file 25 hours ahead holds": {days: 1, steps: []clockStep{
			{at: 0, before: func(c *clockTest) { c.date("old.txt", 25*time.Hour) }, held: "the time of that file"},
			{at: 2 * time.Hour, begun: 1, warned: true, ends: day + 2*time.Hour},
		}},
		"a file far ahead drops the warning": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true},
			{at: 6 * day, before: func(c *clockTest) { c.date("old.txt", 900*day) }, begun: 1, held: "2037-08-17"},
			{at: 7 * day, begun: 1, held: "more than a day ahead"},
			{at: 8 * day, before: func(c *clockTest) { c.date("old.txt", 0) }, begun: 2, warned: true, trash: 10 * day},
		}},
		"an edit far ahead holds": {steps: []clockStep{
			{at: 0},
			{at: 0, before: func(c *clockTest) {
				c.now = clockStart.Add(40 * day)
				c.put(map[string]any{"temporary": map[string]int{"days": 7}, "description": "More"})
			}, held: "save a change"},
		}},
		"a run far ahead holds": {steps: []clockStep{
			{at: 0},
			{at: 0, before: func(c *clockTest) {
				c.now = clockStart.Add(40 * day)
				ran(c)
			}, held: "run a prompt in this project"},
			{at: time.Hour, before: ran, ends: 7*day + time.Hour},
		}},
		"never measured": {steps: []clockStep{
			{at: 5 * day, before: broken, ends: 7 * day, trash: 7 * day, held: "could not read"},
			{at: 8 * day, ends: 7 * day, trash: 10 * day, held: "could not read"},
			{at: 9 * day, before: works, begun: 1, warned: true, trash: 11 * day},
		}},
		"not measured during a warning": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true},
			{at: 6 * day, on: true, before: broken, begun: 1, warned: true, trash: 7 * day, held: "could not read"},
			{at: 7 * day, on: true, begun: 1, warned: true, held: "could not read"},
			{at: 8 * day, on: true, before: works, begun: 1, warned: true, trash: 7 * day},
		}},
		"not measured, and a run during a warning": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true},
			{at: 6 * day, before: func(c *clockTest) { broken(c); ran(c) }, begun: 1, ends: 13 * day, held: "could not read"},
		}},
		// A try that fails must not hide that nobody could see the warning for a month.
		"not measured after a month off during a warning": {steps: []clockStep{
			{at: 5 * day, begun: 1, warned: true},
			{at: 35 * day, before: broken, begun: 1, trash: 37 * day, held: "could not read"},
			{at: 36 * day, begun: 1, trash: 38 * day, held: "could not read"},
			{at: 37 * day, before: works, begun: 2, warned: true, trash: 39 * day},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, cmp.Or(test.days, 7), func(s config) {
				if test.warn > 0 {
					s["projects"]["warn_days"] = test.warn
				}
			})
			for i, step := range test.steps {
				if step.on {
					for at := test.steps[i-1].at + time.Hour; at < step.at; at += time.Hour {
						c.sweep(at)
					}
				}
				c.now = clockStart.Add(step.at)
				if step.before != nil {
					step.before(c)
				}
				c.sweep(step.at)
				c.want(step)
			}
		})
	}
}

// want fails unless the last sweep left what the step says.
func (c *clockTest) want(step clockStep) {
	c.Helper()
	status, begun := c.status(), c.got.named("project.expiring")
	after := func(at *time.Time) string {
		if at == nil {
			return "no time"
		}
		return at.Sub(clockStart).String()
	}
	if len(begun) != step.begun || status.Warned == nil || *status.Warned != step.warned {
		c.Errorf("after %s %d warnings began, want %d; warned in %+v, want %t", step.at, len(begun), step.begun, status, step.warned)
	}
	if step.ends != 0 && after(status.ExpiresAt) != step.ends.String() {
		c.Errorf("after %s expires_at is %s, want %s", step.at, after(status.ExpiresAt), step.ends)
	}
	if step.trash != 0 && after(status.TrashAt) != step.trash.String() {
		c.Errorf("after %s trash_at is %s, want %s", step.at, after(status.TrashAt), step.trash)
	}
	if held := strings.Join(status.Held, " "); (step.held == "") != (held == "") || !strings.Contains(held, step.held) {
		c.Errorf("after %s it is held by %q, want %q", step.at, held, step.held)
	}
	if step.held != "" && step.ends == 0 && step.trash == 0 && !step.warned && (status.LastActivity != nil || status.ExpiresAt != nil || status.TrashAt != nil) {
		c.Errorf("after %s a held project has times: %+v", step.at, status)
	}
}

// The status gives back the time in which nobody could see the warning, also
// before the next sweep does.
func TestProjectLifecycleStop(t *testing.T) {
	c := newClockTest(t, 7, func(s config) { s["projects"]["warn_days"] = 1 })
	c.sweep(6 * day)
	for after, want := range map[time.Duration]time.Duration{
		2 * time.Hour: 7 * day, 2*time.Hour + time.Second: 7*day + 2*time.Hour + time.Second, day: 8 * day, day + time.Minute: 8*day + time.Minute,
	} {
		c.now = clockStart.Add(6*day + after)
		if got := c.status(); !got.TrashAt.Equal(clockStart.Add(want)) || *got.Warned != (after <= day) {
			t.Errorf("%s after the last sweep: warned %t, trash_at %s", after, *got.Warned, got.TrashAt)
		}
	}
	if w := savedProject(t, c.s, "shop").Clock.Warning; !w.At.Equal(clockStart.Add(6 * day)) {
		t.Errorf("a look at the status changed the warning: %+v", w)
	}
}

// Without a sweep for two days the status says so, by the entry alone.
func TestProjectLifecycleNoSweep(t *testing.T) {
	c := newClockTest(t, 30, nil)
	want := func(after time.Duration, since string) {
		t.Helper()
		c.now = clockStart.Add(after)
		held := strings.Join(c.status().Held, " ")
		if since == "" && held != "" || since != "" && (!strings.Contains(held, "has not looked at this project since "+since) || !strings.Contains(held, "service log") || !strings.Contains(held, "restart NightAgent")) {
			t.Errorf("after %s it is held by %q, want since %q", after, held, since)
		}
	}
	want(2*day, "")
	want(2*day+time.Second, "2035-03-01 12:00 UTC")
	c.put(map[string]any{"temporary": map[string]int{"days": 30}, "description": "More"})
	want(4*day, "")
	want(5*day, "2035-03-03 12:00 UTC")
	c.sweep(5 * day)
	want(5*day, "")
	want(7*day, "")
	want(8*day, "2035-03-06 12:00 UTC")
}

// The event names the project and its times, and says that nothing goes yet.
func TestProjectLifecycleEvent(t *testing.T) {
	c := newClockTest(t, 7, nil)
	c.sweep(5 * day)
	begun := c.got.named("project.expiring")
	if len(begun) != 1 || begun[0].Level != "info" || !is(begun[0], "project", "shop") || !is(begun[0], "expires_at", clockStart.Add(7*day)) ||
		!is(begun[0], "trash_at", clockStart.Add(7*day)) || !is(begun[0], "bytes", int64(3)) || !is(begun[0], "files", int64(1)) {
		t.Fatalf("project.expiring: %+v", begun)
	}
	for _, part := range []string{"Shop", "2035-03-08", "only warns"} {
		if !strings.Contains(begun[0].Message, part) {
			t.Errorf("the message %q has no %q", begun[0].Message, part)
		}
	}
}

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

// A sweep leaves the folders and the other projects as they are, and the tag of
// the project too.
func TestProjectSweepTouchesNothing(t *testing.T) {
	c := newClockTest(t, 7, nil)
	addEmptyProject(t, c.e, "docs")
	addTestProject(t, c.e, "own", "Own", projectFolderIn(t, c.s, "own"))
	before, tag := exactTree(t, c.s.folder("projects")), projectTagOf(t, c.e, "shop")
	docs, own := savedProject(t, c.s, "docs"), savedProject(t, c.s, "own")
	for _, at := range []time.Duration{0, 5 * day, 9 * day, 40 * day} {
		c.sweep(at)
	}
	if !maps.Equal(before, exactTree(t, c.s.folder("projects"))) {
		t.Error("a sweep changed the folders")
	}
	if projectTagOf(t, c.e, "shop") != tag {
		t.Error("a sweep changed the tag")
	}
	if !sameJSON(t, docs, savedProject(t, c.s, "docs")) || !sameJSON(t, own, savedProject(t, c.s, "own")) {
		t.Error("a sweep changed a project that is not temporary")
	}
	file := projectsFile(t, c.s)
	if c.sweep(40 * day); projectsFile(t, c.s) != file || !strings.Contains(file, `"clock": {`) {
		t.Errorf("a sweep without news saved %s", projectsFile(t, c.s))
	}
	for _, target := range []string{"/api/projects", "/api/projects/shop", "/api/projects/shop/brief", "/api/projects/shop/runs", "/api/queue"} {
		if body := send(c.e, "GET", target, "", nil).Body.String(); strings.Contains(body, `"clock"`) || strings.Contains(body, "seen_at") {
			t.Errorf("%s has the clock: %s", target, body)
		}
	}
	if disk, err := readProjects(c.s); err != nil || !sameJSON(t, disk.Projects, c.e.projects.Projects) {
		t.Errorf("the file reads as %+v, %v", disk, err)
	}
}

// What happens to the project during the walk wins.
func TestProjectSweepDuringWalk(t *testing.T) {
	during := func(c *clockTest, do func()) {
		previous, done := projectWalked, false
		c.Cleanup(func() { projectWalked = previous })
		projectWalked = func(string) error {
			if !done {
				done = true
				do()
			}
			return nil
		}
	}
	t.Run("an edit", func(t *testing.T) {
		c := newClockTest(t, 7, nil)
		during(c, func() { c.put(map[string]any{"temporary": map[string]int{"days": 7}, "description": "More"}) })
		c.sweep(5 * day)
		if p := savedProject(t, c.s, "shop"); p.Description != "More" || p.Clock == nil || p.Clock.Bytes != 3 || p.Clock.Warning != nil || len(c.got.named("project.expiring")) != 0 {
			t.Errorf("the project: %+v, %+v", p, p.Clock)
		}
	})
	t.Run("a run", func(t *testing.T) {
		c := newClockTest(t, 7, nil)
		during(c, func() { must(t, c.e.projectStarts(savedProject(t, c.s, "shop"))) })
		c.sweep(5 * day)
		if p := savedProject(t, c.s, "shop"); p.LastRunAt == nil || p.Clock == nil || p.Clock.Warning != nil {
			t.Errorf("the project: %+v, %+v", p, p.Clock)
		}
	})
	t.Run("kept", func(t *testing.T) {
		c := newClockTest(t, 7, nil)
		during(c, func() { c.put(nil) })
		c.sweep(5 * day)
		if p := savedProject(t, c.s, "shop"); p.Temporary != nil || p.Clock != nil || len(c.got.named("project.expiring")) != 0 {
			t.Errorf("the project: %+v, %+v", p, p.Clock)
		}
	})
	t.Run("the gate closes", func(t *testing.T) {
		c := newClockTest(t, 7, nil)
		before := projectsFile(t, c.s)
		during(c, func() {
			c.e.mu.Lock()
			c.e.queueFault = errors.New("broken")
			c.e.mu.Unlock()
		})
		if c.sweep(5 * day); projectsFile(t, c.s) != before || len(c.got.named("project.expiring")) != 0 {
			t.Errorf("a sweep behind a closed gate saved %s", projectsFile(t, c.s))
		}
	})
}

// A project that becomes normal, or temporary again, starts without a clock.
func TestProjectClockDropped(t *testing.T) {
	c := newClockTest(t, 7, nil)
	c.sweep(5 * day)
	c.put(map[string]any{"temporary": map[string]int{"days": 7}, "description": "More"})
	if savedProject(t, c.s, "shop").Clock == nil {
		t.Error("another change dropped the clock")
	}
	c.put(nil)
	if savedProject(t, c.s, "shop").Clock != nil {
		t.Error("a project that stays has a clock")
	}
}

// A save that fails has no event, and stops the sweep.
func TestProjectSweepNotSaved(t *testing.T) {
	c := newClockTest(t, 7, nil)
	previous := writeProjects
	t.Cleanup(func() { writeProjects = previous })
	writeProjects = func(*settings, projectsDisk) error { return errors.New("disk full") }
	c.sweep(5 * day)
	c.sweep(5*day + time.Hour)
	if failed := c.got.named("project.save_failed"); len(failed) != 1 || !is(failed[0], "action", "sweep") || len(c.got.named("project.expiring")) != 0 {
		t.Errorf("the events: %v", eventNames(c.got.all()))
	}
}

// One project that cannot be measured does not stop the next one. An entry that
// was edited by hand to something that NightAgent does not write is left alone.
func TestProjectSweepEach(t *testing.T) {
	c := newClockTest(t, 7, nil)
	first := savedProject(t, c.s, "shop")
	list := []project{first}
	for id, change := range map[string]func(*project){
		"nobox": func(p *project) { p.Box = nil }, "other": func(p *project) { p.Managed = false }, "far": func(p *project) { p.Machine = "nas" },
		"none": func(p *project) { p.Temporary = &projectTemporary{} }, "long": func(p *project) { p.Temporary = &projectTemporary{Days: 366} },
		"stays": func(p *project) { p.Temporary = nil }, "failed": func(p *project) { p.State = projectFailed }, "removed": func(p *project) { p.State = projectStateRemoved },
	} {
		p := first
		p.ID = id
		change(&p)
		list = append(list, p)
	}
	lost := first
	lost.ID = "lost" // its path has another ID, so it has no box
	list = append([]project{lost}, list...)
	c.e.mu.Lock()
	c.e.projects.Projects = list
	c.e.mu.Unlock()
	c.sweep(5 * day)
	for _, p := range c.e.projects.Projects {
		if swept := p.ID == "shop" || p.ID == "lost"; (p.Clock != nil) != swept {
			t.Errorf("%s has the clock %+v", p.ID, p.Clock)
		}
	}
	if begun := c.got.named("project.expiring"); len(begun) != 1 || !is(begun[0], "project", "shop") {
		t.Errorf("project.expiring: %+v", begun)
	}
	for _, item := range projectsList(t, c.e).Items {
		if swept := item.ID == "shop" || item.ID == "lost"; (item.Status.Warned != nil) != swept {
			t.Errorf("the status of %s is %+v", item.ID, item.Status)
		}
	}
}

// Never two sweeps at a time, and the next one an hour after the last began.
func TestProjectSweepDue(t *testing.T) {
	c := newClockTest(t, 7, nil)
	asked := func(after time.Duration) bool {
		c.e.mu.Lock()
		defer c.e.mu.Unlock()
		return c.e.sweepDue(clockStart.Add(after))
	}
	first, twice := asked(0), asked(2*time.Hour)
	c.e.sweepEnded()
	early, later := asked(time.Hour-1), asked(time.Hour)
	if !first || twice || early || !later {
		t.Errorf("due %t, during a sweep %t, before the hour %t, after it %t", first, twice, early, later)
	}
}

// A slow disk before this project must not shorten its warning.
func TestProjectSweepLate(t *testing.T) {
	c := newClockTest(t, 7, nil)
	var took syncatomic.Int64
	sweepTook = func(time.Time) time.Duration { return time.Duration(took.Load()) }
	previous := projectWalked
	t.Cleanup(func() { projectWalked = previous })
	projectWalked = func(string) error { took.Store(int64(50 * time.Minute)); return nil }
	c.sweep(7 * day)
	if w := savedProject(t, c.s, "shop").Clock.Warning; w == nil || !w.At.Equal(clockStart.Add(7*day+50*time.Minute)) {
		t.Errorf("the warning is %+v", w)
	}
}

func sameJSON(t *testing.T, a, b any) bool {
	t.Helper()
	x, err := json.Marshal(a)
	must(t, err)
	y, err := json.Marshal(b)
	must(t, err)
	return string(x) == string(y)
}
