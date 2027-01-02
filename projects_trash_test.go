package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// atTrashStep runs do each time a move or a restore is at this point, until the test
// ends.
func atTrashStep(t *testing.T, stage string, do func()) {
	t.Helper()
	previous := trashStep
	t.Cleanup(func() { trashStep = previous })
	trashStep = func(at string) {
		previous(at)
		if at == stage {
			do()
		}
	}
}

// boxTree is exactTree with names below the box, so that a box can be compared with
// itself at another place.
func boxTree(t *testing.T, box string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	for name, what := range exactTree(t, box) {
		tree[strings.TrimPrefix(name, box)] = what
	}
	return tree
}

// trashed is where the box of shop is in the trash.
func (c *clockTest) trashed() string {
	c.Helper()
	p := c.listed()
	if p.Trash == nil {
		c.Fatalf("the project %s has no trash", p.State)
	}
	return c.under(trashFolder, p.Trash.Name)
}

// wantTrashed fails unless the project is in the trash, and its box is there with this
// tree.
func (c *clockTest) wantTrashed(tree map[string]string) {
	c.Helper()
	p := savedProject(c.T, c.s, "shop")
	if p.State != projectStateTrashed || p.Trash == nil || p.Trash.Restoring || !sameJSON(c.T, p, c.listed()) {
		c.Fatalf("the project is not in the trash: %s %+v", p.State, p.Trash)
	}
	if !maps.Equal(tree, boxTree(c.T, c.trashed())) {
		c.Errorf("the box in the trash is not as it was: %v", boxTree(c.T, c.trashed()))
	}
	if treeNow(c.T, c.box()) != nil {
		c.Error("the box is still at its old place")
	}
}

// wantActive fails unless the project is active, and its box is at its place with this
// tree.
func (c *clockTest) wantActive(when string, tree map[string]string) {
	c.Helper()
	p := savedProject(c.T, c.s, "shop")
	if p.State != projectActive || p.Trash != nil || !sameJSON(c.T, p, c.listed()) {
		c.Fatalf("%s the project is not active: %s %+v", when, p.State, p.Trash)
	}
	if !maps.Equal(tree, boxTree(c.T, c.box())) {
		c.Errorf("%s the box is not as it was: %v", when, boxTree(c.T, c.box()))
	}
	if left, err := os.ReadDir(c.under(trashFolder)); err == nil && len(left) != 0 {
		c.Errorf("%s the trash has %v", when, left)
	}
}

// uncounted is the project without the count of its days in the trash, which each sweep
// saves anew.
func uncounted(p project) project {
	if p.Trash != nil {
		trash := *p.Trash
		trash.Due, trash.Seen, trash.Days = time.Time{}, time.Time{}, 0
		p.Trash = &trash
	}
	return p
}

// ask sends an action of the project shop with its tag.
func (c *clockTest) ask(action string) *httptest.ResponseRecorder {
	return send(c.e, "POST", "/api/projects/shop/"+action, "{}", ifMatch(projectTag(c.listed())))
}

// toTrash sends the wish of the user that the folder goes.
func (c *clockTest) toTrash() *httptest.ResponseRecorder {
	return send(c.e, "DELETE", "/api/projects/shop", `{"files":"trash"}`, ifMatch(projectTag(c.listed())))
}

// inTrash moves the folder there, as a user does, and returns its tree.
func (c *clockTest) inTrash() map[string]string {
	c.Helper()
	tree := boxTree(c.T, c.box())
	if response := c.toTrash(); response.Code != 200 {
		c.Fatalf("DELETE with files trash: %d %s", response.Code, response.Body)
	}
	c.wantTrashed(tree)
	return tree
}

// trashStatus is the status of shop in the list of the trash.
func (c *clockTest) trashStatus() projectStatus {
	c.Helper()
	var answer projectsAnswer
	must(c.T, json.Unmarshal(send(c.e, "GET", "/api/projects?state=trashed", "", nil).Body.Bytes(), &answer))
	if len(answer.Items) != 1 || answer.Items[0].ID != "shop" {
		c.Fatalf("the trash lists %+v", answer.Items)
	}
	return answer.Items[0].Status
}

