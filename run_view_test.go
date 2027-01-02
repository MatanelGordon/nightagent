package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestRunViewWaitsForLane: every answer about runs says which step waits only
// for a lane, and the saved run never does.
func TestRunViewWaitsForLane(t *testing.T) {
	e, _ := chainEngine(t, func(c config) {
		c["chains"]["max_parallel_chains"], c["schedule"]["stop_after"] = 1, ""
	})
	e.mu.Lock()
	withQueue(t, e, fanPrompts()...)
	e.mu.Unlock()
	r := startQueuedNight(t, e)
	e.mu.Lock()
	transition(r, r.getStep("root.md"), change{state: "done"}, r.Started)
	transition(r, r.getStep("left.md"), change{state: "running"}, r.Started)
	e.workers[job{r.ID, "left.md"}] = func() {}
	must(t, e.persist(r))
	e.mu.Unlock()

	waiting := func(run any) string {
		var names []string
		steps := run.(map[string]any)["steps"].([]any)
		for _, item := range steps {
			step := item.(map[string]any)
			if waits, given := step["waits_for"]; given {
				names = append(names, step["name"].(string)+"="+waits.(string)+"/"+step["status"].(string))
			}
		}
		if len(steps) != 4 || run.(map[string]any)["id"] != r.ID {
			t.Errorf("the run is not whole: %v", run)
		}
		return strings.Join(names, " ")
	}
	get := func(path string) map[string]any {
		return queueWant(t, queueCall(t, e, http.MethodGet, path, ""), http.StatusOK, "")
	}
	for path, run := range map[string]any{
		"/api/runs/{id}": get("/api/runs/" + r.ID),
		"/api/runs":      get("/api/runs")["items"].([]any)[0],
		"/api/status":    get("/api/status")["runs"].([]any)[0],
	} {
		if got := waiting(run); got != "right.md=lane/queued" {
			t.Errorf("GET %s: %q", path, got)
		}
	}
	if steps := followedSteps(t, e); steps != "left.md:join.md, right.md:join.md (lane), join.md:" {
		t.Errorf("GET /api/queue: %s", steps)
	}
	e.mu.Lock()
	r.Paused = true
	must(t, e.persist(r))
	e.mu.Unlock()
	if got := waiting(get("/api/runs/" + r.ID)); got != "" {
		t.Errorf("while it is paused: %q", got)
	}
	saved, err := os.ReadFile(e.statePath(r.ID))
	must(t, err)
	if strings.Contains(string(saved), "waits_for") {
		t.Errorf("run.json: %s", saved)
	}
}

// TestRunViewWaitsForProject: every answer about runs says which step waits for
// its project and which one has it. The saved run says neither, and a paused
// run says nothing.
func TestRunViewWaitsForProject(t *testing.T) {
	e, _ := chainEngine(t, func(c config) { c["schedule"]["stop_after"] = "" })
	items := fanPrompts()
	items[1] = queuedPrompt(2, "left.md", "a", "upload", "", promptWith("project: cart", "Left"), fanID("1"))
	items[2] = queuedPrompt(3, "right.md", "b", "upload", "", promptWith("project: shop", "Right"), fanID("1"))
	e.mu.Lock()
	e.projects.Projects = []project{newProject("shop", "Web shop", "/srv/shop", time.Now()), newProject("cart", "Cart", "/srv/shop/cart", time.Now())}
	withQueue(t, e, items...)
	e.mu.Unlock()
	r := startQueuedNight(t, e)
	e.mu.Lock()
	transition(r, r.getStep("root.md"), change{state: "done"}, r.Started)
	transition(r, r.getStep("left.md"), change{state: "running"}, r.Started)
	e.workers[job{r.ID, "left.md"}] = func() {}
	must(t, e.persist(r))
	e.mu.Unlock()

	get := func(path string) map[string]any {
		return queueWant(t, queueCall(t, e, http.MethodGet, path, ""), http.StatusOK, "")
	}
	check := func(when, want string) {
		t.Helper()
		for path, view := range map[string]any{
			"/api/runs/{id}": get("/api/runs/" + r.ID),
			"/api/runs":      get("/api/runs")["items"].([]any)[0],
			"/api/status":    get("/api/status")["runs"].([]any)[0],
			"/api/queue":     get("/api/queue"),
		} {
			var said []string
			for _, item := range view.(map[string]any)["steps"].([]any) {
				step := item.(map[string]any)
				if step["waits_for"] != nil || step["behind"] != nil {
					said = append(said, fmt.Sprint(step["waits_for"], " ", step["behind"]))
				}
			}
			if got := strings.Join(said, ", "); got != want {
				t.Errorf("%s, GET %s: %q, want %q", when, path, got, want)
			}
		}
	}
	check("while left works", "project map[label:2a project:Cart run:"+r.ID+" step:left.md]")
	if steps := followedSteps(t, e); steps != "left.md:join.md, right.md:join.md (project 2a Cart), join.md:" {
		t.Errorf("GET /api/queue: %s", steps)
	}
	e.mu.Lock()
	r.Paused = true
	must(t, e.persist(r))
	e.mu.Unlock()
	check("while it is paused", "")
	saved, err := os.ReadFile(e.statePath(r.ID))
	must(t, err)
	if strings.Contains(string(saved), "waits_for") || strings.Contains(string(saved), `"behind"`) {
		t.Errorf("run.json: %s", saved)
	}
}

// TestRunViewProject: a step gives its project, whether or not a step of the
// run waits for something.
func TestRunViewProject(t *testing.T) {
	p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
	for name, waits := range map[string]bool{"without waits_for": false, "with waits_for": true} {
		t.Run(name, func(t *testing.T) {
			locked(p.e, p.j.run, func(r *run) {
				r.Steps[0].Status = "running"
				p.e.folderWaits[p.j] = waits
			})
			run := queueWant(t, queueCall(t, p.e, http.MethodGet, "/api/runs/"+p.j.run, ""), http.StatusOK, "")
			step := run["steps"].([]any)[0].(map[string]any)
			if _, given := step["waits_for"]; given != waits {
				t.Fatalf("waits_for is given: %t, want %t", given, waits)
			}
			pin, _ := step["project"].(map[string]any)
			if pin["id"] != "shop" || pin["name"] != "Web shop" || pin["machine"] != "" || pin["path"] != p.folder {
				t.Errorf("the project of the step is %v", step["project"])
			}
		})
	}
}
