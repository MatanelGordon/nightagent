package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// over runs the service for an hour at a time until the time of the project is
// over, and a check has run.
func (c *clockTest) over() {
	c.Helper()
	c.hours(5*day, 7*day)
}

// hours is a sweep each hour, from and to included.
func (c *clockTest) hours(from, to time.Duration) {
	c.Helper()
	for at := from; at <= to; at += time.Hour {
		c.sweep(at)
	}
}

// told are the words of project.held so far.
func (c *clockTest) told() string {
	var words []string
	for _, r := range c.got.named("project.held") {
		words = append(words, fmt.Sprint(r.Data["why"]))
	}
	return strings.Join(words, " ")
}

func (c *clockTest) wantTold(when, told, stored string) {
	c.Helper()
	held := ""
	if clock := savedProject(c.T, c.s, "shop").Clock; clock != nil {
		held = strings.Join(clock.Held, " ")
	}
	if c.told() != told || held != stored {
		c.Errorf("%s the events say %q and the file %q, want %q and %q", when, c.told(), held, told, stored)
	}
}

// reload gives the engine the projects of the file, as a restart does.
func (c *clockTest) reload() {
	c.Helper()
	disk, err := readProjects(c.s)
	must(c.T, err)
	c.e.mu.Lock()
	defer c.e.mu.Unlock()
	c.e.projects = disk
}

// Before the time is over nobody asks what holds the project.
func TestProjectSweepHeldOnlyAtTheEnd(t *testing.T) {
	c := newClockTest(t, 7, nil)
	c.folder("shop", "work", ".git")
	datedBox(t, c.box(), clockStart)
	asked := 0
	previous := mountPoints
	t.Cleanup(func() { mountPoints = previous })
	mountPoints = func() []mountPoint { asked++; return previous() }
	c.hours(0, 7*day-time.Hour)
	if c.wantTold("before the end", "", ""); asked != 0 || len(c.status().Held) != 0 {
		t.Errorf("before the end the check ran %d times: %q", asked, c.status().Held)
	}
	c.sweep(7 * day)
	c.sweep(7*day + time.Hour)
	if c.wantTold("after the end", "git", "git"); asked != 2 {
		t.Errorf("after the end the check ran %d times in two hours", asked)
	}
	if clock := savedProject(t, c.s, "shop").Clock; !clock.TriedAt.Equal(c.now) || clock.failed() {
		t.Errorf("the check is no measurement: %+v", clock)
	}
}

// Each reason is told once, also over a restart, and again when it comes back.
func TestProjectSweepHeldOnce(t *testing.T) {
	c := newClockTest(t, 7, nil)
	repository, queued := c.under("shop", "work", ".git"), ""
	// The times stay, so that no change counts as an activity.
	hour, still := 7*24, func(change func()) { change(); datedBox(t, c.box(), clockStart) }
	next := func() {
		t.Helper()
		hour++
		c.sweep(time.Duration(hour) * time.Hour)
	}
	still(func() { must(t, os.Mkdir(repository, 0700)) })
	c.over()
	for range 30 {
		next()
	}
	c.wantTold("after many hours", "git", "git")
	c.reload()
	next()
	c.wantTold("after a restart", "git", "git")
	queued = queuedOne(t, c.e, "cart.md", inShop, `"new_chain":true`).ID
	next()
	next()
	c.wantTold("with a second reason", "git in_use", "git in_use")
	still(func() { must(t, os.Remove(repository)) })
	next()
	c.wantTold("without the first", "git in_use", "in_use")
	still(func() { must(t, os.Mkdir(repository, 0700)) })
	next()
	c.wantTold("with the first again", "git in_use git", "git in_use")
	queueWant(t, queueCall(t, c.e, "DELETE", "/api/queue/"+queued, "{}"), 200, "")
	still(func() { must(t, os.Remove(repository)) })
	next()
	c.wantTold("without any", "git in_use git", "")
	if file := projectsFile(t, c.s); strings.Contains(file, `"held"`) {
		t.Errorf("the file still has held: %s", file)
	}
	if begun := c.got.named("project.expiring"); len(begun) != 1 {
		t.Errorf("%d warnings began", len(begun))
	}
}