// The folder goes at the later of the end and a whole warning, and not an hour before.
func TestProjectLifecycleTrash(t *testing.T) {
	for name, test := range map[string]struct {
		days, warn int              // 7 and 2 when they are 0
		first      func(*clockTest) // what happened before the hourly sweeps
		from, goes time.Duration    // the first hourly sweep, and the one that moves the folder
		at         map[time.Duration]func(*clockTest)
		begun      int // how many warnings began
		held       string
	}{
		"after its days":               {goes: 7 * day, begun: 1},
		"fewer days than warn_days":    {days: 1, goes: 2 * day, begun: 1},
		"off for a month":              {first: func(c *clockTest) { c.sweep(day) }, from: 35 * day, goes: 37 * day, begun: 1},
		"off for a month in a warning": {first: func(c *clockTest) { c.sweep(5 * day) }, from: 35 * day, goes: 37 * day, begun: 2},
		"off until just after its end": {first: func(c *clockTest) { c.hours(5*day, 6*day) }, from: 7*day + time.Hour, goes: 9*day + time.Hour, begun: 2},
		"a clock that jumps ahead":     {first: func(c *clockTest) { c.hours(5*day, 6*day) }, from: 60 * day, goes: 62 * day, begun: 2},
		"a shorter warn_days": {warn: 5, from: 2 * day, goes: 7*day + time.Hour, begun: 2, at: map[time.Duration]func(*clockTest){
			6*day + time.Hour: func(c *clockTest) { c.warnDays(1) },
		}},
		"shorter days": {days: 30, from: 10 * day, goes: 13 * day, begun: 1, at: map[time.Duration]func(*clockTest){
			10 * day: func(c *clockTest) { c.put(map[string]any{"temporary": map[string]int{"days": 3}}) },
		}},
		"not measured at its end": {from: 5 * day, goes: 8 * day, begun: 1, held: "unreadable", at: map[time.Duration]func(*clockTest){
			6 * day: func(c *clockTest) { c.measures(false) },
			8 * day: func(c *clockTest) { c.measures(true) },
		}},
		"held at its end": {from: 5 * day, goes: 7*day + 3*time.Hour, begun: 1, held: "git", at: map[time.Duration]func(*clockTest){
			6 * day: func(c *clockTest) { c.folder("shop", "work", ".git"); datedBox(c.T, c.box(), clockStart) },
			7*day + 3*time.Hour: func(c *clockTest) {
				must(c.T, os.Remove(c.under("shop", "work", ".git")))
				datedBox(c.T, c.box(), clockStart)
			},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, cmp.Or(test.days, 7), func(s config) { s["projects"]["warn_days"] = cmp.Or(test.warn, 2) })
			besideProjects(t, c.e, c.s)
			beside, docs := besideTree(t, c.s), savedProject(t, c.s, "docs")
			if test.first != nil {
				test.first(c)
			}
			tree := boxTree(t, c.box())
			for at := test.from; at < test.goes; at += time.Hour {
				if do := test.at[at]; do != nil {
					c.now = clockStart.Add(at)
					do(c)
				}
				if c.sweep(at); c.listed().State != projectActive {
					t.Fatalf("it went after %s, want %s", at, test.goes)
				}
			}
			if do := test.at[test.goes]; do != nil {
				do(c)
			}
			c.sweep(test.goes)
			c.wantTrashed(tree)
			went := c.got.named("project.trashed")
			if len(went) != 1 || went[0].Level != "info" || !is(went[0], "project", "shop") || !is(went[0], "why", "expired") || !is(went[0], "bytes", 3) || !is(went[0], "files", 1) ||
				!is(went[0], "delete_at", clockStart.Add(test.goes+3*day)) {
				t.Errorf("project.trashed: %+v", went)
			}
			if begun := len(c.got.named("project.expiring")); begun != test.begun || c.told() != test.held {
				t.Errorf("%d warnings began and it was held by %q, want %d and %q", begun, c.told(), test.begun, test.held)
			}
			entry, count := uncounted(savedProject(t, c.s, "shop")), len(c.got.all())
			c.hours(test.goes+time.Hour, test.goes+30*time.Hour)
			c.sweep(400 * day)
			c.wantTrashed(tree)
			if !sameJSON(t, uncounted(savedProject(t, c.s, "shop")), entry) || len(c.got.all()) != count {
				t.Error("later sweeps saved more than the count of the days, or logged something")
			}
			after := besideTree(t, c.s)
			maps.DeleteFunc(after, func(name, _ string) bool {
				return strings.HasPrefix(name, filepath.Join(c.s.folder("projects"), trashFolder))
			})
			if !maps.Equal(beside, after) || !sameJSON(t, docs, savedProject(t, c.s, "docs")) {
				t.Errorf("something beside the project changed: %v", after)
			}
		})
	}
}

