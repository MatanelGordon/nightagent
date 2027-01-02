package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// historyShop is quiet settings with the projects shop and docs, and an engine.
func historyShop(t *testing.T) (*settings, *engine) {
	t.Helper()
	s := quietSettings(t, nil)
	storedProjects(t, s, shopAt(projectFolderIn(t, s, "shop")), newProject("docs", "Docs", projectFolderIn(t, s, "docs"), time.Now()))
	return s, idleEngine(t, s)
}

// inProject is a prompt of the inbox that names a project, or none for "".
func inProject(s *settings, name, project string) prompt {
	front := ""
	if project != "" {
		front = "project: " + project
	}
	return historyInboxPrompt(s, name, promptWith(front, "Text of "+name))
}

// threeRuns makes three runs, oldest first: A has a step of shop and one of no
// project, B one of docs and one of shop, C one of shop. It returns their IDs.
func threeRuns(t *testing.T, s *settings, e *engine) (a, b, c string) {
	t.Helper()
	at := time.Date(2026, 12, 18, 5, 0, 0, 0, time.UTC)
	a = finishedHistoryRun(t, e, at, "manual", inProject(s, "1a-a.md", "shop"), inProject(s, "1b-b.md", ""))
	b = finishedHistoryRun(t, e, at.Add(2*time.Hour), "manual", inProject(s, "1a-c.md", "docs"), inProject(s, "1b-d.md", "shop"))
	c = finishedHistoryRun(t, e, at.Add(4*time.Hour), "manual", inProject(s, "1a-e.md", "shop"))
	return a, b, c
}

// followPages reads a list page by page through next_cursor and returns every
// item in the order it came. get is given the query of a page.
func followPages(t *testing.T, get func(query string) (int, map[string]any), query string) []map[string]any {
	t.Helper()
	var all []map[string]any
	cursor := ""
	for range 50 {
		next := query
		if cursor != "" {
			next += "&cursor=" + url.QueryEscape(cursor)
		}
		status, list := get(next)
		if status != 200 {
			t.Fatalf("the page %q answered %d %v", next, status, list)
		}
		items, ok := list["items"].([]any)
		if !ok {
			t.Fatalf("the page %q has no list of items: %v", next, list)
		}
		for _, item := range items {
			all = append(all, item.(map[string]any))
		}
		if list["next_cursor"] == nil {
			return all
		}
		cursor = list["next_cursor"].(string)
	}
	t.Fatal("the pages do not end")
	return nil
}

func historyPages(t *testing.T, e *engine) func(string) (int, map[string]any) {
	return func(query string) (int, map[string]any) {
		response, list := historyCall(t, e, "GET", "/api/history"+query, "")
		return response.Code, list
	}
}

func wantStepNames(t *testing.T, what string, items []map[string]any, want ...string) {
	t.Helper()
	if got := historyNames(items); !slices.Equal(got, want) {
		t.Errorf("%s: %v, want %v", what, got, want)
	}
}

func TestProjectHistoryEntries(t *testing.T) {
	s, e := historyShop(t)
	a, _, c := threeRuns(t, s, e)
	check := func(when string) {
		t.Helper()
		_, items := listed(t, e, "")
		for _, item := range items {
			name := fmt.Sprint(item["step"])
			project, has := item["project"].(map[string]any)
			if name == "1b-b.md" {
				if has {
					t.Errorf("%s: a step without a project has the key: %v", when, item)
				}
				continue
			}
			want := "shop"
			if name == "1a-c.md" {
				want = "docs"
			}
			if !has || project["id"] != want || project["name"] != map[string]string{"shop": "Web shop", "docs": "Docs"}[want] {
				t.Errorf("%s: the entry of %s has the project %v", when, name, item["project"])
			}
		}
		response, detail := historyCall(t, e, "GET", "/api/history/"+c+"/1a-e.md", "")
		project, _ := detail["project"].(map[string]any)
		if response.Code != 200 || project["id"] != "shop" || project["name"] != "Web shop" {
			t.Errorf("%s: the detail of a step: %d %v", when, response.Code, detail["project"])
		}
		response, detail = historyCall(t, e, "GET", "/api/history/"+a+"/1b-b.md", "")
		if _, has := detail["project"]; response.Code != 200 || has {
			t.Errorf("%s: the detail of a step without a project: %d %v", when, response.Code, detail)
		}
	}
	check("before")
	if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
		t.Fatalf("remove: %d %s", response.Code, response.Body)
	}
	check("after the project was removed")
	_, items := listed(t, e, "?project=shop")
	if len(items) != 3 {
		t.Errorf("the filter of a removed project: %v", historyNames(items))
	}
}

