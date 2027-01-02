package main

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// entry changes the project shop in memory, as an edit by hand and a restart do.
func (c *clockTest) entry(change func(*project)) {
	c.Helper()
	c.e.mu.Lock()
	defer c.e.mu.Unlock()
	list := slices.Clone(c.e.projects.Projects)
	box := *list[0].Box
	list[0].Box = &box
	change(&list[0])
	c.e.projects.Projects = list
}

// listed is the project shop as the engine knows it.
func (c *clockTest) listed() project {
	c.Helper()
	disk, err := c.e.projectsNow()
	must(c.T, err)
	return disk.Projects[0]
}

// atWalk runs do at each name of a walk until the test ends.
func (c *clockTest) atWalk(do func(name string) error) {
	previous := projectWalked
	c.Cleanup(func() { projectWalked = previous })
	projectWalked = do
}

// hangs makes each walk hang until the test ends, and the time limit short. The limit
// gets short when the projects folder is open, because that look must work.
func (c *clockTest) hangs() {
	limit, open, release := projectMeasureTime, openMarkedRoot, make(chan struct{})
	c.atWalk(func(string) error { <-release; return errors.New("late") })
	c.Cleanup(func() {
		close(release)
		eventually(c.T, "the end of a late walk", func() bool {
			projectMeasures.mu.Lock()
			defer projectMeasures.mu.Unlock()
			return len(projectMeasures.ops) == 0
		})
		projectMeasureTime, openMarkedRoot = limit, open
	})
	openMarkedRoot = func(s *settings, disk projectsDisk) (*os.Root, error) {
		defer func() { projectMeasureTime = 20 * time.Millisecond }()
		return open(s, disk)
	}
}

// mounts sets what is mounted beside the root of the system.
func (c *clockTest) mounts(paths ...string) {
	previous := mountPoints
	c.Cleanup(func() { mountPoints = previous })
	mounts := []mountPoint{{Root: "/", Path: "/", Type: "ext4"}}
	for _, path := range paths {
		mounts = append(mounts, mountPoint{Root: "/data", Path: path, Type: "ext4"})
	}
	mountPoints = func() []mountPoint { return mounts }
}

// otherDevice gives this name in the box another device than the box has.
func (c *clockTest) otherDevice(name string) {
	previous := walkDevice
	c.Cleanup(func() { walkDevice = previous })
	walkDevice = func(at string, info fs.FileInfo) uint64 {
		if at == name {
			return previous(at, info) + 1
		}
		return previous(at, info)
	}
}

// under is a name below the folder of the projects.
func (c *clockTest) under(names ...string) string {
	return filepath.Join(append([]string{filepath.Dir(c.box())}, names...)...)
}

func (c *clockTest) folder(names ...string) {
	c.Helper()
	must(c.T, os.MkdirAll(c.under(names...), 0700))
}

// engine changes the engine under its lock.
func (c *clockTest) engine(change func(*engine)) func() {
	return func() {
		c.e.mu.Lock()
		defer c.e.mu.Unlock()
		change(c.e)
	}
}

// swapSchedules puts an empty folder in the place of that of the schedules.
func (c *clockTest) swapSchedules() {
	c.Helper()
	root := c.e.recurring.root
	must(c.T, os.Rename(root, root+"-away"))
	must(c.T, os.Mkdir(root, 0750))
}

func (c *clockTest) schedule(enabled bool, text string) {
	c.Helper()
	writeSchedule(c.T, c.e.recurring.root, "nightly", filesFor(settingsJSON("Nightly", enabled, farInterval), text))
}

// stops tells the engine to stop, and gives it another channel for the end of the test.
func (c *clockTest) stops() {
	close(c.e.stop)
	c.Cleanup(func() { c.e.stop = make(chan struct{}) })
}

func copied(t *testing.T, from, to string) {
	t.Helper()
	if out, err := exec.Command("cp", "-a", from, to).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v %s", err, out)
	}
}

// treeNow is exactTree, or nothing when the folder is gone.
func treeNow(t *testing.T, path string) map[string]string {
	t.Helper()
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return exactTree(t, path)
}

// heldRow is one state of a project whose time is over, and the words that hold it.
type heldRow struct {
	asked    bool
	unwalked bool // nothing of its box may be looked at
	meddled  bool // the row itself changes the box during the look
	set      func(*clockTest)
	want     string // with a space between the words
}

