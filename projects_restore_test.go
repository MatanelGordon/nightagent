package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Keep makes a project one that stays, and moves nothing.
func TestProjectTrashKeep(t *testing.T) {
	for name, test := range map[string]struct {
		at       time.Duration
		expiring bool
	}{"in a warning": {5 * day, true}, "before one": {day, false}} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, 7, nil)
			c.sweep(test.at)
			tree, old := boxTree(t, c.box()), projectTag(c.listed())
			response := c.ask("keep")
			kept := changedProject(t, response)
			if p := c.listed(); kept.Temporary != nil || p.Clock != nil || !p.Edited.Equal(c.now) || response.Header().Get("ETag") != projectTag(p) || projectTag(p) == old {
				t.Errorf("the project is %+v, and the tag %s", p, response.Header().Get("ETag"))
			}
			if told := c.got.named("project.kept"); len(told) != 1 || !is(told[0], "project", "shop") || !is(told[0], "was_expiring", test.expiring) {
				t.Errorf("project.kept: %+v", told)
			}
			wantProjectsCode(t, send(c.e, "POST", "/api/projects/shop/keep", "{}", ifMatch(old)), 412, "revision_changed")
			file := projectsFile(t, c.s)
			c.now = c.now.Add(time.Hour)
			changedProject(t, c.ask("keep")) // it stays already
			if projectsFile(t, c.s) != file || len(c.got.named("project.kept")) != 1 {
				t.Error("a second Keep saved or logged something")
			}
			c.hours(test.at+2*time.Hour, 9*day)
			c.sweep(60 * day)
			c.wantActive("much later", tree)
		})
	}
	t.Run("refused", func(t *testing.T) {
		c := newClockTest(t, 7, nil)
		addTestProject(t, c.e, "own", "Own", projectFolderIn(t, c.s, "own"))
		changedProject(t, send(c.e, "POST", "/api/projects/own/keep", "{}", ifMatch(projectTagOf(t, c.e, "own"))))
		tag := projectTag(c.listed())
		for _, action := range []string{"keep", "restore"} {
			path := "/api/projects/shop/" + action
			wantProjectsCode(t, send(c.e, "POST", path, "{}", nil), 428, "precondition_required")
			wantProjectsCode(t, send(c.e, "POST", path, `{"x":1}`, ifMatch(tag)), 400, "invalid_request")
			wantProjectsCode(t, send(c.e, "POST", "/api/projects/nothing/"+action, "{}", ifMatch(tag)), 404, "not_found")
			wantProjectsCode(t, send(c.e, "POST", path, "{}", ifMatch(`"0123456789"`)), 412, "revision_changed")
			wantProjectsCode(t, send(c.e, "GET", path, "", nil), 404, "not_found")
		}
		wantProjectsCode(t, c.ask("restore"), 409, "not_ready")
		tree := c.inTrash()
		wantProjectsCode(t, c.ask("keep"), 409, "not_ready")
		c.wantTrashed(tree)
		if len(c.got.named("project.kept")) != 0 {
			t.Error("a Keep that changed nothing has an event")
		}
	})
}

// After a restore the days start again, and a whole new warning comes before the folder
// goes for the second time.
func TestProjectTrashRestore(t *testing.T) {
	c := newClockTest(t, 7, nil)
	tree, tag := boxTree(t, c.box()), projectTag(c.listed())
	c.hours(5*day, 7*day)
	c.wantTrashed(tree)
	if projectTag(c.listed()) != tag {
		t.Error("the move changed the tag")
	}
	write(t, filepath.Join(c.trashed(), "work", "late.txt"), "late") // the user wants it back as it is
	tree = boxTree(t, c.trashed())
	c.now = clockStart.Add(8 * day)
	response := c.ask("restore")
	back := changedProject(t, response)
	c.wantActive("after the restore", tree)
	if p := c.listed(); back.Status.Folder != "ok" || p.Clock != nil || !p.Edited.Equal(c.now) || p.Temporary == nil || response.Header().Get("ETag") != projectTag(p) {
		t.Errorf("the answer is %+v, the project %+v", back, p)
	}
	if told := c.got.named("project.restored"); len(told) != 1 || !is(told[0], "project", "shop") {
		t.Errorf("project.restored: %+v", told)
	}
	c.hours(8*day, 13*day-time.Hour)
	if *c.status().Warned {
		t.Error("the old warning counts after the restore")
	}
	c.hours(13*day, 15*day-time.Hour)
	c.wantActive("before the second end", tree)
	if begun := len(c.got.named("project.expiring")); begun != 2 {
		t.Errorf("%d warnings began", begun)
	}
	c.sweep(15 * day)
	c.wantTrashed(tree)
}

