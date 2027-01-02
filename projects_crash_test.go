package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// besideProjects puts what must never change in the projects folder: another
// project with a file, and folders of the user.
func besideProjects(t *testing.T, e *engine, s *settings) {
	t.Helper()
	docs := addEmptyProject(t, e, "docs")
	write(t, filepath.Join(docs.Path, "mine.txt"), "mine")
	for _, name := range []string{".staging-other", "notes"} {
		must(t, os.MkdirAll(filepath.Join(s.folder("projects"), name, "work"), 0750))
	}
}

// besideTree is the projects folder without what belongs to the project shop.
// The time of the folder itself changes with every project.
func besideTree(t *testing.T, s *settings) map[string]string {
	t.Helper()
	tree, root := exactTree(t, s.folder("projects")), s.folder("projects")
	maps.DeleteFunc(tree, func(name, _ string) bool {
		first, _, _ := strings.Cut(strings.TrimPrefix(name, root+"/"), "/")
		return name == root || first == "shop" || strings.HasPrefix(first, ".staging-") && first != ".staging-other"
	})
	return tree
}

// A stop at every point of a create or of a Retry, and then a start of the
// service: the project is active with a whole box, or failed without a trace,
// and Retry makes it then.
func TestProjectCrash(t *testing.T) {
	for _, c := range []struct {
		name          string
		beside, retry bool
	}{{name: "the first project ever"}, {name: "beside others", beside: true}, {name: "a Retry", beside: true, retry: true}} {
		t.Run(c.name, func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			if c.beside {
				besideProjects(t, e, s)
			}
			if c.retry {
				works := failAtBoxStep(t, "work")
				wantProjectsCode(t, send(e, "POST", "/api/projects", emptyBody("shop", "Shop", nil), nil), 503, "create_failed")
				works()
			}
			stopped := map[string]*settings{}
			atBoxStep(t, func(stage string) error { stopped[stage] = stoppedCopy(t, s); return nil })
			if c.retry {
				addedProject(t, retryOf(t, e, "shop"), 200)
			} else {
				addEmptyProject(t, e, "shop")
			}
			wantMade(t, s, "shop")
			atBoxStep(t, func(string) error { return nil })
			if len(stopped) != len(boxStages) {
				t.Fatalf("the points were %v, want %v", slices.Collect(maps.Keys(stopped)), boxStages)
			}
			for i, stage := range boxStages {
				t.Run("a stop after "+stage, func(t *testing.T) {
					startAfterStop(t, stopped[stage], stage, i >= slices.Index(boxStages, "rename"), c.retry)
				})
			}
		})
	}
}

// startAfterStop starts the service on what a stop left.
func startAfterStop(t *testing.T, s *settings, stage string, renamed, retry bool) {
	got := captureEvents(t)
	before := besideTree(t, s)
	e := idleEngine(t, s)
	e.finishProjects()
	created, failed := got.named("project.created"), got.named("project.create_failed")
	switch {
	case stage == "mark" && !retry: // nothing was saved
		if items := projectsList(t, e).Items; slices.ContainsFunc(items, func(p projectItem) bool { return p.ID == "shop" }) || len(created)+len(failed) != 0 {
			t.Errorf("the project was not saved, and the list has %+v with %+v and %+v", items, created, failed)
		}
		addEmptyProject(t, e, "shop")
	case renamed:
		if len(created) != 1 || !is(created[0], "project", "shop") || !is(created[0], "managed", true) || len(failed) != 0 {
			t.Errorf("events: %+v and %+v", created, failed)
		}
	default:
		wantNotMade(t, s, "shop")
		want := 1
		if stage == "mark" { // the Retry was not saved, so the project was failed before
			want = 0
		}
		if len(created) != 0 || len(failed) != want || want == 1 && (!is(failed[0], "stage", "start") || !is(failed[0], "project", "shop")) {
			t.Errorf("events: %+v and %+v", created, failed)
		}
		addedProject(t, retryOf(t, e, "shop"), 200)
	}
	wantMade(t, s, "shop")
	if after := besideTree(t, s); stage != "mark" && !maps.Equal(before, after) {
		t.Errorf("the start changed %v to %v", before, after)
	}
	file := projectsFile(t, s)
	e = servedAgain(t, e, s)
	if wantMade(t, s, "shop"); projectsFile(t, s) != file {
		t.Errorf("another start changed the list to %s", projectsFile(t, s))
	}
	for _, item := range projectsList(t, e).Items { // docs is a copy, so it is not the folder that NightAgent made
		if want := map[bool]string{true: "ok", false: "replaced"}[item.ID == "shop"]; item.Status.Folder != want {
			t.Errorf("%s has the status %+v, want %s", item.ID, item.Status, want)
		}
	}
}