func TestProjectHeld(t *testing.T) {
	repository := func(c *clockTest, at string) {
		for _, name := range []string{"objects", "refs"} {
			c.folder("shop", at, name)
		}
		write(c.T, c.under("shop", at, "HEAD"), "ref: refs/heads/main\n")
	}
	state := func(state string) heldRow {
		return heldRow{set: func(c *clockTest) { c.entry(func(p *project) { p.State = state }) }, want: "not_active"}
	}
	rows := map[string]heldRow{
		"nothing": {set: func(*clockTest) {}},

		"not managed": {unwalked: true, set: func(c *clockTest) { c.entry(func(p *project) { p.Managed = false }) }, want: "not_managed"},
		"no box":      {unwalked: true, set: func(c *clockTest) { c.entry(func(p *project) { p.Box = nil }) }, want: "not_managed"},
		"another machine": {unwalked: true, set: func(c *clockTest) {
			c.entry(func(p *project) { p.Machine = "nas" })
		}, want: "machine"},
		"not temporary":               {set: func(c *clockTest) { c.entry(func(p *project) { p.Temporary = nil }) }, want: "not_temporary"},
		"days that nobody can choose": {set: func(c *clockTest) { c.entry(func(p *project) { p.Temporary = &projectTemporary{Days: 366} }) }, want: "not_temporary"},
		"not temporary, and asked":    {asked: true, set: func(c *clockTest) { c.entry(func(p *project) { p.Temporary = nil }) }},
		"not managed, and asked":      {asked: true, unwalked: true, set: func(c *clockTest) { c.entry(func(p *project) { p.Managed = false }) }, want: "not_managed"},

		"the mark is missing": {set: func(c *clockTest) { must(c.T, os.Remove(c.under(projectsMark))) }, want: "mark"},
		"another mark":        {set: func(c *clockTest) { write(c.T, c.under(projectsMark), strings.Repeat("a", 32)+"\n") }, want: "mark"},
		"no projects folder":  {set: func(c *clockTest) { must(c.T, os.Rename(c.under(), c.under()+"-away")) }, want: "mark replaced"},
		"the settings name another projects folder": {set: func(c *clockTest) {
			copied(c.T, c.under(), c.under()+"-new")
			c.e.s.values["folders"]["projects"] = c.under() + "-new"
		}, want: "replaced"},

		"work was replaced":       {set: func(c *clockTest) { replaceFolder(c.T, c.under("shop", "work")) }, want: "replaced"},
		"work was never finished": {set: func(c *clockTest) { c.entry(func(p *project) { p.Box.Inode = 0 }) }, want: "replaced"},
		"the box is gone":         {set: func(c *clockTest) { must(c.T, os.Rename(c.box(), c.under("away"))) }, want: "replaced"},
		"the box is a copy": {set: func(c *clockTest) {
			copied(c.T, c.box(), c.under("copy"))
			must(c.T, os.Rename(c.box(), c.under("away")))
			must(c.T, os.Rename(c.under("copy"), c.box()))
		}, want: "replaced"},
		"the box is a link": {set: func(c *clockTest) {
			must(c.T, os.Rename(c.box(), c.under("away")))
			must(c.T, os.Symlink("away", c.box()))
		}, want: "replaced"},
		"work is a link": {set: func(c *clockTest) {
			must(c.T, os.Rename(c.under("shop", "work"), c.under("shop", "away")))
			must(c.T, os.Symlink("away", c.under("shop", "work")))
		}, want: "replaced"},
		"the token is missing": {set: func(c *clockTest) { must(c.T, os.Remove(c.under("shop", boxToken))) }, want: "replaced"},
		"the token is damaged": {set: func(c *clockTest) { write(c.T, c.under("shop", boxToken), "short\n") }, want: "replaced"},
		"another token":        {set: func(c *clockTest) { write(c.T, c.under("shop", boxToken), strings.Repeat("b", 32)+"\n") }, want: "replaced"},
		"work replaced in the walk": {meddled: true, set: func(c *clockTest) {
			c.atWalk(onceAt("work/old.txt", func() { replaceFolder(c.T, c.under("shop", "work")) }))
		}, want: "replaced"},
		"the box replaced in the walk": {meddled: true, set: func(c *clockTest) {
			c.atWalk(onceAt("work/old.txt", func() {
				must(c.T, os.Rename(c.box(), c.under("away")))
				c.folder("shop", "work")
			}))
		}, want: "replaced"},
		"another folder has its inode": {set: func(c *clockTest) {
			must(c.T, os.Rename(c.box(), c.under("away")))
			c.folder("shop", "work")
			write(c.T, c.under("shop", boxToken), strings.Repeat("b", 32)+"\n")
			c.entry(func(p *project) { p.Box.Inode = inodeAt(c.T, c.under("shop", "work")) })
		}, want: "replaced"},

		"a folder that cannot be read": {set: func(c *clockTest) { c.measures(false) }, want: "unreadable"},
		"a walk that takes too long":   {set: (*clockTest).hangs, want: "time"},

		"a mount at the box":           {set: func(c *clockTest) { c.mounts(c.box()) }, want: "mounted"},
		"a mount in work":              {set: func(c *clockTest) { c.mounts(c.under("shop", "work", "data")) }, want: "mounted"},
		"mounts beside and around it":  {set: func(c *clockTest) { c.mounts(c.under("shop2"), c.under("shop2", "work"), c.under()) }},
		"a folder on another device":   {set: func(c *clockTest) { c.folder("shop", "work", "a", "b"); c.otherDevice("work/a/b") }, want: "mounted"},
		"a file on another device":     {set: func(c *clockTest) { c.otherDevice("work/old.txt") }},
		"a mount in a walk that hangs": {set: func(c *clockTest) { c.mounts(c.under("shop", "work")); c.hangs() }, want: "time mounted"},
		".git is a folder":             {set: func(c *clockTest) { c.folder("shop", "work", ".git") }, want: "git"},
		".git is a file":               {set: func(c *clockTest) { c.write(".git", "gitdir: /srv/shop") }, want: "git"},
		".git is a link":               {set: func(c *clockTest) { must(c.T, os.Symlink("nowhere", c.under("shop", "work", ".git"))) }, want: "git"},
		".git is deep":                 {set: func(c *clockTest) { c.folder("shop", "work", "a", "b", "c", ".git") }, want: "git"},
		".git is in the context":       {set: func(c *clockTest) { c.folder("shop", "context", ".git") }, want: "git"},
		".git is beside work":          {set: func(c *clockTest) { c.folder("shop", ".git") }, want: "git"},
		".GIT":                         {set: func(c *clockTest) { c.folder("shop", "work", ".GIT") }, want: "git"},
		".git in a part that cannot be read": {set: func(c *clockTest) {
			c.folder("shop", "work", ".git")
			c.atWalk(onceAt("work/.git", nil))
		}, want: "unreadable git"},
		"a bare repository":             {set: func(c *clockTest) { repository(c, "work/shop.git") }, want: "git"},
		"work is a bare repository":     {set: func(c *clockTest) { repository(c, "work") }, want: "git"},
		"HEAD alone":                    {set: func(c *clockTest) { c.write("HEAD", "a file") }},
		"HEAD and objects":              {set: func(c *clockTest) { c.write("HEAD", "a file"); c.folder("shop", "work", "objects") }},
		"the parts in different places": {set: func(c *clockTest) { c.write("HEAD", "a file"); c.folder("shop", "work", "objects", "refs") }},
		"names with git in them":        {set: func(c *clockTest) { c.write(".gitignore", "*.log"); c.folder("shop", "work", "git") }},

		"a run": {set: func(c *clockTest) { waitingRun(c.T, c.e, inProject(c.s, "1a-work.md", "shop")) }, want: "in_use"},
		"a prompt of the chain by its choice": {set: func(c *clockTest) {
			queuedOne(c.T, c.e, "cart.md", "Work", choose(`{"use":"project","id":"shop"}`))
		}, want: "in_use"},
		"a prompt of the chain by its front matter": {set: func(c *clockTest) {
			queuedOne(c.T, c.e, "cart.md", inShop, `"new_chain":true`)
		}, want: "in_use"},
		"a prompt of another project": {set: func(c *clockTest) {
			queuedOne(c.T, c.e, "cart.md", "Work", `"new_chain":true`)
		}},
		"a schedule that no scan has seen": {set: func(c *clockTest) { c.schedule(true, inShop) }, want: "in_use"},
		"a schedule that is off":           {set: func(c *clockTest) { c.schedule(false, inShop) }, want: "in_use"},
		"a schedule of another project":    {set: func(c *clockTest) { c.schedule(true, "Work") }},
		"a schedule whose project cannot be read": {set: func(c *clockTest) {
			c.schedule(true, "---\nproject: shop\nWork")
		}, want: "unknown"},

		"the queue is faulted":              {set: func(c *clockTest) { c.engine(func(e *engine) { e.queueFault = errors.New("broken") })() }, want: "unknown"},
		"the state of a run was not saved":  {set: func(c *clockTest) { c.engine(func(e *engine) { e.fault = errors.New("broken") })() }, want: "unknown"},
		"the projects are faulted":          {set: func(c *clockTest) { c.engine(func(e *engine) { e.projectsFault = errors.New("broken") })() }, want: "unknown"},
		"no folder of the schedules":        {set: func(c *clockTest) { must(c.T, os.Rename(c.e.recurring.root, c.e.recurring.root+"-away")) }, want: "unknown"},
		"a swapped folder of the schedules": {set: (*clockTest).swapSchedules, want: "unknown"},
		"run-now":                           {set: func(c *clockTest) { c.engine(func(e *engine) { e.mode = "run-now" })() }, want: "unknown"},
		"the schedules have not loaded":     {set: func(c *clockTest) { c.engine(func(e *engine) { e.recurring = nil })() }, want: "unknown"},
		"the service stops":                 {set: (*clockTest).stops, want: "unknown"},

		"a download":                    {set: func(c *clockTest) { c.engine(func(e *engine) { e.projectWorks("shop") })() }, want: "busy"},
		"a download of another project": {set: func(c *clockTest) { c.engine(func(e *engine) { e.projectWorks("docs") })() }},
		"a download that ended":         {set: func(c *clockTest) { c.works()() }},
		"one of two downloads that ended, twice": {set: func(c *clockTest) {
			first := c.works()
			c.works()
			first()
			first()
		}, want: "busy"},

		"several, and not managed": {unwalked: true, set: func(c *clockTest) {
			c.entry(func(p *project) { p.Managed, p.Temporary, p.Machine, p.State = false, nil, "nas", projectFailed })
			c.works()
		}, want: "not_managed not_temporary machine not_active busy"},
		"several at once": {set: func(c *clockTest) {
			queuedOne(c.T, c.e, "cart.md", inShop, `"new_chain":true`)
			c.entry(func(p *project) { p.Temporary, p.State = nil, projectFailed })
			must(c.T, os.Remove(c.under(projectsMark)))
			c.folder("shop", "work", ".git")
			c.mounts(c.under("shop", "work", "data"))
			c.works()
			c.swapSchedules()
		}, want: "not_temporary not_active mark mounted git in_use unknown busy"},
	}
	for _, name := range projectStates {
		if name != projectActive {
			rows["the state "+name] = state(name)
		}
	}
	if runtime.GOOS == "linux" {
		rows["no list of mounts"] = heldRow{set: func(c *clockTest) {
			c.mounts()
			mountPoints = func() []mountPoint { return nil }
		}, want: "unreadable"}
	}
	for name, row := range rows {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, 7, nil)
			row.set(c)
			if row.unwalked {
				c.atWalk(func(name string) error { t.Errorf("the walk looked at %s", name); return nil })
			}
			c.e.mu.Lock()
			p := c.e.projects.Projects[0]
			c.e.mu.Unlock()
			projects := c.under()
			before, file, shared := treeNow(t, projects), projectsFile(t, c.s), treeNow(t, projects+"-new")
			check := c.e.projectHeld(p, row.asked, time.Now)
			if got := strings.Join(check.words(), " "); got != row.want {
				t.Errorf("it is held by %q, want %q: %+v", got, row.want, check.holds)
			}
			if !row.meddled && !maps.Equal(before, treeNow(t, projects)) || !maps.Equal(shared, treeNow(t, projects+"-new")) || projectsFile(t, c.s) != file {
				t.Error("the check changed something")
			}
			if worked := check.err == nil; worked != (check.print != "") || worked != (check.size.files > 0) || row.want == "" && !worked {
				t.Errorf("the walk gave %+v, %q and the error %v", check.size, check.print, check.err)
			}
			for _, hold := range check.holds {
				unread := slices.Contains([]string{"mark", "replaced", "unreadable", "time", "unknown"}, hold.word)
				if unread != (hold.cause != nil) || unread && p.Box != nil && strings.Contains(hold.cause.Error(), p.Box.Token) {
					t.Errorf("%s has the cause %v", hold.word, hold.cause)
				}
			}
		})
	}
}

