package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

var _ = registerEventLines(
	"project.created info project name kind managed temporary_days? duration_ms",
	"project.create_failed warn project kind stage",
	"project.changed info project changes",
	"project.removed info project name files_kept",
	"project.expiring info project expires_at trash_at bytes files",
	"project.measure_failed warn project why",
	"project.held info project why problem?",
	"project.trashed info project bytes files why delete_at",
	"project.restored info project",
	"project.deleted info project name bytes files why last_activity",
	"project.kept info project was_expiring",
	"project.delete_failed warn project path stage",
	"project.unavailable warn project why path?",
	"project.save_failed error file action",
	"project.state_failed error file",
)

func init() {
	for _, name := range []string{"project.created", "project.create_failed", "project.changed", "project.removed", "project.expiring", "project.measure_failed", "project.held", "project.trashed", "project.restored", "project.deleted", "project.kept", "project.delete_failed", "project.unavailable", "project.save_failed", "project.state_failed"} {
		newerThanNight[name] = true
	}
}

var _ = addEventCases(
	eventCase{event: "project.created", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		addTestProject(t, e, "shop", "Shop", projectFolderIn(t, s, "shop"))
	}},
	eventCase{event: "project.create_failed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		failAtBoxStep(t, "work")
		send(e, "POST", "/api/projects", emptyBody("shop", "Shop", nil), nil)
	}},
	eventCase{event: "project.changed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		folder := projectFolderIn(t, s, "shop")
		addTestProject(t, e, "shop", "Shop", folder)
		putProject(t, e, "shop", changeBody("Shop 2", folder, nil))
	}},
	eventCase{event: "project.removed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		addTestProject(t, e, "shop", "Shop", projectFolderIn(t, s, "shop"))
		deleteProject(t, e, "shop", "{}")
	}},
	eventCase{event: "project.expiring", cause: func(t *testing.T, got *capturedEvents) {
		newClockTest(t, 7, nil).sweep(5 * day)
	}},
	eventCase{event: "project.measure_failed", cause: func(t *testing.T, got *capturedEvents) {
		c := newClockTest(t, 7, nil)
		c.measures(false)
		c.sweep(0)
	}},
	eventCase{event: "project.held", cause: func(t *testing.T, got *capturedEvents) {
		c := newClockTest(t, 7, nil)
		c.folder("shop", "work", ".git")
		datedBox(t, c.box(), clockStart)
		c.over()
	}},
	eventCase{event: "project.trashed", cause: func(t *testing.T, got *capturedEvents) {
		newClockTest(t, 7, nil).over()
	}},
	eventCase{event: "project.restored", cause: func(t *testing.T, got *capturedEvents) {
		c := newClockTest(t, 7, nil)
		c.inTrash()
		c.ask("restore")
	}},
	eventCase{event: "project.deleted", cause: func(t *testing.T, got *capturedEvents) {
		c := newClockTest(t, 7, nil)
		c.inTrash()
		c.hours(0, 3*day)
	}},
	eventCase{event: "project.kept", cause: func(t *testing.T, got *capturedEvents) {
		newClockTest(t, 7, nil).ask("keep")
	}},
	eventCase{event: "project.delete_failed", cause: func(t *testing.T, got *capturedEvents) {
		c := newClockTest(t, 7, nil)
		write(t, c.under(trashFolder), "mine")
		c.over()
	}},
	eventCase{event: "project.unavailable", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1a-work.md": "---\nproject: shop\n---\nWork"})
		finish(t, e, id, ended)
		found := got.named("project.unavailable")
		if len(found) != 1 || found[0].Run != id || found[0].Step != "1a-work.md" || !is(found[0], "project", "shop") || !is(found[0], "why", "unknown") || !lacks(found[0], "path") {
			t.Fatalf("records: %+v", found)
		}
	}},
	eventCase{event: "project.save_failed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		previous := writeProjects
		t.Cleanup(func() { writeProjects = previous })
		writeProjects = func(*settings, projectsDisk) error { return os.ErrPermission }
		send(e, "POST", "/api/projects", projectBody("shop", "Shop", projectFolderIn(t, s, "shop")), nil)
	}},
	eventCase{event: "project.state_failed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		projectsFileOf(t, s, `{"version":2,"projects":[]}`)
		idleEngine(t, s)
	}},
)

