package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

var lastRunClock = time.Date(2026, 12, 31, 23, 0, 0, 900, time.FixedZone("", 2*60*60))

// minuteClock makes projectNow a minute later at each look at it. It comes
// before the engine, so that no worker reads the clock when it goes back.
func minuteClock(t *testing.T) {
	t.Helper()
	previous := projectNow
	t.Cleanup(func() { projectNow = previous })
	var looks syncatomic.Int64
	projectNow = func() time.Time { return lastRunClock.Add(time.Duration(looks.Add(1)) * time.Minute) }
}

// failingProjectSaves makes every save after the first good ones fail. It comes
// before the engine too.
func failingProjectSaves(t *testing.T, good int64) {
	t.Helper()
	previous := writeProjects
	t.Cleanup(func() { writeProjects = previous })
	var saves syncatomic.Int64
	writeProjects = func(s *settings, disk projectsDisk) error {
		if saves.Add(1) > good {
			return errors.New("disk full")
		}
		return previous(s, disk)
	}
}

func jsonFile(t *testing.T, path string, value any) {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	must(t, json.Unmarshal(b, value))
}

// lastRunIn is last_run_at of the first project of a projects.json, as it is
// written, or "".
func lastRunIn(t *testing.T, path string) string {
	t.Helper()
	var file struct {
		Projects []struct {
			LastRunAt string `json:"last_run_at"`
		} `json:"projects"`
	}
	jsonFile(t, path, &file)
	return file.Projects[0].LastRunAt
}

// last_run_at is on the disk before the harness starts, and moves on when the
// attempt ends. It is no edit of the project, so the tag stays.
func TestProjectLastRunSaved(t *testing.T) {
	minuteClock(t)
	s, seen := seeingSettings(t, nil)
	storedProjects(t, s, shopAt(projectFolderIn(t, s, "shop")))
	prompts(t, s, map[string]string{"1a-work.md": promptWith("project: shop", "Work")})
	e := engineFor(t, s)
	t.Cleanup(e.close)
	before := projectTagOf(t, e, "shop")
	finish(t, e, startTest(t, e), ended)
	const began, over = "2026-12-31T21:01:00Z", "2026-12-31T21:02:00Z"
	if got := lastRunIn(t, filepath.Join(seen, "1-projects.json")); got != began {
		t.Errorf("when the harness started, last_run_at was %q, want %s", got, began)
	}
	if got := lastRunIn(t, projectsPath(s)); got != over {
		t.Errorf("after the attempt last_run_at is %q, want %s", got, over)
	}
	if after := projectTagOf(t, e, "shop"); after != before {
		t.Errorf("the tag changed from %s to %s", before, after)
	}
	if body := send(e, "GET", "/api/projects/shop", "", nil).Body.String(); !strings.Contains(strings.ReplaceAll(body, " ", ""), `"last_run_at":"`+over+`"`) {
		t.Errorf("the API says %s", body)
	}
	if got := lastRunIn(t, projectsPath(restarted(t, e, s).s)); got != over {
		t.Errorf("after the restart last_run_at is %q, want %s", got, over)
	}
}

// Only NightAgent sets last_run_at.
func TestProjectLastRunNotFromClients(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "shop")
	set := map[string]any{"last_run_at": "2026-12-31T21:01:00Z"}
	if response := send(e, "POST", "/api/projects", projectBodyWith("shop", "Shop", folder, set), nil); response.Code < 400 {
		t.Errorf("an add with last_run_at: %d %s", response.Code, response.Body)
	}
	addTestProject(t, e, "shop", "Shop", folder)
	if response := putProject(t, e, "shop", changeBody("Shop", folder, set)); response.Code < 400 {
		t.Errorf("a change with last_run_at: %d %s", response.Code, response.Body)
	}
	if body := send(e, "GET", "/api/projects/shop", "", nil).Body.String(); strings.Contains(body, "last_run_at") {
		t.Errorf("a project without a run has last_run_at: %s", body)
	}
}

// Changes of the project and starts at the same time keep each other.
func TestProjectLastRunBesideChange(t *testing.T) {
	p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			in := p.in
			if _, err := p.e.attemptWorkdir(context.Background(), p.s, p.j, &in, in.options); err != nil {
				t.Error(err)
			}
		})
	}
	for _, name := range []string{"Shop 2", "Shop 3", "Shop 4"} {
		if response := putProject(t, p.e, "shop", changeBody(name, p.folder, nil)); response.Code != 200 {
			t.Errorf("PUT: %d %s", response.Code, response.Body)
		}
	}
	all.Wait()
	disk, err := readProjects(p.s)
	must(t, err)
	if got := disk.Projects[0]; got.Name != "Shop 4" || got.LastRunAt == nil {
		t.Errorf("the project: %+v", got)
	}
	if response := putProject(t, p.e, "shop", changeBody("Shop 5", p.folder, nil)); response.Code != 200 || !strings.Contains(response.Body.String(), "last_run_at") {
		t.Errorf("a change dropped last_run_at: %d %s", response.Code, response.Body)
	}
}