// works registers a download of the project shop.
func (c *clockTest) works() (done func()) {
	c.e.mu.Lock()
	defer c.e.mu.Unlock()
	return c.e.projectWorks("shop")
}

// onceAt is a hook that runs do at the first look at this name, or fails there
// without do.
func onceAt(at string, do func()) func(string) error {
	done := false
	return func(name string) error {
		switch {
		case name != at || done:
			return nil
		case do == nil:
			return fs.ErrPermission
		}
		done = true
		do()
		return nil
	}
}

// A source on a share that does not answer stops only the check of the mark: the box
// is looked at, and a measurement still works.
func TestProjectHeldMarkHangs(t *testing.T) {
	c := newClockTest(t, 7, nil)
	limit, open, release := projectMeasureTime, openMarkedRoot, make(chan struct{})
	t.Cleanup(func() {
		close(release)
		eventually(t, "the end of a late look", func() bool {
			projectMeasures.mu.Lock()
			defer projectMeasures.mu.Unlock()
			return len(projectMeasures.ops) == 0
		})
		projectMeasureTime, openMarkedRoot = limit, open
	})
	projectMeasureTime = time.Second
	openMarkedRoot = func(*settings, projectsDisk) (*os.Root, error) { <-release; return nil, errors.New("late") }
	c.folder("shop", "work", ".git")
	for range 2 {
		check := c.e.projectHeld(c.listed(), false, time.Now)
		if got := strings.Join(check.words(), " "); got != "mark git" || check.err != nil || !strings.Contains(check.holds[0].cause.Error(), "such as that of a source") {
			t.Errorf("it is held by %q, the walk gave %v: %+v", got, check.err, check.holds)
		}
	}
	if size, err := c.e.measureProject(c.listed(), time.Now); err != nil || size.files == 0 {
		t.Errorf("a measurement gave %+v, %v", size, err)
	}
}