func TestProjectHistoryFilter(t *testing.T) {
	s, e := historyShop(t)
	a, b, c := threeRuns(t, s, e)
	all := []string{c + "/1a-e.md", b + "/1a-c.md", b + "/1b-d.md", a + "/1a-a.md", a + "/1b-b.md"}
	_, items := listed(t, e, "")
	wantStepNames(t, "the list", items, all...)
	shop := []string{c + "/1a-e.md", b + "/1b-d.md", a + "/1a-a.md"}

	t.Run("paging", func(t *testing.T) {
		for _, limit := range []string{"1", "2", "50"} {
			got := followPages(t, historyPages(t, e), "?project=shop&limit="+limit)
			wantStepNames(t, "limit "+limit, got, shop...)
		}
		got := followPages(t, historyPages(t, e), "?project=docs&limit=1")
		wantStepNames(t, "docs", got, b+"/1a-c.md")
	})
	t.Run("with the other filters", func(t *testing.T) {
		_, items := listed(t, e, "?project=shop&status=done&q=1b-")
		wantStepNames(t, "status and q", items, b+"/1b-d.md")
		_, items = listed(t, e, "?project=shop&status=failed")
		wantStepNames(t, "a status that no step has", items)
		_, items = listed(t, e, "?project=shop&run="+b)
		wantStepNames(t, "a run", items, b+"/1b-d.md")
	})
	t.Run("empty is no filter", func(t *testing.T) {
		_, items := listed(t, e, "?project=")
		wantStepNames(t, "an empty project", items, all...)
	})
	t.Run("bad and unknown", func(t *testing.T) {
		for _, bad := range []string{"Has%20Space", "UPPER", "a%2Fb", "1shop"} {
			response, answer := historyCall(t, e, "GET", "/api/history?project="+bad, "")
			if response.Code != 400 || answer["code"] != "invalid_request" {
				t.Errorf("project=%s answered %d %v", bad, response.Code, answer)
			}
		}
		response, list := historyCall(t, e, "GET", "/api/history?project=nothing", "")
		if items, ok := list["items"].([]any); response.Code != 200 || !ok || len(items) != 0 {
			t.Errorf("an ID that no step has: %d %s", response.Code, response.Body)
		}
	})
	t.Run("a fault of the projects", func(t *testing.T) {
		e.failProjects(s, errors.New("broken"), "read")
		_, items := listed(t, e, "?project=shop")
		wantStepNames(t, "with a fault", items, shop...)
		_, items = listed(t, e, "?project=nothing")
		wantStepNames(t, "an unknown ID with a fault", items)
	})
}

