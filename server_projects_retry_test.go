package main

import (
	"errors"
	"maps"
	"os"
	"strings"
	"testing"
	"time"
)

// Only a project that NightAgent could not make can be tried again.
func TestProjectsRetryRefusals(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	addEmptyProject(t, e, "made")
	addTestProject(t, e, "plain", "Plain", projectFolderIn(t, s, "plain"))
	works := failAtBoxStep(t, "work")
	for _, id := range []string{"broken", "busy", "cloned", "gone"} {
		send(e, "POST", "/api/projects", emptyBody(id, id, nil), nil)
	}
	works()
	deleteProject(t, e, "gone", "{}")
	e.mu.Lock()
	for i, p := range e.projects.Projects {
		switch p.ID {
		case "busy":
			e.projects.Projects[i].State = "creating"
		case "cloned":
			e.projects.Projects[i].Origin.Kind = "clone"
		case "plain":
			e.projects.Projects[i].State = "failed"
		}
	}
	e.mu.Unlock()
	before := projectsFile(t, s)
	tag := projectTagOf(t, e, "broken")
	for _, c := range []struct {
		name, id, tag, body string
		status              int
		code                string
	}{
		{"active", "made", projectTagOf(t, e, "made"), "{}", 409, "not_ready"},
		{"an existing folder", "plain", projectTagOf(t, e, "plain"), "{}", 409, "not_ready"},
		{"at work", "busy", projectTagOf(t, e, "busy"), "{}", 409, "not_ready"},
		{"a clone", "cloned", projectTagOf(t, e, "cloned"), "{}", 409, "not_ready"},
		{"removed", "gone", projectTagOf(t, e, "gone"), "{}", 404, "not_found"},
		{"unknown", "nobody", tag, "{}", 404, "not_found"},
		{"a bad ID", "Bad_ID", tag, "{}", 400, "invalid_request"},
		{"no tag", "broken", "", "{}", 428, "precondition_required"},
		{"an old tag", "broken", `"x"`, "{}", 412, "revision_changed"},
		{"a field", "broken", tag, `{"force":true}`, 400, "invalid_request"},
	} {
		t.Run(c.name, func(t *testing.T) {
			change := ifMatch(c.tag)
			if c.tag == "" {
				change = nil
			}
			wantProjectsCode(t, send(e, "POST", "/api/projects/"+c.id+"/retry", c.body, change), c.status, c.code)
		})
	}
	wantProjectsCode(t, sendRemoval(t, e, "/api/projects/busy", "{}", ifMatch(projectTagOf(t, e, "busy"))), 409, "not_ready")
	if projectsFile(t, s) != before {
		t.Error("a refusal changed the file")
	}
	// While the projects folder cannot be used a Retry saves nothing.
	must(t, os.Rename(s.folder("projects"), s.folder("projects")+"-away"))
	wantProjectsCode(t, retryOf(t, e, "broken"), 503, "root_unavailable")
	if projectsFile(t, s) != before {
		t.Error("a Retry without the projects folder changed the file")
	}
	must(t, os.Rename(s.folder("projects")+"-away", s.folder("projects")))
	harness := s.values["harness"]["command"]
	s.values["harness"]["command"] = []string{"nightagent-ssh", "claude"}
	wantFieldRefused(t, retryOf(t, e, "broken"), "from", "nightagent-ssh")
	s.values["harness"]["command"] = harness
	if projectsFile(t, s) != before {
		t.Error("a Retry behind nightagent-ssh changed the file")
	}
	addedProject(t, retryOf(t, e, "broken"), 200)
	wantMade(t, s, "broken")
}

// A failed project can be removed, and nothing on the disk is touched, also not
// a staging folder that could not be cleared.
func TestProjectsRemoveFailed(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	atBoxStep(t, func(stage string) error {
		if stage != "context" {
			return nil
		}
		write(t, s.folder("projects")+"/"+stagingOf(savedProject(t, s, "shop").Box.Token)+"/mine.txt", "mine")
		return os.ErrPermission
	})
	response := send(e, "POST", "/api/projects", emptyBody("shop", "Shop", nil), nil)
	wantProjectsCode(t, response, 503, "create_failed")
	if !strings.Contains(response.Body.String(), stagingOf(savedProject(t, s, "shop").Box.Token)) {
		t.Errorf("the answer does not name the folder that is left: %s", response.Body)
	}
	before := exactTree(t, s.folder("projects"))
	if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
		t.Fatalf("remove: %d %s", response.Code, response.Body)
	}
	servedAgain(t, e, s)
	if p := savedProject(t, s, "shop"); p.State != projectStateRemoved || !maps.Equal(before, exactTree(t, s.folder("projects"))) {
		t.Errorf("after the removal: %+v", p)
	}
}

// Two Retries at once make the project once.
func TestProjectsRetryTogether(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	works := failAtBoxStep(t, "rename")
	send(e, "POST", "/api/projects", emptyBody("shop", "Shop", nil), nil)
	works()
	atBoxStep(t, func(string) error { time.Sleep(5 * time.Millisecond); return nil })
	codes, tag := make(chan int, 2), projectTagOf(t, e, "shop")
	for range 2 {
		go func() { codes <- send(e, "POST", "/api/projects/shop/retry", "{}", ifMatch(tag)).Code }()
	}
	if a, b := <-codes, <-codes; a+b != 200+409 {
		t.Errorf("the answers are %d and %d, want 200 and 409", a, b)
	}
	wantMade(t, s, "shop")
}

// When the save after the box of a Retry fails, the log names the Retry, and the
// next start finishes the project.
func TestProjectsRetrySaveFailure(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	works := failAtBoxStep(t, "work")
	send(e, "POST", "/api/projects", emptyBody("shop", "Shop", nil), nil)
	works()
	got := captureEvents(t)
	previous, saves := writeProjects, 0
	t.Cleanup(func() { writeProjects = previous })
	writeProjects = func(s *settings, disk projectsDisk) error {
		if saves++; saves == 2 {
			return errors.New("disk full")
		}
		return previous(s, disk)
	}
	wantProjectsCode(t, retryOf(t, e, "shop"), 500, "internal_error")
	if failed := got.named("project.save_failed"); len(failed) != 1 || !is(failed[0], "action", "retry") {
		t.Errorf("events: %+v", failed)
	}
	writeProjects = previous
	if p := savedProject(t, s, "shop"); p.State != "creating" {
		t.Errorf("the file has %+v", p)
	}
	servedAgain(t, e, s)
	wantMade(t, s, "shop")
}