// created and removed have their fields, and none of a description, a
// context or a path; a try and a refusal have no event.
func TestProjectEventsCreatedAndRemoved(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	got := captureEvents(t)
	folder := projectFolderIn(t, s, "shop")
	send(e, "POST", "/api/projects", projectBodyWith("try", "Try", folder, map[string]any{"dry_run": true}), nil)
	send(e, "POST", "/api/projects", projectBody("Bad ID", "Bad", folder), nil)
	send(e, "POST", "/api/projects", projectBodyWith("shop", "Shop", folder, map[string]any{"description": "SECRETWORD", "context": "SECRETDIR"}), nil)
	send(e, "POST", "/api/projects", projectBody("shop", "Shop", folder), nil) // refused: the ID is taken
	sendRemoval(t, e, "/api/projects/shop", `{"files":"trash"}`, ifMatch(projectTagOf(t, e, "shop")))
	if created := got.named("project.created"); len(created) != 1 || !is(created[0], "project", "shop") || !is(created[0], "name", "Shop") ||
		!is(created[0], "kind", "folder") || !is(created[0], "managed", false) || created[0].Data["duration_ms"] == nil || created[0].Data["temporary_days"] != nil {
		t.Errorf("project.created: %+v", created)
	}
	if len(got.named("project.removed")) != 0 {
		t.Error("a refused removal has an event")
	}
	deleteProject(t, e, "shop", "{}")
	if removed := got.named("project.removed"); len(removed) != 1 || !is(removed[0], "project", "shop") || !is(removed[0], "name", "Shop") || !is(removed[0], "files_kept", true) {
		t.Errorf("project.removed: %+v", removed)
	}
	for _, r := range append(got.named("project.created"), got.named("project.removed")...) {
		text := r.Message
		for key, v := range r.Data {
			text += " " + key + "=" + fmt.Sprint(v)
		}
		if strings.Contains(text, "SECRET") || strings.Contains(text, folder) {
			t.Errorf("the record has a description, a context or a path: %+v", r)
		}
	}
}

// changed names the properties in a fixed order, and has no value of them.
func TestProjectEventsChanged(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "shop")
	addTestProject(t, e, "shop", "Shop", folder)
	got := captureEvents(t)
	more := map[string]any{"description": "SECRETWORD", "context": "SECRETDIR", "decisions": "loose", "one_at_a_time": false,
		"defaults": map[string]any{"model": "SECRETMODEL"}}
	putProject(t, e, "shop", changeBody("Shop 2", folder, more))
	putProject(t, e, "shop", changeBody("Shop 2", folder, more)) // no change: no event
	changed := got.named("project.changed")
	if len(changed) != 1 || !is(changed[0], "project", "shop") || !is(changed[0], "changes", []string{"name", "description", "context", "decisions", "defaults", "one_at_a_time"}) {
		t.Fatalf("project.changed: %+v", changed)
	}
	text := changed[0].Message
	for key, v := range changed[0].Data {
		text += " " + key + "=" + fmt.Sprint(v)
	}
	if strings.Contains(text, "SECRET") || strings.Contains(text, folder) {
		t.Errorf("the record has a value: %+v", changed[0])
	}
	other := projectFolderIn(t, s, "other")
	got = captureEvents(t)
	putProject(t, e, "shop", changeBody("Shop 2", other, more))
	if c := got.named("project.changed"); len(c) != 1 || !is(c[0], "changes", []string{"path"}) {
		t.Errorf("a path change: %+v", c)
	}
}