// A word that is not in heldOrder still holds the project, after the others.
func TestProjectHeldNewWord(t *testing.T) {
	check := newProjectCheck([]projectHold{{word: "later"}, {word: heldGit}, {word: "later"}}, boxWalk{})
	if got := strings.Join(check.words(), " "); got != "git later" {
		t.Errorf("it is held by %q", got)
	}
}

// A project that nothing works on any more leaves nothing behind.
func TestProjectHeldBusyEnds(t *testing.T) {
	c := newClockTest(t, 7, nil)
	first, second := c.works(), c.works()
	first()
	second()
	second()
	if len(c.e.busy) != 0 {
		t.Errorf("busy is %v", c.e.busy)
	}
}

// The print of two looks is the same, also by another name of the box, and any
// change of a file or folder gives another one.
func TestProjectHeldPrint(t *testing.T) {
	c := newClockTest(t, 7, nil)
	c.folder("shop", "work", "a", "b")
	c.write("a/b/deep.txt", "12345")
	c.write("same.txt", "one")
	datedBox(t, c.box(), clockStart)
	look := func(name string) string {
		t.Helper()
		root, err := os.OpenRoot(c.under())
		must(t, err)
		defer func() { must(t, root.Close()) }()
		walk := walkBox(t.Context(), root, name, c.listed().Box, time.Now)
		must(t, walk.err)
		return walk.print
	}
	first := look("shop")
	if again := look("shop"); again != first || len(first) < 64 || strings.Trim(first, "0123456789abcdef") != "" {
		t.Errorf("two looks gave %q and %q", first, again)
	}
	if held := c.e.projectHeld(c.listed(), false, time.Now).print; held != first {
		t.Errorf("the check gave %q, a walk %q", held, first)
	}
	must(t, os.Rename(c.box(), c.under("moved")))
	if moved := look("moved"); moved != first {
		t.Errorf("by its new name it is %q, was %q", moved, first)
	}
	must(t, os.Rename(c.under("moved"), c.box()))
	work := func(name string) string { return c.under("shop", "work", name) }
	// The times of the files stay as they were where a change can keep them, and the
	// change time of the system counts only at the end, because every change moves it.
	t.Cleanup(func() { changedAt = statChange })
	changedAt = func(fs.FileInfo) string { return "" }
	first = look("shop")
	for _, change := range []struct {
		name string
		do   func()
	}{
		{"a write", func() { c.write("same.txt", "more than one"); datedBox(t, c.box(), clockStart) }},
		{"a new time", func() { c.date("same.txt", time.Nanosecond) }},
		{"a rename", func() { must(t, os.Rename(work("same.txt"), work("other.txt"))); datedBox(t, c.box(), clockStart) }},
		{"a new empty folder", func() { c.folder("shop", "work", "empty"); datedBox(t, c.box(), clockStart) }},
		{"a chmod", func() { must(t, os.Chmod(work("other.txt"), 0400)) }},
		{"another file with the same size and time", func() {
			b := mustRead(t, work("old.txt"))
			write(t, work("new.txt"), string(b))
			must(t, os.Rename(work("new.txt"), work("old.txt")))
			datedBox(t, c.box(), clockStart)
		}},
		{"a file beside work", func() { write(t, c.under("shop", "notes.txt"), "notes"); datedBox(t, c.box(), clockStart) }},
		{"a deletion", func() { must(t, os.Remove(work("a/b/deep.txt"))); datedBox(t, c.box(), clockStart) }},
	} {
		change.do()
		next := look("shop")
		if next == first {
			t.Errorf("after %s the print is the same", change.name)
		}
		first = next
	}
	changedAt = statChange
	changed := func() string {
		info, err := os.Lstat(work("old.txt"))
		must(t, err)
		return changedAt(info)
	}
	before := changed()
	eventually(t, "the next tick of the clock of the file system", func() bool {
		file, err := os.OpenFile(work("old.txt"), os.O_WRONLY, 0)
		must(t, err)
		_, err = file.WriteString("new")
		must(t, errors.Join(err, file.Close()))
		datedBox(t, c.box(), clockStart)
		return changed() != before
	})
	changedAt = func(info fs.FileInfo) string { // of this file only
		if info.Name() == "old.txt" {
			return statChange(info)
		}
		return ""
	}
	written := look("shop")
	changedAt = func(info fs.FileInfo) string {
		if info.Name() == "old.txt" {
			return before
		}
		return ""
	}
	if look("shop") == written {
		t.Error("after a write in place that keeps the size and the time the print is the same")
	}
	changedAt = statChange
	first = look("shop")
	// The token is not in it, and the box itself is not.
	must(t, os.Chtimes(c.under("shop", boxToken), time.Now(), time.Now()))
	must(t, os.Chtimes(c.box(), time.Now(), time.Now()))
	if look("shop") != first {
		t.Error("the times of the token and the box are in the print")
	}
}

