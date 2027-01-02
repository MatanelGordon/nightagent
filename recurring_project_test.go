package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// projectSchedule makes a schedule with this prompt and returns its list entry.
func projectSchedule(t *testing.T, c *apiClient, id, prompt string) map[string]any {
	t.Helper()
	c.want(c.send("POST", "/api/schedules", scheduleBody(id, settingsJSON(id, true, farInterval), prompt)), 201, "")
	list := c.want(c.send("GET", "/api/schedules", ""), 200, "")
	for _, item := range list.body["items"].([]any) {
		if entry := item.(map[string]any); entry["id"] == id {
			return entry
		}
	}
	t.Fatalf("schedule %s is not listed: %s", id, list.Body)
	return nil
}

func TestScheduleViewProject(t *testing.T) {
	c := apiFor(t, nil)
	gone := newProject("old", "Old one", "/srv/old", time.Now())
	gone.State = projectStateRemoved
	half := newProject("half", "Half made", "/srv/half", time.Now())
	half.State = "creating"
	c.e.mu.Lock()
	c.e.projects.Projects = []project{newProject("shop", "Web shop", "/srv/shop", time.Now()), gone, half}
	c.e.mu.Unlock()

	cases := []struct {
		name, prompt string
		want         map[string]any
	}{
		{"none", "Work", nil},
		{"empty", "---\nproject:\n---\nWork", nil},
		{"listed", "---\nproject: shop\n---\nWork", map[string]any{"id": "shop", "name": "Web shop"}},
		{"removed", "---\nproject: old\n---\nWork", map[string]any{"id": "old", "name": "Old one", "problem": "The project cannot be used: it was removed."}},
		{"not ready", "---\nproject: half\n---\nWork", map[string]any{"id": "half", "name": "Half made", "problem": "The project cannot be used: it is not ready."}},
		{"unknown", "---\nproject: nope\n---\nWork", map[string]any{"id": "nope", "problem": "The project cannot be used: there is no project with this ID."}},
	}
	for _, tc := range cases {
		entry := projectSchedule(t, c, strings.ReplaceAll(tc.name, " ", "-"), tc.prompt)
		got, has := entry["project"]
		if tc.want == nil {
			if has {
				t.Errorf("%s: unexpected project %v", tc.name, got)
			}
		} else if !jsonEqual(got, tc.want) {
			t.Errorf("%s: project = %v, want %v", tc.name, got, tc.want)
		}
		status := c.want(c.send("GET", "/api/schedules/"+strings.ReplaceAll(tc.name, " ", "-")+"/status", ""), 200, "")
		if _, has := status.body["project"]; has != (tc.want != nil) {
			t.Errorf("%s: status project key present = %v", tc.name, has)
		}
		definition := c.want(c.send("GET", "/api/schedules/"+strings.ReplaceAll(tc.name, " ", "-"), ""), 200, "")
		if _, has := definition.body["project"]; has {
			t.Errorf("%s: the definition has a project key", tc.name)
		}
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// A list that cannot be read is said too, and the page still shows the schedule.
func TestScheduleViewProjectListDamaged(t *testing.T) {
	c := apiFor(t, nil)
	c.e.mu.Lock()
	c.e.projectsFault = errors.New("the list is damaged")
	c.e.mu.Unlock()
	got := projectSchedule(t, c, "one", "---\nproject: shop\n---\nWork")["project"]
	if want := map[string]any{"id": "shop", "problem": "The project cannot be used: the list is damaged."}; !jsonEqual(got, want) {
		t.Errorf("project = %v, want %v", got, want)
	}
}