// A project that is not temporary, and that the user moved, is active again and stays.
func TestProjectTrashRestoreNormal(t *testing.T) {
	c := newClockTest(t, 7, nil)
	changedProject(t, c.ask("keep"))
	tree := c.inTrash()
	if why := c.listed().Trash.Why; why != trashUser {
		t.Errorf("why is %q", why)
	}
	changedProject(t, c.ask("restore"))
	c.sweep(60 * day)
	c.wantActive("much later", tree)
}

// A restore that cannot work changes nothing, and works when the cause is gone.
func TestProjectTrashRestoreRefused(t *testing.T) {
	for name, test := range map[string]struct {
		set    func(*clockTest) (undo func())
		status int
		code   string
	}{
		"the name is taken": {func(c *clockTest) func() {
			c.folder("shop")
			return func() { must(c.T, os.Remove(c.box())) }
		}, 409, "folder_taken"},
		"the box is gone": {func(c *clockTest) func() {
			box := c.trashed()
			must(c.T, os.Rename(box, c.under("away")))
			return func() { must(c.T, os.Rename(c.under("away"), box)) }
		}, 409, "folder_replaced"},
		"the box was replaced": {func(c *clockTest) func() {
			box := c.trashed()
			must(c.T, os.Rename(box, c.under("away")))
			copied(c.T, c.under("away"), box)
			return func() { must(c.T, errors.Join(os.RemoveAll(box), os.Rename(c.under("away"), box))) }
		}, 409, "folder_replaced"},
		"the trash is gone": {func(c *clockTest) func() {
			must(c.T, os.Rename(c.under(trashFolder), c.under("away")))
			return func() { must(c.T, os.Rename(c.under("away"), c.under(trashFolder))) }
		}, 409, "folder_replaced"},
		"the mark is gone": {func(c *clockTest) func() {
			must(c.T, os.Rename(c.under(projectsMark), c.under("away")))
			return func() { must(c.T, os.Rename(c.under("away"), c.under(projectsMark))) }
		}, 503, "root_unavailable"},
		"the gate is closed": {func(c *clockTest) func() {
			c.engine(func(e *engine) { e.mode = "run-now" })()
			return c.engine(func(e *engine) { e.mode = "serve" })
		}, 503, "projects_unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, 7, nil)
			tree := c.inTrash()
			undo := test.set(c)
			before, file := exactTree(t, c.under()), projectsFile(t, c.s)
			response := c.ask("restore")
			wantProjectsCode(t, response, test.status, test.code)
			if strings.Contains(response.Body.String(), `"retryable":true`) != (test.code == "projects_unavailable") {
				t.Errorf("the answer: %s", response.Body)
			}
			if !maps.Equal(before, exactTree(t, c.under())) || projectsFile(t, c.s) != file || len(c.got.named("project.restored")) != 0 {
				t.Error("a restore that was refused changed something")
			}
			undo()
			changedProject(t, c.ask("restore"))
			c.wantActive("after the restore", tree)
		})
	}
}

