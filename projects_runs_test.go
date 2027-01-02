package main

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func runsPages(t *testing.T, e *engine, id string) func(string) (int, map[string]any) {
	return func(query string) (int, map[string]any) {
		response, list := historyCall(t, e, "GET", "/api/projects/"+id+"/runs"+query, "")
		return response.Code, list
	}
}

func TestProjectRuns(t *testing.T) {
	t.Run("order and paging", func(t *testing.T) {
		s, e := historyShop(t)
		a, b, c := threeRuns(t, s, e)
		opens := countArchiveOpens(t)
		want := []string{c + "/1a-e.md", b + "/1b-d.md", a + "/1a-a.md"}
		for _, limit := range []string{"1", "2", "100"} {
			wantStepNames(t, "limit "+limit, followPages(t, runsPages(t, e, "shop"), "?limit="+limit), want...)
		}
		items := followPages(t, runsPages(t, e, "shop"), "")
		wantStepNames(t, "no limit", items, want...)
		first := items[0]
		for _, key := range []string{"run", "step", "chain", "trigger", "schedule", "status", "attempts", "started", "finished", "run_finished", "report", "page", "links", "project"} {
			if _, has := first[key]; !has {
				t.Errorf("an item has no %s: %v", key, first)
			}
		}
		for _, key := range []string{"prompt", "bytes", "title", "removes_at", "content"} {
			if _, has := first[key]; has {
				t.Errorf("an item has %s: %v", key, first)
			}
		}
		if project := first["project"].(map[string]any); project["id"] != "shop" || project["name"] != "Web shop" {
			t.Errorf("the project of an item: %v", project)
		}
		if opens.Load() != 0 {
			t.Errorf("%d copies were opened", opens.Load())
		}
	})
	t.Run("a removed project", func(t *testing.T) {
		s, e := historyShop(t)
		a, b, c := threeRuns(t, s, e)
		if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
			t.Fatalf("remove: %d %s", response.Code, response.Body)
		}
		wantStepNames(t, "after the removal", followPages(t, runsPages(t, e, "shop"), "?limit=2"), c+"/1a-e.md", b+"/1b-d.md", a+"/1a-a.md")
	})
	t.Run("runs whose copies were removed", func(t *testing.T) {
		s, e := historyShop(t)
		a, b, c := threeRuns(t, s, e)
		locked(e, a, func(r *run) { r.Archive = &outputState{State: "removed", At: time.Now(), KeepDays: 7} })
		opens := countArchiveOpens(t)
		wantStepNames(t, "the project", followPages(t, runsPages(t, e, "shop"), ""), c+"/1a-e.md", b+"/1b-d.md", a+"/1a-a.md")
		if opens.Load() != 0 {
			t.Errorf("%d copies were opened", opens.Load())
		}
		_, items := listed(t, e, "?project=shop")
		wantStepNames(t, "History", items, c+"/1a-e.md", b+"/1b-d.md")
	})
	t.Run("a project without runs", func(t *testing.T) {
		s, e := historyShop(t)
		threeRuns(t, s, e)
		response, list := historyCall(t, e, "GET", "/api/projects/docs/runs", "")
		if response.Code != 200 || !strings.Contains(response.Body.String(), `"items":[`) || strings.Contains(response.Body.String(), `"items":null`) || list["next_cursor"] != nil {
			t.Errorf("a project that ran only one prompt: %d %s", response.Code, response.Body)
		}
		_, e = historyShop(t)
		response, _ = historyCall(t, e, "GET", "/api/projects/docs/runs", "")
		if response.Code != 200 || !strings.Contains(response.Body.String(), `"items":[]`) {
			t.Errorf("a project that never ran: %d %s", response.Code, response.Body)
		}
	})
	t.Run("an unknown project", func(t *testing.T) {
		_, e := historyShop(t)
		response, answer := historyCall(t, e, "GET", "/api/projects/nothing/runs", "")
		if response.Code != http.StatusNotFound || answer["code"] != "not_found" {
			t.Errorf("answered %d %v", response.Code, answer)
		}
	})
	t.Run("a project that is not in the list but has steps", func(t *testing.T) {
		s, e := historyShop(t)
		id := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", inProject(s, "1a-ghost.md", "ghost"))
		items := followPages(t, runsPages(t, e, "ghost"), "")
		wantStepNames(t, "ghost", items, id+"/1a-ghost.md")
		if project := items[0]["project"].(map[string]any); project["problem"] != "there is no project with this ID" {
			t.Errorf("the problem: %v", project)
		}
	})
	t.Run("steps that wait", func(t *testing.T) {
		s, e := historyShop(t)
		e.mu.Lock()
		r, err := e.createRun(time.Now(), []prompt{inProject(s, "1a-wait.md", "shop")}, nil, nil, "manual")
		e.mu.Unlock()
		must(t, err)
		items := followPages(t, runsPages(t, e, "shop"), "")
		if wantStepNames(t, "a step that waits", items, r.ID+"/1a-wait.md"); items[0]["status"] != "queued" {
			t.Errorf("the step: %v", items[0])
		}
	})
	t.Run("a fault of the projects", func(t *testing.T) {
		s, e := historyShop(t)
		a, b, c := threeRuns(t, s, e)
		e.failProjects(s, errors.New("broken"), "read")
		wantStepNames(t, "steps that have it", followPages(t, runsPages(t, e, "shop"), ""), c+"/1a-e.md", b+"/1b-d.md", a+"/1a-a.md")
		response, answer := historyCall(t, e, "GET", "/api/projects/nothing/runs", "")
		if response.Code != http.StatusServiceUnavailable || answer["code"] != "projects_unavailable" {
			t.Errorf("no steps with a fault: %d %v", response.Code, answer)
		}
	})
	t.Run("bad requests", func(t *testing.T) {
		s, e := historyShop(t)
		threeRuns(t, s, e)
		for target, status := range map[string]int{
			"/api/projects/shop/runs?limit=0":       400,
			"/api/projects/shop/runs?limit=x":       400,
			"/api/projects/shop/runs?cursor=%21%21": 400,
			"/api/projects/Bad%20Id/runs":           400,
		} {
			if response, _ := historyCall(t, e, "GET", target, ""); response.Code != status {
				t.Errorf("GET %s answered %d, want %d", target, response.Code, status)
			}
		}
		if response, _ := historyCall(t, e, "POST", "/api/projects/shop/runs", "{}"); response.Code != 404 {
			t.Errorf("POST answered %d", response.Code)
		}
		if response, _ := historyCall(t, e, "GET", "/api/projects/shop/runs?cursor=c29tZXRoaW5n", ""); response.Code != 409 {
			t.Errorf("a cursor of a step that is not there answered %d", response.Code)
		}
	})
}