// The last points, with the folder that NightAgent really made: before active
// is saved, and after it.
func TestProjectCrashSameFolder(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	var creating string
	atBoxStep(t, func(stage string) error {
		if stage == "check" {
			creating = projectsFile(t, s)
		}
		return nil
	})
	addEmptyProject(t, e, "shop")
	done := wantMade(t, s, "shop")
	after := projectsFile(t, s)
	e = servedAgain(t, e, s)
	if projectsFile(t, s) != after {
		t.Errorf("a start after the end changed the list to %s", projectsFile(t, s))
	}
	e.close()
	if !strings.Contains(creating, `"state": "creating"`) {
		t.Fatalf("the list before the end: %s", creating)
	}
	write(t, projectsPath(s), creating)
	e = idleEngine(t, s)
	e.finishProjects()
	if again := wantMade(t, s, "shop"); *again.Box != *done.Box || again.Path != done.Path {
		t.Errorf("the project is %+v, before it was %+v", again, done)
	}
}

// run-now leaves what the service began as it is, for the next start of the
// service.
func TestProjectCrashRunNow(t *testing.T) {
	s := quietSettings(t, nil)
	var stopped *settings
	atBoxStep(t, func(stage string) error {
		if stage == "token" {
			stopped = stoppedCopy(t, s)
		}
		return nil
	})
	addEmptyProject(t, idleEngine(t, s), "shop")
	file, tree := projectsFile(t, stopped), exactTree(t, stopped.folder("projects"))
	prompts(t, stopped, map[string]string{"1a-work.md": "Work"})
	captureOutput(t, func() { must(t, runNow(context.Background(), stopped)) })
	if projectsFile(t, stopped) != file || !maps.Equal(exactTree(t, stopped.folder("projects")), tree) {
		t.Errorf("run-now changed the list to %s, or the folder to %v", projectsFile(t, stopped), exactTree(t, stopped.folder("projects")))
	}
}

// served runs the service until do ends. do gets the address.
func served(t *testing.T, s *settings, do func(address string)) {
	t.Helper()
	addresses, done := make(chan string, 1), make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		done <- serve(ctx, s, func(network, _ string) (net.Listener, error) {
			listener, err := net.Listen(network, "127.0.0.1:0")
			if err == nil {
				addresses <- listener.Addr().String()
			}
			return listener, err
		})
	}()
	do(<-addresses)
	cancel()
	select {
	case err := <-done:
		must(t, err)
	case <-time.After(20 * time.Second):
		t.Fatal("the service did not end")
	}
}

// The service finishes the project before any step begins, so a step that
// waited for it does not fail.
func TestProjectCrashServe(t *testing.T) {
	s := placeSettings(t, nil)
	e := idleEngine(t, s)
	var creating string
	atBoxStep(t, func(stage string) error { creating = projectsFile(t, s); return nil })
	made := addEmptyProject(t, e, "shop")
	raw := promptWith("project: shop", "Work")
	_, options, _ := parseMarkdown([]byte(raw))
	r, err := e.createRun(time.Now(), []prompt{{Name: "1a-work.md", Chain: "a", Raw: []byte(raw), Options: options}}, nil, nil, "manual")
	must(t, err)
	e.close()
	write(t, projectsPath(s), creating)
	served(t, s, func(address string) {
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			b, err := os.ReadFile(e.statePath(r.ID))
			must(t, err)
			var now run
			must(t, json.Unmarshal(b, &now))
			if !now.Finished.IsZero() {
				if now.Steps[0].Status != "done" {
					t.Errorf("the step: %+v", now.Steps[0])
				}
				break
			}
		}
		response, err := http.Get("http://" + address + "/api/projects")
		must(t, err)
		defer func() { _ = response.Body.Close() }()
		var answer projectsAnswer
		must(t, json.NewDecoder(response.Body).Decode(&answer))
		if len(answer.Items) != 1 || answer.Items[0].State != projectActive || answer.Items[0].Status.Folder != "ok" {
			t.Errorf("the list: %+v", answer.Items)
		}
	})
	if got := workedIn(t); !slices.Equal(got, []string{made.Path}) {
		t.Errorf("the harness worked in %v, want %s", got, made.Path)
	}
}