// What happens between the save and the rename of a restore.
func TestProjectTrashRestoreFails(t *testing.T) {
	for name, test := range map[string]struct {
		do     func(*clockTest)
		status int
		code   string
	}{
		"the name is taken": {func(c *clockTest) { c.folder("shop") }, 409, "folder_taken"},
		"the box went away": {func(c *clockTest) { must(c.T, os.Rename(c.trashed(), c.under("away"))) }, 409, "folder_replaced"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, 7, nil)
			c.inTrash()
			atTrashStep(t, "restoring", func() {
				if p := savedProject(t, c.s, "shop"); p.State != projectStateTrashed || !p.Trash.Restoring {
					t.Errorf("before the rename the file has %s and %+v", p.State, p.Trash)
				}
				test.do(c)
			})
			wantProjectsCode(t, c.ask("restore"), test.status, test.code)
			if p := savedProject(t, c.s, "shop"); p.State != projectStateTrashed || p.Trash.Restoring {
				t.Errorf("the project is %s with %+v", p.State, p.Trash)
			}
		})
	}
	t.Run("the gate closes", func(t *testing.T) {
		c := newClockTest(t, 7, nil)
		tree := c.inTrash()
		atTrashStep(t, "returned", c.engine(func(e *engine) { e.mode = "run-now" }))
		response := c.ask("restore")
		if wantProjectsCode(t, response, 503, "root_unavailable"); !strings.Contains(response.Body.String(), `"retryable":true`) || !strings.Contains(response.Body.String(), "within the hour") {
			t.Errorf("the answer: %s", response.Body)
		}
		c.sweep(time.Hour)
		if p := c.listed(); !p.Trash.Restoring || len(c.got.named("project.restored")) != 0 {
			t.Errorf("behind a closed gate the project is %+v", p.Trash)
		}
		trashStep = func(string) {}
		c.engine(func(e *engine) { e.mode = "serve" })()
		c.sweep(2 * time.Hour)
		c.wantActive("after the next sweep", tree)
		if len(c.got.named("project.restored")) != 1 || !c.listed().Edited.Equal(c.now) {
			t.Errorf("the project is %+v, the events %v", c.listed(), eventNames(c.got.all()))
		}
	})
}

// The answer to a DELETE with files trash, and the list of the trash.
func TestProjectTrashDelete(t *testing.T) {
	c := newClockTest(t, 7, nil)
	changedProject(t, c.ask("keep")) // it need not be temporary
	addEmptyProject(t, c.e, "docs")
	tree, tag, token := boxTree(t, c.box()), projectTag(c.listed()), c.listed().Box.Token
	response := c.toTrash()
	var list projectsAnswer
	must(t, json.Unmarshal(response.Body.Bytes(), &list))
	if response.Code != 200 || len(list.Items) != 1 || list.Items[0].ID != "docs" || response.Header().Get("ETag") != projectsList(t, c.e).ETag {
		t.Fatalf("the answer: %d %s", response.Code, response.Body)
	}
	c.wantTrashed(tree)
	status := c.trashStatus()
	if status.Folder != "unchecked" || *status.Bytes != 3 || !status.TrashedAt.Equal(clockStart) || !status.DeleteAt.Equal(clockStart.Add(3*day)) || len(status.Held) != 0 || status.Warned != nil {
		t.Errorf("the status: %+v", status)
	}
	if went := c.got.named("project.trashed"); len(went) != 1 || !is(went[0], "why", "user") || len(c.got.named("project.removed")) != 0 {
		t.Errorf("the events: %+v", c.got.all())
	}
	said := response.Body.String() + fmt.Sprint(c.got.all())
	for _, target := range []string{"/api/projects?state=trashed", "/api/projects/shop", "/api/projects"} {
		said += send(c.e, "GET", target, "", nil).Body.String()
	}
	print := c.listed().Trash.Print
	said += c.toTrash().Body.String() + c.ask("restore").Body.String()
	if strings.Contains(said, token) || print == "" || strings.Contains(said, print) || strings.Contains(said, `"trash":`) {
		t.Errorf("a token, a print or the key trash is in %s", said)
	}
	// A project in the trash can be forgotten, and its folder stays there.
	c.inTrash()
	trash := c.listed().Trash
	if response = send(c.e, "DELETE", "/api/projects/shop", "{}", ifMatch(projectTag(c.listed()))); response.Code != 200 {
		t.Fatalf("remove: %d %s", response.Code, response.Body)
	}
	if p := c.listed(); p.State != projectStateRemoved || !sameJSON(t, p.Trash, trash) || !maps.Equal(tree, boxTree(t, c.under(trashFolder, trash.Name))) {
		t.Errorf("the project is %s with %+v", p.State, p.Trash)
	}
	wantProjectsCode(t, send(c.e, "POST", "/api/projects/shop/restore", "{}", ifMatch(tag)), 404, "not_found")
}