// The walk proves the box again at its end, by itself: on a box that was moved no look
// at the path of the project comes after it.
func TestProjectHeldWalkProves(t *testing.T) {
	for name, test := range map[string]struct {
		during func(*clockTest)
		want   error
	}{
		"nothing":    {func(*clockTest) {}, nil},
		"it is gone": {func(c *clockTest) { must(c.T, os.Rename(c.box(), c.under("away"))) }, errBoxMissing},
		"a link": {func(c *clockTest) {
			must(c.T, os.Rename(c.box(), c.under("away")))
			must(c.T, os.Symlink("away", c.box()))
		}, errBoxOther},
		"another box": {func(c *clockTest) { must(c.T, os.Rename(c.box(), c.under("away"))); c.folder("shop", "work") }, errBoxOther},
		"other work":  {func(c *clockTest) { replaceFolder(c.T, c.under("shop", "work")) }, errBoxOther},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, 7, nil)
			root, err := os.OpenRoot(c.under())
			must(t, err)
			defer func() { must(t, root.Close()) }()
			c.atWalk(onceAt("work/old.txt", func() { test.during(c) }))
			if walk := walkBox(t.Context(), root, "shop", c.listed().Box, time.Now); !errors.Is(walk.err, test.want) || (walk.print == "") != (test.want != nil) {
				t.Errorf("the walk gave %q and %v, want %v", walk.print, walk.err, test.want)
			}
		})
	}
}

// A file beside work and context would go with the box, so it counts too.
func TestProjectHeldBeside(t *testing.T) {
	c := newClockTest(t, 7, nil)
	write(t, c.under("shop", "notes.txt"), "12345")
	datedBox(t, c.box(), clockStart)
	at := clockStart.Add(time.Hour)
	must(t, os.Chtimes(c.under("shop", "notes.txt"), at, at))
	if size, err := c.e.measureProject(c.listed(), time.Now); err != nil || size.bytes != 3+5 || size.files != 2 || !size.newest.Equal(at) {
		t.Errorf("the size is %+v, %v", size, err)
	}
}