// What the event says, and that no token is in it.
func TestProjectSweepHeldEvent(t *testing.T) {
	c := newClockTest(t, 7, nil)
	token := c.listed().Box.Token
	c.hours(5*day, 7*day-time.Hour)
	c.folder("shop", "work", ".git")
	datedBox(t, c.box(), clockStart)
	write(t, c.under(projectsMark), strings.Repeat("a", 32)+"\n")
	c.sweep(7 * day)
	told := c.got.named("project.held")
	if len(told) != 2 || !is(told[0], "why", "mark") || !is(told[1], "why", "git") {
		t.Fatalf("project.held: %+v", told)
	}
	for _, r := range told {
		if r.Level != "info" || !is(r, "project", "shop") || !strings.Contains(r.Message, "Shop") || !strings.Contains(r.Message, "When NightAgent last looked") {
			t.Errorf("the event: %+v", r)
		}
	}
	if !strings.Contains(fmt.Sprint(told[0].Data["problem"]), "another list") || !lacks(told[1], "problem") {
		t.Errorf("the problems are %v and %v", told[0].Data["problem"], told[1].Data["problem"])
	}
	answers := send(c.e, "GET", "/api/projects", "", nil).Body.String() + send(c.e, "GET", "/api/projects/shop", "", nil).Body.String()
	if all := fmt.Sprint(c.got.all()) + answers; strings.Contains(all, token) || strings.Contains(all, strings.Repeat("a", 32)) {
		t.Error("a token is in an event or an answer")
	}
}

// Without a save nothing is told, and after a restart the next check tells it.
func TestProjectSweepHeldNotSaved(t *testing.T) {
	c := newClockTest(t, 7, nil)
	c.folder("shop", "work", ".git")
	datedBox(t, c.box(), clockStart)
	c.hours(5*day, 7*day-time.Hour)
	works := writeProjects
	t.Cleanup(func() { writeProjects = works })
	writeProjects = func(*settings, projectsDisk) error { return errors.New("disk full") }
	c.sweep(7 * day)
	c.wantTold("after a save that failed", "", "")
	writeProjects = works
	c.engine(func(e *engine) { e.projectsFault = nil })()
	c.sweep(7*day + time.Hour)
	c.wantTold("after the restart", "git", "git")
}

// A file that changed since the last measurement ends the warning at the check.
func TestProjectSweepHeldActivity(t *testing.T) {
	c := newClockTest(t, 7, nil)
	c.folder("shop", "work", ".git")
	datedBox(t, c.box(), clockStart)
	c.over()
	c.date("old.txt", 7*day+30*time.Minute)
	c.sweep(7*day + time.Hour)
	c.wantTold("after the activity", "git", "")
	if status := c.status(); *status.Warned || len(status.Held) != 0 || !status.ExpiresAt.Equal(clockStart.Add(14*day+30*time.Minute)) {
		t.Errorf("the status: %+v", status)
	}
	c.hours(7*day+2*time.Hour, 14*day+time.Hour)
	c.wantTold("at the later end", "git git", "git")
}

// When the warning stops counting during a check that fails, the sweep measures once
// more, and never a third time. A new warning begins only when that works.
func TestProjectSweepHeldNewWarning(t *testing.T) {
	for name, works := range map[string]bool{"the second walk works": true, "both walks fail": false} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, 7, nil)
			ends := c.works()
			c.over()
			ends()
			walks := 0
			c.atWalk(func(name string) error {
				if name != "work" {
					return nil
				}
				if walks++; walks == 1 {
					c.warnDays(1) // the warning that stands was given for 2 days
				}
				if works && walks > 1 {
					return nil
				}
				return fs.ErrPermission
			})
			c.sweep(7*day + time.Hour)
			begun := len(c.got.named("project.expiring"))
			if clock := savedProject(t, c.s, "shop").Clock; walks != 2 || clock.failed() == works || (begun == 2) != works || c.told() != "busy" {
				t.Errorf("after %d walks %d warnings began, and the clock is %+v", walks, begun, clock)
			}
		})
	}
}