// Every reason has its code and a sentence, and nothing moves.
func TestProjectTrashDeleteRefused(t *testing.T) {
	for name, test := range map[string]struct {
		set    func(*clockTest)
		status int
		code   string
		says   string
	}{
		"a prompt of the chain": {func(c *clockTest) { queuedOne(c.T, c.e, "cart.md", inShop, `"new_chain":true`) }, 409, "project_in_use", "cart.md"},
		"a schedule, and git":   {func(c *clockTest) { c.schedule(false, inShop); c.folder("shop", "work", ".git") }, 409, "project_in_use", "there was a git repository"},
		"the gate is closed":    {func(c *clockTest) { c.engine(func(e *engine) { e.mode = "run-now" })() }, 503, "projects_unavailable", "moves no folder now"},
		"the service stops":     {(*clockTest).stops, 503, "projects_unavailable", "moves no folder now"},
		"another mark":          {func(c *clockTest) { write(c.T, c.under(projectsMark), strings.Repeat("a", 32)+"\n") }, 503, "root_unavailable", "its own projects folder"},
		"the box was replaced":  {func(c *clockTest) { replaceFolder(c.T, c.under("shop", "work")) }, 409, "folder_replaced", "not the one that NightAgent made"},
		"git":                   {func(c *clockTest) { c.folder("shop", "work", ".git") }, 409, "unsaved_work", "git repository"},
		"a download":            {func(c *clockTest) { c.works() }, 409, "not_ready", "a download"},
		"a mount":               {func(c *clockTest) { c.mounts(c.box()) }, 409, "not_ready", "mounted"},
		"the trash is a file":   {func(c *clockTest) { write(c.T, c.under(trashFolder), "mine") }, 409, "not_ready", "could not be moved"},
		"another machine":       {func(c *clockTest) { c.entry(func(p *project) { p.Machine = "nas" }) }, 409, "not_managed", "keep"},
		"not managed":           {func(c *clockTest) { c.entry(func(p *project) { p.Managed = false }) }, 409, "not_managed", "keep"},
		"a failed create":       {func(c *clockTest) { c.entry(func(p *project) { p.State = projectFailed }) }, 409, "not_ready", "active"},
		"a file changed": {func(c *clockTest) {
			atTrashStep(c.T, "trashing", func() { write(c.T, c.under("shop", "work", "old.txt"), "new") })
		}, 409, "folder_changed", "not the same after its move"},
		"an edit after the check": {func(c *clockTest) {
			atTrashStep(c.T, "checked", func() { c.put(map[string]any{"description": "More"}) })
		}, 412, "revision_changed", "changed since"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClockTest(t, 7, nil)
			test.set(c)
			state := c.listed().State
			response := c.toTrash()
			wantProjectsCode(t, response, test.status, test.code)
			if !strings.Contains(response.Body.String(), test.says) || strings.Contains(response.Body.String(), c.listed().Box.Token) {
				t.Errorf("the answer: %s", response.Body)
			}
			if p := c.listed(); p.State != state || p.Trash != nil || len(c.got.named("project.trashed")) != 0 {
				t.Errorf("the project is %s with %+v", p.State, p.Trash)
			}
			if _, err := os.Stat(c.under("shop", "work")); err != nil {
				t.Errorf("the folder: %v", err)
			}
		})
	}
	t.Run("pending", func(t *testing.T) {
		c := newClockTest(t, 7, nil)
		tree := boxTree(t, c.box())
		atTrashStep(t, "looked", c.engine(func(e *engine) { e.mode = "run-now" }))
		response := c.toTrash()
		if wantProjectsCode(t, response, 503, "root_unavailable"); !strings.Contains(response.Body.String(), `"retryable":true`) || !strings.Contains(response.Body.String(), "after a restart") {
			t.Errorf("the answer: %s", response.Body)
		}
		trashStep = func(string) {}
		c.engine(func(e *engine) { e.mode = "serve" })()
		c.sweep(time.Hour)
		c.wantTrashed(tree)
	})
	t.Run("without a tag", func(t *testing.T) {
		c := newClockTest(t, 7, nil)
		wantProjectsCode(t, send(c.e, "DELETE", "/api/projects/shop", `{"files":"trash"}`, nil), 428, "precondition_required")
		wantProjectsCode(t, send(c.e, "DELETE", "/api/projects/shop", `{"files":"trash"}`, ifMatch(`"0123456789"`)), 412, "revision_changed")
		wantProjectsCode(t, send(c.e, "DELETE", "/api/projects/nothing", `{"files":"trash"}`, ifMatch(`"0123456789"`)), 404, "not_found")
	})
}
