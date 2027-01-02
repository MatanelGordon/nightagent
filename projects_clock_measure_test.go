package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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
	for name, test := range map[string]struct {
		why, held string
		prepare   func(c *clockTest)
	}{
		"a folder that cannot be read": {"unreadable", "may read everything in it", func(c *clockTest) {
			projectWalked = func(name string) error {
				if name == "work/closed" {
					return fs.ErrPermission
				}
				return nil
			}
		}},
		"a replaced folder": {"replaced", "not the one that NightAgent made", swap},
		"a missing mark":    {"replaced", "not the one that NightAgent made", func(c *clockTest) { must(c.T, os.Remove(filepath.Join(c.box(), boxToken))) }},
		"a missing box":     {"replaced", "not the one that NightAgent made", func(c *clockTest) { must(c.T, os.RemoveAll(c.box())) }},
		"no projects folder": {"replaced", "not the one that NightAgent made", func(c *clockTest) {
			must(c.T, os.RemoveAll(c.s.folder("projects")))
		}},
		"a folder replaced during the walk": {"replaced", "not the one that NightAgent made", func(c *clockTest) {
			projectWalked = func(name string) error {
				if name == "work/closed" {
					swap(c)
				}
				return nil
			}
		}},
		"the time limit": {"time", "took too long", func(c *clockTest) {
			projectMeasureTime = 20 * time.Millisecond
			projectWalked = func(string) error { time.Sleep(30 * time.Millisecond); return nil }
		}},
		"an earlier look that hangs": {"time", "took too long", func(c *clockTest) {
			release := make(chan struct{})
			c.Cleanup(func() { close(release) })
			projectMeasureTime = 20 * time.Millisecond
			projectWalked = func(string) error { <-release; return errors.New("late") }
			if _, err := c.e.measureProject(savedProject(c.T, c.s, "shop"), time.Now); !errors.Is(err, context.DeadlineExceeded) {
				c.Errorf("the look that hangs: %v", err)
			}
		}},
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
			token := savedProject(t, c.s, "shop").Box.Token
			test.prepare(c)
			c.sweep(23 * time.Hour) // not due yet
			if again := savedProject(t, c.s, "shop").Clock; !again.TriedAt.Equal(first.TriedAt) {
				t.Errorf("it was tried again after 23 hours: %+v", again)
			}
			c.sweep(day)
			got := savedProject(t, c.s, "shop").Clock
			if !got.TriedAt.Equal(clockStart.Add(day)) || !got.MeasuredAt.Equal(*first.MeasuredAt) || got.Bytes != first.Bytes || got.Files != first.Files || !got.Newest.Equal(*first.Newest) {
				t.Errorf("after the failed try: %+v, before it %+v", got, first)
			}
			c.sweep(day + time.Hour)
			status, told := c.status(), c.got.named("project.measure_failed")
			if len(status.Held) != 1 || !strings.Contains(status.Held[0], test.held) || !strings.Contains(status.Held[0], "2035-03-02 12:00 UTC") || *status.Bytes != 3 {
				t.Errorf("the status: %+v", status)
			}
			if len(told) != 1 || told[0].Level != "warn" || !is(told[0], "project", "shop") || !is(told[0], "why", test.why) || told[0].Data["err"] == nil {
				t.Fatalf("project.measure_failed: %+v", told)
			}
			if !strings.Contains(projectsFile(t, c.s), `"why": "`+test.why+`"`) {
				t.Errorf("the file has no cause: %s", projectsFile(t, c.s))
			}
			if text := fmt.Sprint(told[0], status.Held); strings.Contains(text, token) {
				t.Errorf("the token is in %s", text)
			}
		})
	}
}

// The cause goes when a try works, and an entry without one counts as unreadable.
func TestProjectMeasureCause(t *testing.T) {
	c := newClockTest(t, 7, nil)
	c.measures(false)
	c.sweep(0)
	file := projectsFile(t, c.s)
	c.measures(true)
	c.sweep(day)
	if again := projectsFile(t, c.s); !strings.Contains(file, `"why"`) || strings.Contains(again, `"why"`) || len(c.status().Held) != 0 {
		t.Errorf("the file was %s and became %s", file, again)
	}
	must(t, os.WriteFile(projectsPath(c.s), []byte(strings.Replace(file, `"why": "unreadable",`, "", 1)), 0600))
	disk, err := readProjects(c.s)
	must(t, err)
	c.e.mu.Lock()
	c.e.projects = disk
	c.e.mu.Unlock()
	if held := c.status().Held; len(held) != 1 || !strings.Contains(held[0], "may read everything in it") {
		t.Errorf("without a cause it is held by %q", held)
	}
}

