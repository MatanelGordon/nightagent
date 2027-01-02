package main

import (
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"testing"
)

func replaceModelUses(t *testing.T, e *engine, id string, uses []string) map[string]any {
	t.Helper()
	model, ok := e.s.modelNamed(id)
	if !ok {
		t.Fatalf("model %s is absent", id)
	}
	body, err := json.Marshal(map[string]any{
		"id": id, "kind": model.Kind, "name": model.Name, "uses": uses, "fields": map[string]any{},
	})
	must(t, err)
	status, _, answer, raw := modelRequest(t, e, http.MethodPut, "/api/models/"+id, string(body), modelTag(t, e))
	if status != http.StatusOK {
		t.Fatalf("replace model %s = %d: %s", id, status, raw)
	}
	return answer
}

func createModelWithUses(t *testing.T, e *engine, serverURL, id string, uses []string) map[string]any {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"id": id, "kind": "openai", "name": id, "uses": uses,
		"fields": map[string]any{"url": serverURL, "model": id},
	})
	must(t, err)
	tested := testModelBody(t, e, string(body))
	status, _, answer, raw := modelRequest(t, e, http.MethodPost, "/api/models", tested, modelTag(t, e))
	if status != http.StatusCreated {
		t.Fatalf("create model %s = %d: %s", id, status, raw)
	}
	return answer
}

func assertModelUseState(t *testing.T, e *engine, answer map[string]any, owners map[string]string, moves ...string) {
	t.Helper()
	items, ok := answer["items"].([]any)
	if !ok {
		t.Fatalf("model response has no items: %v", answer)
	}
	listed := map[string]string{}
	for _, value := range items {
		item, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("model item = %T %v", value, value)
		}
		id, _ := item["id"].(string)
		uses, ok := item["uses"].([]any)
		if !ok {
			t.Fatalf("model %s uses = %T %v", id, item["uses"], item["uses"])
		}
		for _, raw := range uses {
			use, _ := raw.(string)
			if previous := listed[use]; previous != "" {
				t.Fatalf("use %s is listed for %s and %s", use, previous, id)
			}
			listed[use] = id
		}
	}
	reloaded, err := loadSettings(e.s.file)
	must(t, err)
	for _, use := range modelUses {
		want := owners[use.Name]
		if got := listed[use.Name]; got != want {
			t.Errorf("listed owner of %s = %q, want %q", use.Name, got, want)
		}
		for stateName, settings := range map[string]*settings{"active": e.s, "reloaded": reloaded} {
			model, found := settings.modelFor(use.Name)
			if want == "" {
				if found {
					t.Errorf("%s owner of %s = %s, want none", stateName, use.Name, model.ID)
				}
				continue
			}
			if !found || model.ID != want {
				t.Errorf("%s owner of %s = %s/%t, want %s", stateName, use.Name, model.ID, found, want)
			}
		}
	}
	var gotMoves []string
	for _, value := range answer["moved"].([]any) {
		move := value.(map[string]any)
		gotMoves = append(gotMoves, move["use"].(string)+":"+move["from"].(string))
	}
	if !reflect.DeepEqual(gotMoves, moves) {
		t.Errorf("moved = %v, want %v", gotMoves, moves)
	}
}

func storedModelUses(t *testing.T, s *settings, id string) ([]string, map[string]any, bool) {
	t.Helper()
	_, raw := storedModel(s.storedModels, id)
	if raw == nil {
		return nil, nil, false
	}
	uses, err := modelUseList(raw["uses"])
	must(t, err)
	return uses, raw, true
}

func TestModelUsesMoveFromImplicitDefault(t *testing.T) {
	requests := []modelTestRequest{}
	server := modelTestServer(t, &requests)
	e := modelsAPIEngine(t, "report:\n  url: "+server.URL+"\n  model: built-in\n")

	created := createModelWithUses(t, e, server.URL, "lab", []string{"logs"})
	assertModelUseState(t, e, created, map[string]string{"report": defaultModelID, "settings": defaultModelID, "mcp": defaultModelID, "logs": "lab"}, "logs:default")
	if uses, raw, ok := storedModelUses(t, e.s, defaultModelID); !ok || !reflect.DeepEqual(uses, []string{"report", "settings", "mcp"}) || len(raw) != 2 {
		t.Fatalf("stored default after move = %v", raw)
	}

	status, _, deleted, raw := modelRequest(t, e, http.MethodDelete, "/api/models/lab", `{}`, created["etag"].(string))
	if status != http.StatusOK {
		t.Fatalf("delete lab = %d: %s", status, raw)
	}
	assertModelUseState(t, e, deleted, map[string]string{"report": defaultModelID, "settings": defaultModelID, "mcp": defaultModelID})
}

func TestModelUsesMoveFromDefaultWithoutStoredUses(t *testing.T) {
	e := modelsAPIEngine(t, `report:
  url: http://default.example
  model: built-in
models:
  - id: default
    name: Primary
  - id: lab
    kind: openai
    url: http://lab.example
    model: lab
`)
	answer := replaceModelUses(t, e, "lab", []string{"logs"})
	assertModelUseState(t, e, answer, map[string]string{"report": defaultModelID, "settings": defaultModelID, "mcp": defaultModelID, "logs": "lab"}, "logs:default")
	uses, raw, _ := storedModelUses(t, e.s, defaultModelID)
	if !reflect.DeepEqual(uses, []string{"report", "settings", "mcp"}) || raw["name"] != "Primary" {
		t.Fatalf("stored default = %v", raw)
	}
}

