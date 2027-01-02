package main

import (
	"net/http"
	"os"
	"strings"
	"testing"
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