// A folder that became a file during the walk was changed just now.
func TestProjectMeasureBecameFile(t *testing.T) {
	c := newClockTest(t, 7, nil)
	must(t, os.MkdirAll(filepath.Join(c.box(), "work", "a", "b"), 0700))
	datedBox(t, c.box(), clockStart)
	previous := projectWalked
	t.Cleanup(func() { projectWalked = previous })
	projectWalked = func(name string) error {
		if name == "work/a/b" {
			must(t, os.RemoveAll(filepath.Join(c.box(), "work", "a")))
			write(t, filepath.Join(c.box(), "work", "a"), "a file")
		}
		return nil
	}
	c.sweep(3 * day)
	if got := savedProject(t, c.s, "shop").Clock; got.failed() || !got.Newest.Equal(clockStart.Add(3*day)) {
		t.Errorf("the measurement is %+v", got)
	}
}

// A large folder is read in parts, and names may come and go between them.
func TestProjectMeasureParts(t *testing.T) {
	c := newClockTest(t, 7, nil)
	many := filepath.Join(c.box(), "work", "many")
	must(t, os.Mkdir(many, 0700))
	for i := range 5000 {
		write(t, filepath.Join(many, fmt.Sprintf("file-%05d.txt", i)), "1")
	}
	size := func() (projectSize, error) { return c.e.measureProject(savedProject(t, c.s, "shop"), time.Now) }
	if got, err := size(); err != nil || got.files != 5001 || got.bytes != 5003 {
		t.Errorf("the size is %+v, %v", got, err)
	}
	previous, looked := projectWalked, 0
	t.Cleanup(func() { projectWalked = previous })
	projectWalked = func(name string) error {
		if !strings.HasPrefix(name, "work/many/") {
			return nil
		}
		if looked++; looked == 1 {
			names, err := os.ReadDir(many)
			must(t, err)
			for _, entry := range names {
				must(t, os.Remove(filepath.Join(many, entry.Name())))
			}
			write(t, filepath.Join(many, "new.txt"), "new")
		}
		return nil
	}
	if _, err := size(); err != nil || looked > 2000 {
		t.Errorf("the walk looked at %d names that were gone, %v", looked, err)
	}
}

// A walk that fails deep in a tree leaves no folder open, and neither does one
// that works. A path that is too long for any other program ends it.
func TestProjectMeasureCloses(t *testing.T) {
	c := newClockTest(t, 7, nil)
	p := savedProject(t, c.s, "shop")
	must(t, os.MkdirAll(filepath.Join(c.box(), "work", "a", "b", "c"), 0700))
	open := func(when string) {
		t.Helper()
		fds, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Skip("only Linux lists the open files")
		}
		for _, fd := range fds {
			if to, err := os.Readlink(filepath.Join("/proc/self/fd", fd.Name())); err == nil && strings.HasPrefix(to, c.box()) {
				t.Errorf("%s %s stays open", when, to)
			}
		}
	}
	_, err := c.e.measureProject(p, time.Now)
	must(t, err)
	open("after a walk")
	previous := projectWalked
	t.Cleanup(func() { projectWalked = previous })
	projectWalked = func(name string) error {
		if name == "work/a/b/c" {
			return fs.ErrPermission
		}
		return nil
	}
	if _, err := c.e.measureProject(p, time.Now); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the failed walk: %v", err)
	}
	open("after a failed walk")
	projectWalked = previous
	deep, err := os.OpenRoot(filepath.Join(c.box(), "work"))
	must(t, err)
	for range 25 {
		must(t, deep.Mkdir(strings.Repeat("d", 200), 0700))
		next, err := deep.OpenRoot(strings.Repeat("d", 200))
		must(t, errors.Join(err, deep.Close()))
		deep = next
	}
	must(t, deep.Close())
	if _, err := c.e.measureProject(p, time.Now); !errors.Is(err, syscall.ENAMETOOLONG) {
		t.Errorf("a path of 5000 bytes: %v", err)
	}
	open("after a deep walk")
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
	if projectsFile(t, c.s) != before || len(c.got.named("project.expiring"))+len(c.got.named("project.measure_failed")) != 0 {
		t.Errorf("the stop saved %s", projectsFile(t, c.s))
	}
}
