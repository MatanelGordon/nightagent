package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var sourceAPITestOpen func(sourceConfig) source

func init() {
	registerSourceKind(sourceKind{
		Name: "api-memory", Label: "API memory", Remote: true,
		Fields: []sourceField{
			{Key: "endpoint", Label: "Endpoint", Type: "text", Required: true},
			{Key: "token", Label: "Token", Type: "text", Secret: true, Default: ""},
			{Key: "refresh_interval", Label: "Refresh interval", Type: "duration", Default: "1m"},
		},
		Open: func(config sourceConfig, _ sourceEnv) (source, error) {
			if sourceAPITestOpen != nil {
				return sourceAPITestOpen(config), nil
			}
			return newMemorySource(config), nil
		},
	})
}

func sourcesAPIEngine(t *testing.T, yaml string) *engine {
	t.Helper()
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, file, yaml)
	s, err := loadSettings(file)
	must(t, err)
	must(t, s.dirs())
	return idleEngine(t, s)
}

func sourceRequest(t *testing.T, e *engine, method, path, body, tag string) (int, http.Header, map[string]any, string) {
	t.Helper()
	response := send(e, method, path, body, func(r *http.Request) {
		if tag != "" {
			r.Header.Set("If-Match", tag)
		}
	})
	decoded := map[string]any{}
	_ = json.Unmarshal(response.Body.Bytes(), &decoded)
	return response.Code, response.Header(), decoded, response.Body.String()
}

func sourceItem(t *testing.T, response map[string]any, id string) map[string]any {
	t.Helper()
	items, _ := response["items"].([]any)
	for _, value := range items {
		item, _ := value.(map[string]any)
		if item["id"] == id {
			return item
		}
	}
	t.Fatalf("source %s is absent from %v", id, response)
	return nil
}

func TestSourcesAPI(t *testing.T) {
	t.Setenv("NIGHTAGENT_SOURCE_LAB_ENDPOINT", "environment.example")
	e := sourcesAPIEngine(t, `sources:
  - id: default
    priority: 40
  - id: lab
    kind: api-memory
    name: Lab
    priority: 60
    endpoint: saved.example
    token: old-source-secret
`)
	gotEvents := captureEvents(t)

	status, header, list, raw := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
	tag, _ := list["etag"].(string)
	if status != http.StatusOK || tag == "" || header.Get("ETag") != tag {
		t.Fatalf("list answered %d with ETag %q/%q: %s", status, header.Get("ETag"), tag, raw)
	}
	lab := sourceItem(t, list, "lab")
	fields, _ := lab["fields"].(map[string]any)
	environment, _ := lab["environment"].(map[string]any)
	if fields["token"] != maskedSecret || fields["endpoint"] != "environment.example" || environment["endpoint"] != "NIGHTAGENT_SOURCE_LAB_ENDPOINT" {
		t.Fatalf("masked source = %v", lab)
	}
	if builtin, _ := sourceItem(t, list, defaultSourceID)["builtin"].(bool); !builtin {
		t.Fatalf("default source is not marked built in: %s", raw)
	}

	createdBody := `{"id":"spare","kind":"api-memory","name":"Spare","enabled":true,"priority":30,"schedule_by_name":false,"snapshot":"keep","read_only":false,"timeout":"12s","fields":{"endpoint":"spare.example","token":"new-source-secret"}}`
	if status, _, body, _ := sourceRequest(t, e, http.MethodPost, "/api/sources", createdBody, ""); status != http.StatusPreconditionRequired || body["code"] != "precondition_required" {
		t.Fatalf("create without If-Match = %d, %v", status, body)
	}
	if status, _, body, _ := sourceRequest(t, e, http.MethodPost, "/api/sources", createdBody, `"stale"`); status != http.StatusPreconditionFailed || body["code"] != "revision_changed" {
		t.Fatalf("create with stale If-Match = %d, %v", status, body)
	}
	status, _, created, raw := sourceRequest(t, e, http.MethodPost, "/api/sources", createdBody, tag)
	newTag, _ := created["etag"].(string)
	if status != http.StatusCreated || newTag == "" || newTag == tag || sourceItem(t, map[string]any{"items": []any{created["item"]}}, "spare")["fields"].(map[string]any)["token"] != maskedSecret {
		t.Fatalf("create answered %d: %s", status, raw)
	}

	update := `{"id":"lab","kind":"api-memory","name":"Renamed lab","enabled":true,"priority":75,"schedule_by_name":true,"snapshot":"move","read_only":false,"timeout":"15s","fields":{"endpoint":"ignored.example","token":"` + maskedSecret + `"}}`
	status, _, replaced, raw := sourceRequest(t, e, http.MethodPut, "/api/sources/lab", update, newTag)
	newTag, _ = replaced["etag"].(string)
	if status != http.StatusOK || sourceItem(t, map[string]any{"items": []any{replaced["item"]}}, "lab")["fields"].(map[string]any)["endpoint"] != "environment.example" {
		t.Fatalf("replace answered %d: %s", status, raw)
	}
	content, err := os.ReadFile(e.s.file)
	must(t, err)
	if !strings.Contains(string(content), "saved.example") || !strings.Contains(string(content), "old-source-secret") || strings.Contains(string(content), "ignored.example") || strings.Contains(string(content), maskedSecret) {
		t.Fatalf("environment lock or secret preservation changed the file:\n%s", content)
	}

	changedKind := strings.Replace(update, `"kind":"api-memory"`, `"kind":"folder"`, 1)
	if status, _, body, _ := sourceRequest(t, e, http.MethodPut, "/api/sources/lab", changedKind, newTag); status != http.StatusConflict || body["code"] != "kind_changed" {
		t.Fatalf("kind change = %d, %v", status, body)
	}
	if status, _, body, _ := sourceRequest(t, e, http.MethodDelete, "/api/sources/default", `{}`, newTag); status != http.StatusConflict || body["code"] != "builtin_source" {
		t.Fatalf("default delete = %d, %v", status, body)
	}
	status, _, deleted, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/spare", `{}`, newTag)
	if status != http.StatusOK || deleted["etag"] == newTag {
		t.Fatalf("delete answered %d: %s", status, raw)
	}
	if status, _, _, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", ""); status != http.StatusOK {
		t.Fatalf("list after mutations = %d", status)
	}

	records := gotEvents.named("settings.changed")
	if len(records) != 3 {
		t.Fatalf("settings.changed records = %d: %+v", len(records), records)
	}
	encoded, err := json.Marshal(records)
	must(t, err)
	for _, secret := range []string{"old-source-secret", "new-source-secret", "ignored.example"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("settings.changed leaked %q: %s", secret, encoded)
		}
	}
	if !strings.Contains(string(encoded), "sources.lab.priority") || !strings.Contains(string(encoded), "[hidden]") {
		t.Fatalf("settings.changed lacks source fields or hidden secrets: %s", encoded)
	}
}