// A check whose walk fails is a failed try only when one was due.
func TestProjectSweepHeldUnmeasured(t *testing.T) {
	c := newClockTest(t, 7, nil)
	ends := c.works()
	c.over()
	ends()
	c.measures(false)
	c.hours(7*day+time.Hour, 7*day+23*time.Hour)
	if failed := c.got.named("project.measure_failed"); len(failed) != 0 {
		t.Errorf("within a day it failed %d times", len(failed))
	}
	c.wantTold("within a day", "busy unreadable", "unreadable")
	if held := c.status().Held; len(held) != 1 || !strings.Contains(held[0], "When NightAgent last looked") {
		t.Errorf("within a day it is held by %q", held)
	}
	c.hours(8*day, 9*day+23*time.Hour)
	if failed := c.got.named("project.measure_failed"); len(failed) != 2 {
		t.Errorf("in two days it failed %d times", len(failed))
	}
	// The sentence of the failed measurement says the same already.
	if held := c.status().Held; len(held) != 1 || !strings.Contains(held[0], "could not read the whole folder") {
		t.Errorf("after the failed try it is held by %q", held)
	}
	c.wantTold("after two days", "busy unreadable", "unreadable")
}

// Every word that a sweep can store has its own sentence, as long as the time is over.
func TestProjectSweepHeldStatus(t *testing.T) {
	c := newClockTest(t, 7, nil)
	c.folder("shop", "work", ".git")
	datedBox(t, c.box(), clockStart)
	c.over()
	words := []string{"mark", "replaced", "unreadable", "time", "mounted", "git", "in_use", "unknown", "busy", "changed", "not_moved"}
	stored := func(words ...string) {
		c.entry(func(p *project) {
			clock := *p.Clock
			clock.Held = words
			p.Clock = &clock
		})
	}
	stored(append([]string{"later_word"}, words...)...)
	held := c.status().Held
	if len(held) != len(words) || len(slices.Compact(slices.Sorted(slices.Values(held)))) != len(words) {
		t.Fatalf("%d words have the sentences %q", len(words), held)
	}
	for i, sentence := range held {
		if !strings.HasPrefix(sentence, "When NightAgent last looked, ") || !strings.HasSuffix(sentence, ".") || strings.Count(sentence, ". ") == 0 {
			t.Errorf("%s has the sentence %q", words[i], sentence)
		}
	}
	// A warning that ends by a longer warn_days, or an activity, ends the sentences at once.
	c.warnDays(5)
	if held = c.status().Held; len(held) != 0 {
		t.Errorf("before the later end it is held by %q", held)
	}
	c.warnDays(2)
	must(t, c.e.projectStarts(c.listed()))
	if held = c.status().Held; len(held) != 0 {
		t.Errorf("after a run it is held by %q", held)
	}
	c.sweep(7*day + time.Hour)
	c.wantTold("after the run", "git", "")
}

// No check, no reason and no end moves or changes a file.
func TestProjectSweepHeldTouchesNothing(t *testing.T) {
	c := newClockTest(t, 7, nil)
	c.folder("shop", "work", ".git")
	c.folder("shop", "work", "empty")
	datedBox(t, c.box(), clockStart)
	queuedOne(t, c.e, "cart.md", inShop, `"new_chain":true`)
	c.works()
	before := exactTree(t, c.under())
	c.hours(5*day, 9*day)
	c.wantTold("after the end", "git in_use busy", "git in_use busy")
	if !maps.Equal(before, exactTree(t, c.under())) {
		t.Error("the checks changed the folders")
	}
}