// What the move finds after the rename decides. The folder goes back as it is, and the
// reason is told once in many hours.
func TestProjectTrashBack(t *testing.T) {
	inTrash := func(c *clockTest, name string) string { return filepath.Join(c.trashed(), name) }
	for name, test := range map[string]struct {
		stage string
		do    func(*clockTest)
		told  string
	}{
		"a file changed":    {"renamed", func(c *clockTest) { write(c.T, inTrash(c, "work/old.txt"), "new") }, "changed"},
		"a file came":       {"trashing", func(c *clockTest) { c.write("new.txt", "new") }, "changed"},
		"a repository came": {"renamed", func(c *clockTest) { must(c.T, os.MkdirAll(inTrash(c, "work/.git"), 0700)) }, "changed"},
		"a mount came":      {"renamed", func(c *clockTest) { c.mounts(inTrash(c, "work")) }, "changed"},
		"work was replaced": {"renamed", func(c *clockTest) { replaceFolder(c.T, inTrash(c, "work")) }, "changed"},
		"another token":     {"renamed", func(c *clockTest) { write(c.T, inTrash(c, boxToken), strings.Repeat("b", 32)+"\n") }, "changed"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, 7, nil)
			c.hours(5*day, 7*day-time.Hour)
			var tree map[string]string
			atTrashStep(t, test.stage, func() { test.do(c) })
			atTrashStep(t, "looked", func() { tree = boxTree(t, c.trashed()) })
			c.sweep(7 * day)
			c.wantActive("after the move", tree)
			c.wantTold("after the move", test.told, test.told)
			if held := c.got.named("project.held"); len(held) != 1 || lacks(held[0], "problem") {
				t.Errorf("project.held: %+v", held)
			}
			if len(c.got.named("project.trashed"))+len(c.got.named("project.delete_failed")) != 0 {
				t.Errorf("the events: %v", eventNames(c.got.all()))
			}
			if held := c.status().Held; len(held) != 1 || !strings.Contains(held[0], "not the same after its move") {
				t.Errorf("it is held by %q", held)
			}
		})
	}
}

func TestProjectTrashHeldOnce(t *testing.T) {
	away := func(c *clockTest) { must(c.T, os.Rename(c.box(), c.under("away"))) }
	for name, test := range map[string]struct {
		set    func(*clockTest) // before the first move
		word   string
		failed int // how often project.delete_failed is written
	}{
		"changed each hour": {func(c *clockTest) {
			atTrashStep(c.T, "renamed", func() {
				must(c.T, os.Chmod(filepath.Join(c.trashed(), "work", "old.txt"), 0600+os.FileMode(c.now.Hour()%2)*0100))
			})
		}, "changed", 0},
		"the folder is gone at the rename": {func(c *clockTest) {
			atTrashStep(c.T, "trashing", func() { away(c) })
			atTrashStep(c.T, "renamed", func() { must(c.T, os.Rename(c.under("away"), c.box())) })
		}, "not_moved", 1},
		"the trash is a file": {func(c *clockTest) { write(c.T, c.under(trashFolder), "mine") }, "not_moved", 1},
		"the trash is a link": {func(c *clockTest) { c.folder("other"); must(c.T, os.Symlink("other", c.under(trashFolder))) }, "not_moved", 1},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, 7, nil)
			c.hours(5*day, 7*day-time.Hour)
			test.set(c)
			c.hours(7*day, 7*day+5*time.Hour)
			c.wantTold("after six hours", test.word, test.word)
			if p := c.listed(); p.State != projectActive || p.Trash != nil || checkMadeFolder(p) != nil {
				t.Errorf("the project is %s with %+v: %v", p.State, p.Trash, checkMadeFolder(p))
			}
			failed := c.got.named("project.delete_failed")
			if len(failed) != test.failed || len(failed) > 0 && (!is(failed[0], "stage", "move") || !is(failed[0], "path", c.box()) || failed[0].Level != "warn" || lacks(failed[0], "err")) {
				t.Errorf("project.delete_failed: %+v", failed)
			}
		})
	}
}

