package main

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Only the time in which NightAgent looked counts for the days in the trash.
func TestProjectDeleteCounted(t *testing.T) {
	at := func(after time.Duration) time.Time { return clockStart.Add(after) }
	// seen is what a sweep at this time saved, for an end at due.
	seen := func(last, due time.Duration, days int) projectTrash {
		return projectTrash{At: clockStart, Seen: at(last), Due: at(due), Days: days}
	}
	absurd := time.Date(9999, 12, 31, 23, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		trash projectTrash
		now   time.Duration
		days  int           // projects.trash_days, 3 when it is 0
		due   time.Duration // after the start
		over  bool
		again bool // the days begin again, so the time of the move is now
	}{
		"the first sweep":                        {trash: projectTrash{At: clockStart}, now: time.Hour, due: 3 * day},
		"an hour later":                          {trash: seen(day, 3*day, 3), now: day + time.Hour, due: 3 * day},
		"an hour before the end":                 {trash: seen(3*day-2*time.Hour, 3*day, 3), now: 3*day - time.Hour, due: 3 * day},
		"the end":                                {trash: seen(3*day-time.Hour, 3*day, 3), now: 3 * day, due: 3 * day, over: true},
		"held after the end":                     {trash: seen(9*day, 3*day, 3), now: 9*day + time.Hour, due: 3 * day, over: true},
		"off for less than two hours":            {trash: seen(3*day-time.Hour, 3*day, 3), now: 3*day + 30*time.Minute, due: 3 * day, over: true},
		"off for a month":                        {trash: seen(day, 3*day, 3), now: 31 * day, due: 33 * day},
		"off for a month an hour before the end": {trash: seen(3*day-time.Hour, 3*day, 3), now: 33 * day, due: 33*day + time.Hour},
		"a jump of a hundred years":              {trash: seen(day, 3*day, 3), now: 36500 * day, due: 36502 * day},
		"the clock went back by half an hour":    {trash: seen(day, 3*day, 3), now: day - 30*time.Minute, due: 3 * day},
		"the clock went back by a day":           {trash: seen(2*day, 3*day, 3), now: day, due: 4 * day, again: true},
		"the clock went back before the move":    {trash: seen(2*day, 3*day, 3), now: -30 * day, due: -27 * day, again: true},
		"a longer setting":                       {trash: seen(day, 3*day, 3), now: day + time.Hour, days: 10, due: 10 * day},
		"a longer setting at the end":            {trash: seen(3*day-time.Hour, 3*day, 3), now: 3 * day, days: 4, due: 4 * day},
		"a shorter setting":                      {trash: seen(10*day, 30*day, 30), now: 10*day + time.Hour, days: 1, due: 11*day + time.Hour},
		"a shorter setting near the end":         {trash: seen(30*day-2*time.Hour, 30*day, 30), now: 30*day - time.Hour, days: 1, due: 30 * day},
		"a shorter setting after a month off":    {trash: seen(day, 30*day, 30), now: 40 * day, days: 2, due: 42 * day},
		"the release before, off for a month":    {trash: projectTrash{At: clockStart}, now: 31 * day, due: 34 * day},
		"no time at all":                         {now: 9 * day, due: 12 * day, again: true},
		"no time of the move":                    {trash: projectTrash{Seen: at(9 * day), Due: at(2 * day), Days: 3}, now: 9 * day, due: 12 * day, again: true},
		"a move in the year 9999":                {trash: projectTrash{At: absurd}, now: day, due: 4 * day, again: true},
		"seen in the year 9999":                  {trash: projectTrash{At: clockStart, Seen: absurd, Due: at(day), Days: 3}, now: 9 * day, due: 12 * day, again: true},
		"a move in the year 1":                   {trash: projectTrash{At: time.Time{}.Add(time.Hour)}, now: day, due: 4 * day},
		"seen in the year 1":                     {trash: projectTrash{At: clockStart, Seen: time.Time{}.Add(time.Hour), Due: at(3 * day), Days: 3}, now: 9 * day, due: 12 * day},
		"an end before the days":                 {trash: seen(day, day, 3), now: day + time.Hour, due: 4*day + time.Hour, again: true},
		"seen and no end":                        {trash: projectTrash{At: clockStart, Seen: at(day), Days: 3}, now: day + time.Hour, due: 4*day + time.Hour, again: true},
		"no days":                                {trash: seen(day, 3*day, 0), now: day + time.Hour, due: 4*day + time.Hour, again: true},
		"days below zero":                        {trash: seen(day, 3*day, -400), now: day + time.Hour, due: 4*day + time.Hour, again: true},
		"too many days":                          {trash: seen(day, 3*day, 91), now: day + time.Hour, due: 4*day + time.Hour, again: true},
	} {
		t.Run(name, func(t *testing.T) {
			days := test.days
			if days == 0 {
				days = 3
			}
			now, before := at(test.now), test.trash
			got := test.trash.counted(now, days)
			if !got.Due.Equal(at(test.due)) || got.over(now) != test.over || !got.Seen.Equal(now) || got.Days != days {
				t.Errorf("due %v, want %v; over %t; seen %v; days %d", got.Due, at(test.due), got.over(now), got.Seen, got.Days)
			}
			if moved := before.At; test.again && !got.At.Equal(now) || !test.again && !got.At.Equal(moved) {
				t.Errorf("the time of the move is %v, it was %v", got.At, moved)
			}
			if next := got.counted(now, days); !sameJSON(t, next, got) {
				t.Errorf("a second count at the same time gave %+v, the first %+v", next, got)
			}
			if !sameJSON(t, before, test.trash) {
				t.Error("the entry itself changed")
			}
		})
	}
	if (projectTrash{}).over(clockStart) {
		t.Error("a folder whose days nobody counted is over")
	}
}