func TestProjectLastRunUnavailable(t *testing.T) {
	p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
	must(t, os.Remove(p.folder))
	if o := p.attempt(t.Context()); o.err == nil || !o.final {
		t.Fatalf("the attempt: %+v", o)
	}
	if got := lastRunIn(t, projectsPath(p.s)); got != "" {
		t.Errorf("last_run_at is %s after an attempt that could not use the project", got)
	}
}

// A start that cannot be saved ends the step as a list that cannot be read does.
func TestProjectLastRunStartNotSaved(t *testing.T) {
	s := placeSettings(t, nil)
	storedProjects(t, s, shopAt(projectFolderIn(t, s, "shop")))
	failingProjectSaves(t, 0)
	got := captureEvents(t)
	failsUnavailable(t, s, "", "list_unreadable", "could not save the projects")
	if failed := got.named("project.save_failed"); len(failed) != 1 || !is(failed[0], "action", "run") {
		t.Errorf("project.save_failed: %+v", failed)
	}
}

// An end that cannot be saved changes nothing for the step.
func TestProjectLastRunEndNotSaved(t *testing.T) {
	s := placeSettings(t, nil)
	storedProjects(t, s, shopAt(projectFolderIn(t, s, "shop")))
	failingProjectSaves(t, 1)
	got := captureEvents(t)
	e, id := startNight(t, s, map[string]string{"1a-work.md": promptWith("project: shop", "Work")})
	if p := finish(t, e, id, ended).Steps[0]; p.Status != "done" || p.Attempts != 1 || p.Project == nil || p.Project.Problem != "" {
		t.Errorf("the step: %+v", p)
	}
	if failed := got.named("project.save_failed"); len(failed) != 1 || !is(failed[0], "action", "run") {
		t.Errorf("project.save_failed: %+v", failed)
	}
}

// A project that changes between the look and the save is looked up again.
func TestProjectLastRunLookedUpAgain(t *testing.T) {
	t.Run("another folder", func(t *testing.T) {
		p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
		moved, looks := projectFolderIn(t, p.s, "moved"), 0
		onProjectLook(t, func(look int) {
			if looks = look; look == 1 {
				p.setProjects(shopAt(moved))
			}
		})
		harnessGiven(t, p.attempt(t.Context()))
		if got := workedIn(t); len(got) != 1 || got[0] != moved || looks != 2 {
			t.Errorf("the harness worked in %v after %d looks, want %s after 2", got, looks, moved)
		}
		if pin := p.step().Project; pin == nil || pin.Path != moved {
			t.Errorf("the pin is %+v", pin)
		}
	})
	t.Run("removed", func(t *testing.T) {
		got := captureEvents(t)
		p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
		gone := shopAt(p.folder)
		gone.State = projectStateRemoved
		onProjectLook(t, func(int) { p.setProjects(gone) })
		if o := p.attempt(t.Context()); o.err == nil || !o.final || o.started {
			t.Errorf("the attempt: %+v", o)
		}
		if found := got.named("project.unavailable"); len(found) != 1 || !is(found[0], "why", "removed") {
			t.Errorf("project.unavailable: %+v", found)
		}
		if got := lastRunIn(t, projectsPath(p.s)); got != "" {
			t.Errorf("last_run_at of a removed project is %s", got)
		}
	})
	t.Run("changing until the cancel", func(t *testing.T) {
		p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
		folders := []string{p.folder, projectFolderIn(t, p.s, "moved")}
		ctx, cancel := context.WithCancel(t.Context())
		onProjectLook(t, func(look int) {
			if p.setProjects(shopAt(folders[look%2])); look == 5 {
				cancel()
			}
		})
		if o := inTime(t, func() outcome { return p.attempt(ctx) }); !errors.Is(o.err, context.Canceled) || o.started {
			t.Errorf("the attempt: started %t, %v", o.started, o.err)
		}
	})
}

// An entry that was removed while the harness worked is left as it is.
func TestProjectLastRunEndOfRemoved(t *testing.T) {
	minuteClock(t)
	p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
	if _, err := p.e.attemptWorkdir(t.Context(), p.s, p.j, &p.in, p.in.options); err != nil {
		t.Fatal(err)
	}
	began := lastRunIn(t, projectsPath(p.s))
	locked(p.e, p.j.run, func(r *run) { r.Finished = time.Now() }) // an unfinished run would keep the project
	if response := deleteProject(t, p.e, "shop", "{}"); response.Code != 200 {
		t.Fatalf("remove: %d %s", response.Code, response.Body)
	}
	p.e.projectRan(p.in.options)
	if got := lastRunIn(t, projectsPath(p.s)); began == "" || got != began {
		t.Errorf("last_run_at of a removed project went from %q to %q", began, got)
	}
}