func TestModelUsesMoveSeveralAtOnce(t *testing.T) {
	e := modelsAPIEngine(t, `report:
  url: http://default.example
  model: built-in
models:
  - id: lab
    kind: openai
    url: http://lab.example
    model: lab
`)
	answer := replaceModelUses(t, e, "lab", []string{"report", "logs", "settings", "mcp"})
	assertModelUseState(t, e, answer, map[string]string{"report": "lab", "logs": "lab", "settings": "lab", "mcp": "lab"}, "report:default", "logs:default", "settings:default", "mcp:default")
	if uses, raw, ok := storedModelUses(t, e.s, defaultModelID); !ok || len(uses) != 0 || len(raw) != 2 {
		t.Fatalf("stored default after all moves = %v", raw)
	}
}

func TestModelUsesMoveAwayAndBack(t *testing.T) {
	e := modelsAPIEngine(t, `report:
  url: http://default.example
  model: built-in
models:
  - id: lab
    kind: openai
    url: http://lab.example
    model: lab
`)
	away := replaceModelUses(t, e, "lab", []string{"logs"})
	assertModelUseState(t, e, away, map[string]string{"report": defaultModelID, "settings": defaultModelID, "mcp": defaultModelID, "logs": "lab"}, "logs:default")
	back := replaceModelUses(t, e, defaultModelID, []string{"report", "logs"})
	assertModelUseState(t, e, back, map[string]string{"report": defaultModelID, "logs": defaultModelID}, "logs:lab")
	if uses, _, _ := storedModelUses(t, e.s, "lab"); len(uses) != 0 {
		t.Fatalf("stored lab uses after move back = %v", uses)
	}
}

func TestModelUsesChangeAndDeleteDefault(t *testing.T) {
	e := modelsAPIEngine(t, `report:
  url: http://default.example
  model: built-in
models:
  - id: default
    uses: [report, logs]
`)
	changed := replaceModelUses(t, e, defaultModelID, []string{"report"})
	assertModelUseState(t, e, changed, map[string]string{"report": defaultModelID})
	status, _, deleted, raw := modelRequest(t, e, http.MethodDelete, "/api/models/default", `{}`, changed["etag"].(string))
	if status != http.StatusOK {
		t.Fatalf("delete default = %d: %s", status, raw)
	}
	assertModelUseState(t, e, deleted, map[string]string{})
	if e.s.str("report", "url") != "" {
		t.Fatalf("report URL after deleting default = %q", e.s.str("report", "url"))
	}
}

func TestModelUsesLockedDefaultRefusesMove(t *testing.T) {
	t.Setenv("NIGHTAGENT_MODEL_DEFAULT_USES", "[report, logs]")
	e := modelsAPIEngine(t, `report:
  url: http://default.example
  model: built-in
models:
  - id: lab
    kind: openai
    url: http://lab.example
    model: lab
`)
	before, err := os.ReadFile(e.s.file)
	must(t, err)
	model, _ := e.s.modelNamed("lab")
	body, err := json.Marshal(map[string]any{
		"id": "lab", "kind": model.Kind, "name": model.Name, "uses": []string{"logs"}, "fields": map[string]any{},
	})
	must(t, err)
	status, _, answer, _ := modelRequest(t, e, http.MethodPut, "/api/models/lab", string(body), modelTag(t, e))
	if status != http.StatusConflict || answer["code"] != "locked_by_environment" {
		t.Fatalf("locked move = %d, %v", status, answer)
	}
	after, err := os.ReadFile(e.s.file)
	must(t, err)
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("locked move changed settings:\n%s", after)
	}
	status, _, list, raw := modelRequest(t, e, http.MethodGet, "/api/models", "", "")
	if status != http.StatusOK {
		t.Fatalf("list models after locked move = %d: %s", status, raw)
	}
	list["moved"] = []any{}
	assertModelUseState(t, e, list, map[string]string{"report": defaultModelID, "logs": defaultModelID})
}

func TestModelUsesMoveFromStoredModelPreservesOthers(t *testing.T) {
	e := modelsAPIEngine(t, `models:
  - id: owner
    kind: openai
    name: Owner
    url: http://owner.example
    model: owner
    uses: [report, logs]
  - id: lab
    kind: openai
    url: http://lab.example
    model: lab
  - id: observer
    kind: openai
    name: Unchanged
    url: http://observer.example
    model: observer
`)
	_, observerBefore := storedModel(e.s.storedModels, "observer")
	answer := replaceModelUses(t, e, "lab", []string{"logs"})
	assertModelUseState(t, e, answer, map[string]string{"report": "owner", "logs": "lab"}, "logs:owner")
	if uses, _, _ := storedModelUses(t, e.s, "owner"); !reflect.DeepEqual(uses, []string{"report"}) {
		t.Fatalf("stored owner uses = %v", uses)
	}
	if _, _, ok := storedModelUses(t, e.s, defaultModelID); ok {
		t.Fatal("an unchanged default model was stored")
	}
	_, observerAfter := storedModel(e.s.storedModels, "observer")
	if !reflect.DeepEqual(observerAfter, observerBefore) {
		t.Fatalf("unchanged model changed from %v to %v", observerBefore, observerAfter)
	}
}

func TestModelUsesReadLeavesReportOnlyFileUntouched(t *testing.T) {
	e := modelsAPIEngine(t, "report:\n  url: http://default.example\n  model: built-in\n")
	before, err := os.ReadFile(e.s.file)
	must(t, err)
	status, _, _, raw := modelRequest(t, e, http.MethodGet, "/api/models", "", "")
	if status != http.StatusOK {
		t.Fatalf("list models = %d: %s", status, raw)
	}
	after, err := os.ReadFile(e.s.file)
	must(t, err)
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("reading models changed settings:\n%s", after)
	}
}