func TestSourcesAPITest(t *testing.T) {
	e := sourcesAPIEngine(t, `sources:
  - id: lab
    kind: api-memory
    endpoint: saved.example
    token: saved-source-secret
`)
	slow := make(chan struct{})
	reached := make(chan struct{}, 1)
	opened := make(chan sourceConfig, 1)
	sourceAPITestOpen = func(config sourceConfig) source {
		opened <- config
		memory := newMemorySource(config)
		memory.slow = slow
		memory.reached = reached
		return memory
	}
	t.Cleanup(func() { sourceAPITestOpen = nil })

	body := `{"id":"lab","kind":"api-memory","name":"Draft","enabled":true,"priority":50,"schedule_by_name":false,"snapshot":"keep","read_only":false,"timeout":"5s","fields":{"endpoint":"draft.example","token":"` + maskedSecret + `"}}`
	request := httptest.NewRequest(http.MethodPost, "/api/sources/test", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		e.handler().ServeHTTP(response, request)
		close(done)
	}()
	select {
	case <-reached:
	case <-time.After(2 * time.Second):
		t.Fatal("the source check did not start")
	}

	started := time.Now()
	status := send(e, http.MethodGet, "/api/status", "", nil)
	if elapsed := time.Since(started); status.Code != http.StatusOK || elapsed > 500*time.Millisecond {
		t.Fatalf("status answered %d after %s while a source check was waiting", status.Code, elapsed)
	}
	close(slow)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the source check did not finish")
	}
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"ok":true`) {
		t.Fatalf("test answered %d: %s", response.Code, response.Body.String())
	}
	select {
	case config := <-opened:
		if config.Fields["endpoint"] != "draft.example" || config.Fields["token"] != "saved-source-secret" {
			t.Fatalf("draft source = %+v", config)
		}
	default:
		t.Fatal("the draft source was not opened")
	}
	if status, _, body, _ := sourceRequest(t, e, http.MethodPost, "/api/sources/test", `{"id":"bad","kind":"missing","fields":{}}`, ""); status != http.StatusBadRequest || body["code"] != "invalid_request" {
		t.Fatalf("invalid draft = %d, %v", status, body)
	}
}

func TestSourcesAPIDoctor(t *testing.T) {
	base := testSettings(t, func(c config) { c["report"]["url"] = "" })
	s, err := effectiveWith(base.file, base.stored, base.contextSet, []map[string]any{
		{"id": "alive", "kind": "api-memory", "endpoint": "doctor.example", "token": "doctor-source-secret"},
		{"id": "off", "kind": "api-memory", "enabled": false, "endpoint": "off.example"},
	})
	must(t, err)
	opened := []string{}
	sourceAPITestOpen = func(config sourceConfig) source {
		opened = append(opened, config.ID)
		memory := newMemorySource(config)
		memory.down = true
		return memory
	}
	t.Cleanup(func() { sourceAPITestOpen = nil })
	var doctorErr error
	output := captureOutput(t, func() { doctorErr = doctor(context.Background(), s) })
	if doctorErr == nil || strings.Join(opened, " ") != "alive" {
		t.Fatalf("doctor error %v, opened %v:\n%s", doctorErr, opened, output)
	}
	if !strings.Contains(output, "FAIL source alive reach") || strings.Contains(output, "off") || strings.Contains(output, "doctor-source-secret") {
		t.Fatalf("doctor source output:\n%s", output)
	}
}