// startFrom sends POST /api/runs and returns the new run.
func startFrom(t *testing.T, e *engine, body string) *run {
	t.Helper()
	response, answer := historyCall(t, e, "POST", "/api/runs", body)
	if response.Code != http.StatusCreated {
		t.Fatalf("POST /api/runs %s answered %d %s", body, response.Code, response.Body)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(fmt.Sprint(answer["id"]))
	b, err := json.Marshal(r)
	must(t, err)
	var copied run
	must(t, json.Unmarshal(b, &copied))
	return &copied
}

func wantAgain(t *testing.T, s *settings, r *run, from, fromStep, project string) {
	t.Helper()
	for _, st := range r.Steps {
		if st.RerunOf == nil || st.RerunOf.Run != from || st.Project == nil || st.Project.ID != project {
			continue
		}
		if !bytes.Equal(archiveBytes(t, s, r.ID, st.Name), archiveBytes(t, s, from, fromStep)) {
			t.Errorf("the bytes of %s are not those of %s", st.Name, fromStep)
		}
		return
	}
	t.Errorf("run %s has no step that runs %s again in %s: %+v", r.ID, fromStep, project, r.Steps)
}

func TestProjectRunAgain(t *testing.T) {
	t.Run("a step and a run from POST /api/runs", func(t *testing.T) {
		s, e := historyShop(t)
		a, _, _ := threeRuns(t, s, e)
		wantAgain(t, s, startFrom(t, e, historyBody(a, "1a-a.md")), a, "1a-a.md", "shop")
		r := startFrom(t, e, fmt.Sprintf(`{"history_steps":{"run":%q,"steps":["1a-a.md","1b-b.md"]}}`, a))
		wantAgain(t, s, r, a, "1a-a.md", "shop")
		for _, st := range r.Steps {
			if st.Project != nil && st.Project.ID != "shop" || st.RerunOf == nil {
				t.Errorf("the step %s: %+v", st.Name, st)
			}
		}
		if len(r.Steps) != 2 || (r.Steps[0].Project == nil) == (r.Steps[1].Project == nil) {
			t.Errorf("one step of the run has a project and the other has none: %+v", r.Steps)
		}
	})
	for name, body := range map[string]string{
		"the queue, a step": `{"history":{"run":%q,"step":"1a-a.md"},"new_chain":true}`,
		"the queue, a run":  `{"history_steps":{"run":%q,"steps":["1a-a.md"]},"new_chain":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, e := historyShop(t)
			a, _, _ := threeRuns(t, s, e)
			response, answer := queuePost(t, e, fmt.Sprintf(body, a))
			queuePostedID(t, response, answer)
			wantAgain(t, s, runOnDisk(t, e, startQueuedNight(t, e).ID), a, "1a-a.md", "shop")
		})
	}
	t.Run("edited text that names another project", func(t *testing.T) {
		s, e := historyShop(t)
		a, _, _ := threeRuns(t, s, e)
		body, err := json.Marshal(map[string]any{"history": map[string]any{"run": a, "step": "1a-a.md", "content": promptWith("project: docs", "Edited")}})
		must(t, err)
		r := startFrom(t, e, string(body))
		if r.Steps[0].Project == nil || r.Steps[0].Project.ID != "docs" {
			t.Errorf("the pin is %+v", r.Steps[0].Project)
		}
	})
	t.Run("put back of a step whose project is gone", func(t *testing.T) {
		s, e := historyShop(t)
		a, _, _ := threeRuns(t, s, e)
		if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
			t.Fatalf("remove: %d %s", response.Code, response.Body)
		}
		response, _ := historyCall(t, e, "POST", "/api/history/enqueue", fmt.Sprintf(`{"items":[{"run":%q,"step":"1a-a.md"}]}`, a))
		if response.Code != 200 {
			t.Fatalf("put back answered %d %s", response.Code, response.Body)
		}
		got, err := os.ReadFile(filepath.Join(s.folder("inbox"), "1a-a.md"))
		must(t, err)
		if !bytes.Equal(got, archiveBytes(t, s, a, "1a-a.md")) || !bytes.Contains(got, []byte("project: shop")) {
			t.Errorf("the file is %q", got)
		}
	})
	t.Run("a start after the project was removed", func(t *testing.T) {
		s := placeSettings(t, nil)
		storedProjects(t, s, shopAt(projectFolderIn(t, s, "shop")))
		e := idleEngine(t, s)
		a := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", inProject(s, "1a-a.md", "shop"), inProject(s, "1b-b.md", ""))
		if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
			t.Fatalf("remove: %d %s", response.Code, response.Body)
		}
		r := startFrom(t, e, fmt.Sprintf(`{"history_steps":{"run":%q,"steps":["1a-a.md","1b-b.md"]}}`, a))
		var gone, other *step
		for _, st := range r.Steps {
			if st.Project != nil {
				gone = st
			} else {
				other = st
			}
		}
		if gone == nil || other == nil || gone.Project.ID != "shop" || gone.Project.Problem != "it was removed" {
			t.Fatalf("the steps of the new run: %+v", r.Steps)
		}
		e.startLoop()
		done := finish(t, e, r.ID, ended)
		if st := done.getStep(gone.Name); st.Status != "failed" {
			t.Errorf("the step of the removed project is %s", st.Status)
		}
		if st := done.getStep(other.Name); st.Status != "done" {
			t.Errorf("the step of another chain is %s", st.Status)
		}
	})
}