// What was put in the place of the box before the rename goes back as it is, and is
// never taken for the box.
func TestProjectTrashSwapped(t *testing.T) {
	for name, swap := range map[string]func(*clockTest){
		"another folder": func(c *clockTest) { c.folder("shop", "work"); c.write("mine.txt", "mine") },
		"a file":         func(c *clockTest) { write(c.T, c.box(), "mine") },
		"a link":         func(c *clockTest) { must(c.T, os.Symlink("away", c.box())) },
	} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, 7, nil)
			c.hours(5*day, 7*day-time.Hour)
			box := boxTree(t, c.box())
			var other map[string]string
			atTrashStep(t, "trashing", func() {
				must(t, os.Rename(c.box(), c.under("away")))
				swap(c)
				other = boxTree(t, c.box())
			})
			c.sweep(7 * day)
			c.wantActive("after the move", other)
			c.wantTold("after the move", "changed", "changed")
			if !maps.Equal(box, boxTree(t, c.under("away"))) {
				t.Error("the box that somebody moved changed")
			}
		})
	}
}

// A box that cannot go back waits in the trash for a decision, and can be restored
// when its name is free.
func TestProjectTrashNameTaken(t *testing.T) {
	for name, take := range map[string]func(*clockTest){
		"an empty folder": func(c *clockTest) { c.folder("shop") },
		"a file":          func(c *clockTest) { write(c.T, c.box(), "mine") },
		"a link":          func(c *clockTest) { must(c.T, os.Symlink("nowhere", c.box())) },
	} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, 7, nil)
			c.hours(5*day, 7*day-time.Hour)
			atTrashStep(t, "renamed", func() { write(t, filepath.Join(c.trashed(), "work", "old.txt"), "newer"); take(c) })
			c.hours(7*day, 7*day+5*time.Hour)
			p, before := c.listed(), exactTree(t, c.under())
			if p.State != projectStateTrashed || !p.Trash.Stays || p.Trash.Bytes != 5 || c.told() != "name_taken" || len(c.got.named("project.trashed")) != 0 {
				t.Fatalf("the project is %s with %+v, told %q", p.State, p.Trash, c.told())
			}
			status := c.trashStatus()
			if len(status.Held) != 1 || !strings.Contains(status.Held[0], c.box()) || !strings.Contains(status.Held[0], c.trashed()) || status.DeleteAt != nil || status.TrashedAt == nil {
				t.Errorf("the status: %+v", status)
			}
			wantProjectsCode(t, c.ask("restore"), 409, "folder_taken")
			if !maps.Equal(before, exactTree(t, c.under())) || !sameJSON(t, p, c.listed()) {
				t.Error("a restore that was refused changed something")
			}
			tree := boxTree(t, c.trashed())
			must(t, os.Remove(c.box()))
			changedProject(t, c.ask("restore"))
			c.wantActive("after the restore", tree)
		})
	}
}

// A move that cannot be ended waits, and the next sweep ends it.
func TestProjectTrashPending(t *testing.T) {
	c := newClockTest(t, 7, nil)
	c.hours(5*day, 7*day-time.Hour)
	tree := boxTree(t, c.box())
	atTrashStep(t, "looked", c.engine(func(e *engine) { e.queueFault = errors.New("broken") }))
	c.sweep(7 * day)
	waits := func(when string, failed int) {
		t.Helper()
		p := savedProject(t, c.s, "shop")
		if p.State != projectTrashing || !maps.Equal(tree, boxTree(t, c.trashed())) || len(c.got.named("project.delete_failed")) != failed {
			t.Fatalf("%s the project is %s, and the events are %v", when, p.State, eventNames(c.got.all()))
		}
	}
	waits("after the gate closed", 1)
	if !is(c.got.named("project.delete_failed")[0], "stage", "save") {
		t.Errorf("project.delete_failed: %+v", c.got.named("project.delete_failed"))
	}
	c.sweep(7*day + time.Hour)
	waits("behind a closed gate", 1)
	c.engine(func(e *engine) { e.queueFault, e.mode = nil, "run-now" })()
	c.reload()
	c.sweep(7*day + 2*time.Hour)
	waits("in run-now", 1)
	wantProjectsCode(t, c.ask("keep"), 409, "not_ready")
	wantProjectsCode(t, c.ask("restore"), 409, "not_ready")
	wantProjectsCode(t, c.toTrash(), 409, "not_ready")
	wantProjectsCode(t, send(c.e, "DELETE", "/api/projects/shop", "{}", ifMatch(projectTag(c.listed()))), 409, "not_ready")
	c.engine(func(e *engine) { e.mode = "serve" })()
	trashStep = func(string) {}
	mark := c.under(projectsMark)
	must(t, os.Rename(mark, mark+"-away"))
	c.sweep(7*day + 3*time.Hour)
	waits("without the mark", 2)
	must(t, os.Rename(mark+"-away", mark))
	c.sweep(7*day + 4*time.Hour)
	c.wantTrashed(tree)
	if went := c.got.named("project.trashed"); len(went) != 1 || !is(went[0], "delete_at", c.now.Add(3*day)) {
		t.Errorf("project.trashed: %+v", went)
	}
}