// Without the projects folder nothing is made or removed, and the service still
// starts. Without an unfinished project nothing on the disk is looked at.
func TestProjectStartWithoutRoot(t *testing.T) {
	stopAt := func(t *testing.T, at string) *settings {
		s := quietSettings(t, nil)
		var stopped *settings
		atBoxStep(t, func(stage string) error {
			if stage == at {
				stopped = stoppedCopy(t, s)
			}
			return nil
		})
		addEmptyProject(t, idleEngine(t, s), "shop")
		atBoxStep(t, func(string) error { return nil })
		return stopped
	}
	for name, change := range map[string]func(t *testing.T, folder string){
		"the folder is gone": func(t *testing.T, folder string) { must(t, os.Rename(folder, folder+"-away")) },
		"the mark is gone":   func(t *testing.T, folder string) { must(t, os.Remove(filepath.Join(folder, projectsMark))) },
		"another mark": func(t *testing.T, folder string) {
			write(t, filepath.Join(folder, projectsMark), testRootID+"\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := stopAt(t, "token")
			change(t, s.folder("projects"))
			mine := func() map[string]string {
				tree := exactTree(t, s.path("share"))
				maps.DeleteFunc(tree, func(name, _ string) bool { return !strings.HasPrefix(name, s.folder("projects")) })
				return tree
			}
			before := mine()
			got := captureEvents(t)
			e := idleEngine(t, s)
			e.finishProjects()
			if p := savedProject(t, s, "shop"); p.State != "failed" {
				t.Errorf("the project is %+v", p)
			}
			if failed := got.named("project.create_failed"); len(failed) != 1 || !is(failed[0], "stage", "start") {
				t.Errorf("events: %+v", failed)
			}
			if after := mine(); !maps.Equal(before, after) {
				t.Errorf("the start changed %v to %v", before, after)
			}
			file, count := projectsFile(t, s), len(got.all())
			e.finishProjects()
			if projectsFile(t, s) != file || len(got.all()) != count {
				t.Error("a project that stays failed was saved or logged again")
			}
		})
	}
	t.Run("no answer", func(t *testing.T) {
		s := stopAt(t, "sync")
		shortBoxTime(t, 50*time.Millisecond)
		release, blocked := make(chan struct{}), make(chan struct{})
		go func() {
			_ = folderWork.answer(context.Background(), boxKey(s, "shop"), func() error { close(blocked); <-release; return nil })
		}()
		<-blocked
		e := idleEngine(t, s)
		e.finishProjects()
		if p := savedProject(t, s, "shop"); p.State != "failed" {
			t.Errorf("the project is %+v", p)
		}
		close(release)
		boxFree(t, s, "shop")
		shortBoxTime(t, 10*time.Second)
		servedAgain(t, e, s)
		wantMade(t, s, "shop") // the box is whole, so the next start takes it
	})
	t.Run("a late look", func(t *testing.T) {
		s := stopAt(t, "sync")
		shortBoxTime(t, 50*time.Millisecond)
		release := make(chan struct{})
		atBoxStep(t, func(stage string) error {
			if stage == "start" {
				<-release
			}
			return nil
		})
		e := idleEngine(t, s)
		e.finishProjects() // the race detector sees what the look shares with the rest
		if p := savedProject(t, s, "shop"); p.State != "failed" {
			t.Errorf("the project is %+v", p)
		}
		close(release)
		boxFree(t, s, "shop")
		shortBoxTime(t, 10*time.Second)
		servedAgain(t, e, s)
		wantMade(t, s, "shop")
	})
	t.Run("a fault", func(t *testing.T) {
		s := stopAt(t, "sync")
		e := idleEngine(t, s)
		e.projectsFault = fmt.Errorf("damaged")
		file := projectsFile(t, s)
		e.finishProjects()
		if projectsFile(t, s) != file {
			t.Error("the list changed beside a fault")
		}
	})
	t.Run("nothing to finish", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		addEmptyProject(t, e, "shop")
		folder := projectFolderIn(t, s, "plain")
		plain, clone := newProject("plain", "Plain", folder, time.Now()), newProject("clone", "Clone", folder, time.Now())
		plain.State, clone.State, clone.Managed, clone.Origin.Kind = "creating", "creating", true, "clone"
		e.projects.Projects = append(e.projects.Projects, plain, clone)
		must(t, os.RemoveAll(s.folder("projects")))
		before := projectsFile(t, s)
		e.finishProjects()
		if projectsFile(t, s) != before || e.projectsFault != nil {
			t.Error("the list was saved")
		}
	})
}
