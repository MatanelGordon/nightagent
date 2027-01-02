package main

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A walk counts files, folders and links, follows no link, and changes nothing.
func TestProjectMeasure(t *testing.T) {
	c := newClockTest(t, 7, nil)
	beside := filepath.Join(filepath.Dir(c.box()), "beside")
	must(t, os.MkdirAll(filepath.Join(beside, "work"), 0700))
	write(t, filepath.Join(beside, "work", "big.txt"), strings.Repeat("x", 1000))
	must(t, os.MkdirAll(filepath.Join(c.box(), "work", "a", "b"), 0700))
	c.write("a/b/deep.txt", "12345")
	write(t, filepath.Join(c.box(), "context", "notes.md"), "1234567")
	for name, to := range map[string]string{"out": beside, "file": filepath.Join(beside, "work", "big.txt"), "gone": "nothing", "round": ".."} {
		must(t, os.Symlink(to, filepath.Join(c.box(), "work", "a", name)))
	}
	size := func() projectSize {
		t.Helper()
		found, err := c.e.measureProject(savedProject(t, c.s, "shop"), time.Now)
		must(t, err)
		return found
	}
	before := exactTree(t, c.s.folder("projects"))
	if got := size(); got.bytes != 3+5+7 || got.files != 3+4 {
		t.Errorf("the size is %d bytes in %d files", got.bytes, got.files)
	}
	if !maps.Equal(before, exactTree(t, c.s.folder("projects"))) {
		t.Error("the walk changed something")
	}
	// Each of these is the newest by itself, rounded up to the second.
	for _, name := range []string{"work", "context", "work/a", "work/a/b", "work/a/b/deep.txt", "context/notes.md", "."} {
		datedBox(t, filepath.Join(c.box(), "context"), clockStart)
		must(t, os.RemoveAll(filepath.Join(c.box(), "work", "a", "gone")))
		for _, link := range []string{"out", "file", "round"} {
			must(t, os.RemoveAll(filepath.Join(c.box(), "work", "a", link)))
		}
		datedBox(t, c.box(), clockStart)
		at := clockStart.Add(time.Hour + time.Nanosecond)
		must(t, os.Chtimes(filepath.Join(c.box(), name), at, at))
		if got := size().newest; !got.Equal(clockStart.Add(time.Hour + time.Second)) {
			t.Errorf("with %s changed the newest time is %s", name, got)
		}
	}
}

// What cannot be read as a whole gives no size, and the old one stays.
func TestProjectMeasureFails(t *testing.T) {
	swap := func(c *clockTest) { replaceFolder(c.T, filepath.Join(c.box(), "work")) }
	for name, prepare := range map[string]func(c *clockTest){
		"a folder that cannot be read": func(c *clockTest) {
			projectWalked = func(name string) error {
				if name == "work/closed" {
					return fs.ErrPermission
				}
				return nil
			}
		},
		"a replaced folder": swap,
		"a missing mark":    func(c *clockTest) { must(c.T, os.Remove(filepath.Join(c.box(), boxToken))) },
		"a folder replaced during the walk": func(c *clockTest) {
			projectWalked = func(name string) error {
				if name == "work/closed" {
					swap(c)
				}
				return nil
			}
		},
		"the time limit": func(c *clockTest) {
			projectMeasureTime = 20 * time.Millisecond
			projectWalked = func(string) error { time.Sleep(30 * time.Millisecond); return nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, 7, nil)
			walked, limit := projectWalked, projectMeasureTime
			t.Cleanup(func() {
				eventually(t, "the end of a late walk", func() bool {
					projectMeasures.mu.Lock()
					defer projectMeasures.mu.Unlock()
					return len(projectMeasures.ops) == 0
				})
				projectWalked, projectMeasureTime = walked, limit
			})
			must(t, os.Mkdir(filepath.Join(c.box(), "work", "closed"), 0700))
			c.date("closed", 0)
			c.date("", 0)
			c.sweep(0)
			first := savedProject(t, c.s, "shop").Clock
			if first == nil || first.MeasuredAt == nil || first.Bytes != 3 {
				t.Fatalf("the first measurement: %+v", first)
			}
			c.write("more.txt", "much more")
			prepare(c)
			c.sweep(23 * time.Hour) // not due yet
			if again := savedProject(t, c.s, "shop").Clock; !again.TriedAt.Equal(first.TriedAt) {
				t.Errorf("it was tried again after 23 hours: %+v", again)
			}
			c.sweep(day)
			got := savedProject(t, c.s, "shop").Clock
			if !got.TriedAt.Equal(clockStart.Add(day)) || !got.MeasuredAt.Equal(*first.MeasuredAt) || got.Bytes != first.Bytes || got.Files != first.Files || !got.Newest.Equal(*first.Newest) {
				t.Errorf("after the failed try: %+v, before it %+v", got, first)
			}
			if status := c.status(); len(status.Held) != 1 || !strings.Contains(status.Held[0], "could not read") || *status.Bytes != 3 {
				t.Errorf("the status: %+v", status)
			}
		})
	}
}

// A name that goes away during the walk was changed just now.
func TestProjectMeasureGone(t *testing.T) {
	c := newClockTest(t, 7, nil)
	c.write("second.txt", "2")
	datedBox(t, c.box(), clockStart)
	previous := projectWalked
	t.Cleanup(func() { projectWalked = previous })
	projectWalked = func(name string) error {
		if name == "work/second.txt" {
			must(t, os.Remove(filepath.Join(c.box(), name)))
		}
		return nil
	}
	c.sweep(3 * day)
	if got := savedProject(t, c.s, "shop").Clock; got == nil || got.Newest == nil || !got.Newest.Equal(clockStart.Add(3*day)) || got.Files != 1 {
		t.Errorf("the measurement: %+v", got)
	}
}

// A time that JSON cannot write must not make the save fail: that would stop all
// projects.
func TestProjectMeasureOddTimes(t *testing.T) {
	for at, want := range map[time.Time]time.Time{
		clockStart:        clockStart,
		clockStart.Add(1): clockStart.Add(time.Second),
		time.Unix(-1, 5):  time.Unix(0, 0),
		time.Date(20000, 1, 1, 0, 0, 0, 0, time.UTC):     latestTime,
		time.Date(9999, 12, 31, 23, 59, 59, 1, time.UTC): latestTime,
		time.Date(-5, 1, 1, 0, 0, 0, 0, time.UTC):        latestTime,
		time.Unix(1<<63-1, 0):                            latestTime,
	} {
		if got := roundedUp(at); !got.Equal(want) || got.Location() != time.UTC {
			t.Errorf("%v became %v, want %v", at, got, want)
		}
	}
}

// A stop of the service ends a walk at once, and is no failed try.
func TestProjectMeasureStopped(t *testing.T) {
	c := newClockTest(t, 7, nil)
	before, previous := projectsFile(t, c.s), projectWalked
	walking, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { projectWalked = previous })
	late := make(chan struct{})
	projectWalked = func(string) error { close(walking); <-release; close(late); return errors.New("late") }
	c.e.tasks.Go(func() { c.e.sweepProjects(clockStart.Add(5 * day)) })
	select {
	case <-walking:
	case <-time.After(10 * time.Second):
		t.Fatal("no walk began")
	}
	closed := make(chan struct{})
	go func() { c.e.close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Error("the stop waits for the walk")
	}
	close(release)
	<-late
	<-closed
	if projectsFile(t, c.s) != before || len(c.got.named("project.expiring")) != 0 {
		t.Errorf("the stop saved %s", projectsFile(t, c.s))
	}
}
