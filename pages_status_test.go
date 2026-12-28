package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

type statusNoListSource struct{ *memorySource }

func (statusNoListSource) List(context.Context) ([]sourceEntry, error) {
	panic("status contacted a remote source")
}

func readStatus(t *testing.T, e *engine) map[string]any {
	t.Helper()
	response := send(e, http.MethodGet, "/api/status", "", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("status answered %d: %s", response.Code, response.Body)
	}
	answer := map[string]any{}
	must(t, json.Unmarshal(response.Body.Bytes(), &answer))
	return answer
}

func statusStart(t *testing.T, e *engine) map[string]any {
	t.Helper()
	start, ok := readStatus(t, e)["start"].(map[string]any)
	if !ok {
		t.Fatalf("status has no start object: %v", readStatus(t, e))
	}
	return start
}

func TestStatusStartState(t *testing.T) {
	t.Run("nothing scheduled", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false }))
		if start := statusStart(t, e); start["ok"] != false || start["code"] != "nothing_scheduled" {
			t.Fatalf("start = %v", start)
		}
	})

	t.Run("local waiting prompt", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = true })
		e := idleEngine(t, s)
		if start := statusStart(t, e); start["ok"] != false || start["code"] != "nothing_scheduled" {
			t.Fatalf("empty share start = %v", start)
		}
		scheduleFile(t, s, "notes.txt", "not a prompt")
		if start := statusStart(t, e); start["ok"] != false {
			t.Fatalf("non-Markdown start = %v", start)
		}
		scheduleFile(t, s, "plan.md", "no start takes this name")
		if start := statusStart(t, e); start["ok"] != false || start["code"] != "nothing_scheduled" {
			t.Fatalf("draft start = %v", start)
		}
		scheduleFile(t, s, "1a-anything.md", "contents are not read")
		if start := statusStart(t, e); start["ok"] != true || start["code"] != nil {
			t.Fatalf("waiting prompt start = %v", start)
		}
	})

	t.Run("queue", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false }))
		withQueue(t, e, queuedPrompt(81, "queued.md", "a", "upload", "", "Queued"))
		if start := statusStart(t, e); start["ok"] != true {
			t.Fatalf("queued start = %v", start)
		}
	})

	t.Run("active", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		e.mu.Lock()
		_, err := e.createRun(time.Now(), []prompt{{Name: "active.md", Chain: "a", Raw: []byte("Active")}}, nil, nil, "manual")
		e.mu.Unlock()
		must(t, err)
		if start := statusStart(t, e); start["ok"] != false || start["code"] != "run_active" {
			t.Fatalf("active start = %v", start)
		}
	})

	t.Run("remote source is not contacted", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		remote := statusNoListSource{newMemorySource(sourceConfig{ID: "remote", Kind: "memory", Enabled: true, ScheduleByName: true})}
		e := withSources(t, s, remote)
		if start := statusStart(t, e); start["ok"] != true {
			t.Fatalf("remote start = %v", start)
		}
	})
}

func TestStatusOmitsMissingNext(t *testing.T) {
	t.Run("none", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		if status := readStatus(t, e); status["next"] != nil {
			t.Fatalf("next = %v", status["next"])
		}
	})

	t.Run("scheduled", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, func(c config) {
			c["schedule"]["days"] = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
		}))
		if status := readStatus(t, e); status["next"] == nil {
			t.Fatalf("next is absent: %v", status)
		}
	})
}

// The status tells every page that the Data folder is lost with the container.
func TestStatusDataAtRisk(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	if _, said := readStatus(t, e)["data_at_risk"]; said {
		t.Error("an ordinary machine has a risk")
	}
	inContainer(t, mountPoint{Path: t.TempDir(), Root: "/", Type: "ext4"})
	volumesInTemp(t)
	if readStatus(t, e)["data_at_risk"] != true {
		t.Error("a Data folder outside the volume has no risk")
	}
	inContainer(t, mountPoint{Path: s.path("share"), Root: "/", Type: "ext4"})
	if readStatus(t, e)["data_at_risk"] != true {
		t.Error("the answer was not kept: the folders were read again")
	}
	e.risk.at = time.Time{}
	if _, said := readStatus(t, e)["data_at_risk"]; said {
		t.Error("a Data folder on a volume has a risk")
	}
}