// A look after the move that hangs says nothing about the folder, so it stays where it
// is until a look ends.
func TestProjectTrashHangs(t *testing.T) {
	c := newClockTest(t, 7, nil)
	c.hours(5*day, 7*day-time.Hour)
	tree, limit, release := boxTree(t, c.box()), projectMeasureTime, make(chan struct{})
	t.Cleanup(func() { projectMeasureTime = limit })
	atTrashStep(t, "renamed", func() {
		projectMeasureTime = 50 * time.Millisecond
		c.atWalk(func(string) error { <-release; return nil })
	})
	c.sweep(7 * day)
	if p := c.listed(); p.State != projectTrashing || c.told() != "" {
		t.Errorf("the project is %s and told %q", p.State, c.told())
	}
	c.sweep(7*day + time.Hour) // the first look still hangs
	if failed := c.got.named("project.delete_failed"); len(failed) != 2 || !is(failed[0], "stage", "look") || !is(failed[1], "stage", "look") {
		t.Errorf("project.delete_failed: %+v", failed)
	}
	close(release)
	eventually(t, "the end of the late look", func() bool {
		projectMeasures.mu.Lock()
		defer projectMeasures.mu.Unlock()
		return len(projectMeasures.ops) == 0
	})
	projectMeasureTime = limit
	c.sweep(7*day + 2*time.Hour)
	c.wantTrashed(tree)
}

// A name in the file that NightAgent does not give leads nowhere.
func TestProjectTrashName(t *testing.T) {
	for _, name := range []string{"", "shop", "../docs", "shop-../../x", "other-0123456789abcdef", "shop-0123456789ABCDEF", "shop-0123456789abcdef0", "shop-0123456789abcdef\n", "shop-0123456789abcde/"} {
		for _, state := range []string{projectTrashing, projectStateTrashed} {
			c := newClockTest(t, 7, nil)
			c.inTrash()
			c.entry(func(p *project) {
				trash := *p.Trash
				trash.Name, trash.Restoring = name, state == projectStateTrashed
				p.State, p.Trash = state, &trash
			})
			before, file := exactTree(t, c.under()), c.listed()
			c.sweep(time.Hour)
			if !maps.Equal(before, exactTree(t, c.under())) || !sameJSON(t, file, c.listed()) || len(c.got.named("project.delete_failed")) != 1 {
				t.Errorf("the name %q in the state %s changed something: %v", name, state, eventNames(c.got.all()))
			}
			c.entry(func(p *project) {
				trash := *p.Trash
				trash.Restoring = false
				p.State, p.Trash = projectStateTrashed, &trash
			})
			wantProjectsCode(t, c.ask("restore"), 409, "folder_replaced")
			if !maps.Equal(before, exactTree(t, c.under())) {
				t.Errorf("a restore with the name %q changed something", name)
			}
		}
	}
}

// A project that changes between the check and the move does not go.
func TestProjectTrashWishEnds(t *testing.T) {
	for name, do := range map[string]func(*clockTest){
		"kept":              func(c *clockTest) { changedProject(c.T, c.ask("keep")) },
		"a run":             func(c *clockTest) { must(c.T, c.e.projectStarts(c.listed())) },
		"a longer time":     func(c *clockTest) { c.put(map[string]any{"temporary": map[string]int{"days": 30}}) },
		"a longer warning":  func(c *clockTest) { c.warnDays(5) },
		"the gate closes":   func(c *clockTest) { c.engine(func(e *engine) { e.mode = "run-now" })() },
		"a prompt names it": func(c *clockTest) { queuedOne(c.T, c.e, "cart.md", inShop, `"new_chain":true`) },
	} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, 7, nil)
			c.hours(5*day, 7*day-time.Hour)
			tree := boxTree(t, c.box())
			atTrashStep(t, "checked", func() { do(c) })
			c.sweep(7 * day)
			c.wantActive("after the sweep", tree)
			if len(c.got.named("project.trashed")) != 0 {
				t.Error("project.trashed was written")
			}
		})
	}
}