// outside is a folder beside the projects folder, with files that nobody may touch.
func (c *clockTest) outside() (path string, tree map[string]string) {
	c.Helper()
	path = filepath.Join(c.TempDir(), "outside")
	must(c.T, os.MkdirAll(filepath.Join(path, "deep"), 0750))
	write(c.T, filepath.Join(path, "mine.txt"), "mine")
	write(c.T, filepath.Join(path, "deep", "more.txt"), "more")
	return path, exactTree(c.T, path)
}

// wantDeleted fails unless the files of shop are gone for good, and the list and the
// events say so once.
func (c *clockTest) wantDeleted(bytes, files int64) {
	c.Helper()
	p := savedProject(c.T, c.s, "shop")
	if p.State != projectStateRemoved || p.Trash != nil || p.Clock != nil || p.Deleted == nil || !sameJSON(c.T, p, c.listed()) {
		c.Fatalf("the project is not deleted: %s %+v %+v", p.State, p.Trash, p.Deleted)
	}
	if d := *p.Deleted; !d.At.Equal(c.now) || d.Bytes != bytes || d.Files != files || d.Why != "grace_over" || d.LastActivity.IsZero() {
		c.Errorf("the record is %+v", d)
	}
	if left, err := os.ReadDir(c.under(trashFolder)); err != nil || len(left) != 0 {
		c.Errorf("the trash has %v, %v", left, err)
	}
	if treeNow(c.T, c.box()) != nil {
		c.Error("the box is at its old place")
	}
	gone := c.got.named("project.deleted")
	if len(gone) != 1 || gone[0].Level != "info" || !is(gone[0], "project", "shop") || !is(gone[0], "name", "Shop") || !is(gone[0], "bytes", bytes) ||
		!is(gone[0], "files", files) || !is(gone[0], "why", "grace_over") || !isTime(gone[0], "last_activity", p.Deleted.LastActivity) {
		c.Errorf("project.deleted: %+v", gone)
	}
}

// The folder is there an hour before the end of its days in the trash, and is gone at
// the end. What is beside it stays as it is, and later sweeps do nothing.
func TestProjectDeleteAfterItsDays(t *testing.T) {
	bothWishes(t, func(t *testing.T, byUser bool) {
		m := newBoxMove(t, byUser)
		box := lstatInode(t, m.box())
		m.wantAnswer("the move", m.start(), 200, "")
		p, moved := m.wantSettled("after the move", projectStateTrashed, box), m.now
		tree := boxTree(t, m.trashed())
		for m.now.Before(moved.Add(3*day - time.Hour)) {
			m.nextSweep()
		}
		m.wantTrashed(tree)
		if status := m.trashStatus(); status.DeleteAt == nil || !status.DeleteAt.Equal(moved.Add(3*day)) || len(status.Held) != 0 {
			t.Errorf("the status before the end: %+v", status)
		}
		m.nextSweep()
		m.wantDeleted(p.Trash.Bytes, p.Trash.Files)
		file, count := projectsFile(t, m.s), len(m.got.all())
		for range 30 {
			m.nextSweep()
		}
		if projectsFile(t, m.s) != file || len(m.got.all()) != count {
			t.Error("later sweeps saved or logged something")
		}
		if !maps.Equal(m.neighbours(), m.beside) {
			t.Errorf("the neighbours changed from %v to %v", m.beside, m.neighbours())
		}
	})
}

// A link is removed and not followed.
func TestProjectDeleteLinkOutside(t *testing.T) {
	m := newBoxMove(t, true)
	path, outside := m.outside()
	for name, to := range map[string]string{"folder": path, "file": filepath.Join(path, "mine.txt"), "beside": m.under("docs")} {
		must(t, os.Symlink(to, filepath.Join(m.box(), "work", "deep", name)))
	}
	m.wantAnswer("the move", m.start(), 200, "")
	p, moved := m.listed(), m.now
	for m.now.Before(moved.Add(3 * day)) {
		m.nextSweep()
	}
	m.wantDeleted(p.Trash.Bytes, p.Trash.Files)
	if after := exactTree(t, path); !maps.Equal(after, outside) {
		t.Errorf("the folder outside changed from %v to %v", outside, after)
	}
	if !maps.Equal(m.neighbours(), m.beside) {
		t.Errorf("the neighbours changed from %v to %v", m.beside, m.neighbours())
	}
}
