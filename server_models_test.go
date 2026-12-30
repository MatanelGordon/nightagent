package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type modelTestRequest struct {
	Path          string
	Authorization string
	Body          map[string]any
}

func modelTestServer(t *testing.T, requests *[]modelTestRequest) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "request could not be read", http.StatusBadRequest)
			return
		}
		*requests = append(*requests, modelTestRequest{Path: r.URL.Path, Authorization: r.Header.Get("Authorization"), Body: body})
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/tokenize") {
			_, _ = io.WriteString(w, `{"count":10}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"NIGHTAGENT_OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`)
	}))
	t.Cleanup(server.Close)
	return server
}

func modelsAPIEngine(t *testing.T, text string) *engine {
	t.Helper()
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, file, text)
	s, err := loadSettings(file)
	must(t, err)
	must(t, s.dirs())
	return idleEngine(t, s)
}

func modelRequest(t *testing.T, e *engine, method, path, body, tag string) (int, http.Header, map[string]any, string) {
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

func modelResponseItem(t *testing.T, value any, id string) map[string]any {
	t.Helper()
	items, _ := value.([]any)
	for _, value := range items {
		item, _ := value.(map[string]any)
		if item["id"] == id {
			return item
		}
	}
	t.Fatalf("model %s is absent from %v", id, value)
	return nil
}

func testModelBody(t *testing.T, e *engine, body string) string {
	t.Helper()
	status, _, answer, raw := modelRequest(t, e, http.MethodPost, "/api/models/test", body, "")
	testID, _ := answer["test_id"].(string)
	if status != http.StatusOK || answer["ok"] != true || testID == "" {
		t.Fatalf("model test answered %d: %s", status, raw)
	}
	var value map[string]any
	must(t, json.Unmarshal([]byte(body), &value))
	value["test_id"] = testID
	encoded, err := json.Marshal(value)
	must(t, err)
	return string(encoded)
}

func modelCredentialBody(t *testing.T, id, url string, token *string, testID string) string {
	t.Helper()
	fields := map[string]any{"url": url, "model": "saved-model"}
	if token != nil {
		fields["token"] = *token
	}
	value := map[string]any{"id": id, "kind": "openai", "name": "Saved model", "uses": []string{}, "fields": fields}
	if testID != "" {
		value["test_id"] = testID
	}
	encoded, err := json.Marshal(value)
	must(t, err)
	return string(encoded)
}

func modelCredentialEngine(t *testing.T, id, url string) *engine {
	t.Helper()
	if id == defaultModelID {
		return modelsAPIEngine(t, "report:\n  url: "+url+"\n  model: saved-model\n  token: saved-model-token\n")
	}
	return modelsAPIEngine(t, "models:\n  - id: "+id+"\n    kind: openai\n    url: "+url+"\n    model: saved-model\n    token: saved-model-token\n")
}

func urlWithPassword(t *testing.T, raw, user, password string) string {
	t.Helper()
	parsed, err := url.Parse(raw)
	must(t, err)
	parsed.User = url.UserPassword(user, password)
	return parsed.String()
}

func TestSettingsReportURLCredentials(t *testing.T) {
	const oldURL = "http://old-model.example"
	const newURL = "http://new-model.example"
	const message = "Enter the token again before changing where it is sent."
	for _, test := range []struct {
		name string
		body string
		want int
	}{
		{name: "same URL", body: `{"report":{"url":"` + oldURL + `"}}`, want: http.StatusOK},
		{name: "URL omitted", body: `{"report":{"model":"other-model"}}`, want: http.StatusOK},
		{name: "token omitted", body: `{"report":{"url":"` + newURL + `"}}`, want: http.StatusConflict},
		{name: "token masked", body: `{"report":{"url":"` + newURL + `","token":"` + maskedSecret + `"}}`, want: http.StatusConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := modelCredentialEngine(t, defaultModelID, oldURL)
			status, _, answer, raw := modelRequest(t, e, http.MethodPut, "/api/settings", test.body, "")
			if status != test.want {
				t.Fatalf("settings save = %d, want %d: %s", status, test.want, raw)
			}
			if test.want != http.StatusOK && (answer["code"] != "credentials_required" || answer["error"] != message) {
				t.Fatalf("settings refusal = %v", answer)
			}
			if e.pending.str("report", "token") != "saved-model-token" || test.want != http.StatusOK && e.pending.str("report", "url") != oldURL {
				t.Fatalf("settings changed after save: %v", e.pending.values["report"])
			}
		})
	}

	t.Run("explicit empty token", func(t *testing.T) {
		e := modelCredentialEngine(t, defaultModelID, oldURL)
		status, _, _, raw := modelRequest(t, e, http.MethodPut, "/api/settings", `{"report":{"url":"`+newURL+`","token":""}}`, "")
		if status != http.StatusOK || e.pending.str("report", "url") != newURL || e.pending.str("report", "token") != "" {
			t.Fatalf("explicit empty token = %d, settings %v: %s", status, e.pending.values["report"], raw)
		}
	})

	t.Run("disable then choose a new URL", func(t *testing.T) {
		e := modelCredentialEngine(t, defaultModelID, oldURL)
		status, _, _, raw := modelRequest(t, e, http.MethodPut, "/api/settings", `{"report":{"url":""}}`, "")
		if status != http.StatusOK || e.pending.str("report", "url") != "" || e.pending.str("report", "token") != "saved-model-token" {
			t.Fatalf("disable model = %d, settings %v: %s", status, e.pending.values["report"], raw)
		}
		status, _, answer, raw := modelRequest(t, e, http.MethodPut, "/api/settings", `{"report":{"url":"`+newURL+`"}}`, "")
		if status != http.StatusConflict || answer["code"] != "credentials_required" || answer["error"] != message {
			t.Fatalf("new URL with saved token = %d, %v: %s", status, answer, raw)
		}
		if e.pending.str("report", "url") != "" || e.pending.str("report", "token") != "saved-model-token" {
			t.Fatalf("refused URL changed settings: %v", e.pending.values["report"])
		}
	})

	t.Run("environment token", func(t *testing.T) {
		t.Setenv("VLLM_TOKEN", "environment-model-value-7241")
		e := modelsAPIEngine(t, "report:\n  url: "+oldURL+"\n  model: saved-model\n")
		status, _, answer, _ := modelRequest(t, e, http.MethodPut, "/api/settings", `{"report":{"url":"`+newURL+`","token":"replacement-value"}}`, "")
		want := "The secret in VLLM_TOKEN goes only to a URL from the environment. Set VLLM_URL too."
		if status != http.StatusConflict || answer["code"] != "credentials_required" || answer["error"] != want {
			t.Fatalf("environment URL change = %d, %v", status, answer)
		}
	})
}

func TestModelURLPasswordAPI(t *testing.T) {
	const password = "url-value-7351"
	const customPassword = "url-value-8462"
	const message = "Enter the token in its own field, not in the URL."
	reportURL := urlWithPassword(t, "http://report.example", "model-user", password)
	customURL := urlWithPassword(t, "http://custom.example", "model-user", customPassword)
	e := modelsAPIEngine(t, "report:\n  url: "+reportURL+"\n  model: built-in\n  token: saved-model-token\nmodels:\n  - id: lab\n    kind: openai\n    url: "+customURL+"\n    model: lab\n    token: custom-model-token\n")
	got := captureEvents(t)

	status, _, settingsAnswer, raw := modelRequest(t, e, http.MethodGet, "/api/settings", "", "")
	settingsJSON, err := json.Marshal(settingsAnswer)
	must(t, err)
	if status != http.StatusOK || strings.Contains(string(settingsJSON), password) || !strings.Contains(string(settingsJSON), "http://…@report.example") {
		t.Fatalf("settings answer exposed URL credentials: %s", raw)
	}
	status, _, modelsAnswer, raw := modelRequest(t, e, http.MethodGet, "/api/models", "", "")
	modelsJSON, err := json.Marshal(modelsAnswer)
	must(t, err)
	if status != http.StatusOK || strings.Contains(string(modelsJSON), password) || strings.Contains(string(modelsJSON), customPassword) || !strings.Contains(string(modelsJSON), "http://…@custom.example") {
		t.Fatalf("models answer exposed URL credentials: %s", raw)
	}

	unsafeURL := urlWithPassword(t, "http://new.example", "new-user", "new-url-value-9573")
	body := `{"id":"new-model","kind":"openai","name":"New","uses":[],"fields":{"url":"` + unsafeURL + `","model":"new"}}`
	for _, route := range []struct {
		method, path, tag string
	}{
		{http.MethodPost, "/api/models/test", ""},
		{http.MethodPost, "/api/models", modelTag(t, e)},
	} {
		status, _, answer, _ := modelRequest(t, e, route.method, route.path, body, route.tag)
		fields, _ := answer["fields"].(map[string]any)
		if status != http.StatusUnprocessableEntity || answer["error"] != message || fields["fields.url"] != message {
			t.Fatalf("%s = %d, %v", route.path, status, answer)
		}
	}
	status, _, answer, _ := modelRequest(t, e, http.MethodPut, "/api/settings", `{"report":{"url":"`+unsafeURL+`","token":"replacement-value"}}`, "")
	fields, _ := answer["fields"].(map[string]any)
	if status != http.StatusUnprocessableEntity || answer["error"] != message || fields["report.url"] != message {
		t.Fatalf("settings URL credentials = %d, %v", status, answer)
	}
	t.Run("environment-locked settings URL", func(t *testing.T) {
		t.Setenv("VLLM_URL", "http://environment.example")
		locked := modelsAPIEngine(t, "report:\n  url: http://saved.example\n  model: built-in\n")
		status, _, answer, _ := modelRequest(t, locked, http.MethodPut, "/api/settings", `{"report":{"url":"`+unsafeURL+`"}}`, "")
		fields, _ := answer["fields"].(map[string]any)
		if status != http.StatusUnprocessableEntity || fields["report.url"] != message {
			t.Fatalf("locked settings URL credentials = %d, %v", status, answer)
		}
	})

	lab := modelResponseItem(t, modelsAnswer["items"], "lab")
	publicURL := lab["fields"].(map[string]any)["url"].(string)
	update := `{"id":"lab","kind":"openai","name":"Renamed","uses":[],"fields":{"url":"` + publicURL + `","model":"lab","token":"` + maskedSecret + `"}}`
	status, _, _, raw = modelRequest(t, e, http.MethodPut, "/api/models/lab", update, modelsAnswer["etag"].(string))
	if status != http.StatusOK {
		t.Fatalf("update with redacted saved URL = %d: %s", status, raw)
	}
	if model, ok := e.pending.modelNamed("lab"); !ok || model.URL != customURL {
		t.Fatalf("redacted URL did not retain the saved value: %+v", model)
	}
	update = `{"id":"lab","kind":"openai","name":"Renamed again","uses":[],"fields":{"model":"lab","token":"` + maskedSecret + `"}}`
	status, _, updated, raw := modelRequest(t, e, http.MethodPut, "/api/models/lab", update, modelTag(t, e))
	if status != http.StatusOK {
		t.Fatalf("update with omitted saved URL = %d: %s", status, raw)
	}
	if model, ok := e.pending.modelNamed("lab"); !ok || model.URL != customURL || updated["item"].(map[string]any)["name"] != "Renamed again" {
		t.Fatalf("omitted URL did not retain the saved value: %+v", model)
	}
	status, _, _, raw = modelRequest(t, e, http.MethodPut, "/api/settings", `{"budget":{"max_retries":7}}`, "")
	if status != http.StatusOK || e.pending.str("report", "url") != reportURL {
		t.Fatalf("unrelated settings update = %d, URL %q: %s", status, e.pending.str("report", "url"), raw)
	}
	status, _, _, raw = modelRequest(t, e, http.MethodPut, "/api/settings", `{"report":{"url":"http://clean.example","token":"replacement-value"}}`, "")
	if status != http.StatusOK {
		t.Fatalf("replace legacy URL = %d: %s", status, raw)
	}
	encoded, err := json.Marshal(got.named("settings.changed"))
	must(t, err)
	if strings.Contains(string(encoded), password) || strings.Contains(string(encoded), customPassword) {
		t.Fatalf("settings event exposed URL credentials: %s", encoded)
	}
	secrets := settingSecrets(e.s)
	if !slices.Contains(secrets, customPassword) {
		t.Fatalf("URL password is absent from setting secrets: %v", secrets)
	}

	t.Run("environment URL", func(t *testing.T) {
		const environmentPassword = "url-value-0684"
		t.Setenv("NIGHTAGENT_MODEL_ENV_URL", urlWithPassword(t, "http://environment.example", "model-user", environmentPassword))
		environmentEngine := modelsAPIEngine(t, "models:\n  - id: env\n    kind: openai\n    url: http://saved.example\n    model: env\n")
		_, _, listed, _ := modelRequest(t, environmentEngine, http.MethodGet, "/api/models", "", "")
		item := modelResponseItem(t, listed["items"], "env")
		redacted := item["fields"].(map[string]any)["url"].(string)
		body := `{"id":"env","kind":"openai","name":"Environment","uses":[],"fields":{"url":"` + redacted + `","model":"env"}}`
		status, _, _, raw := modelRequest(t, environmentEngine, http.MethodPut, "/api/models/env", body, listed["etag"].(string))
		if status != http.StatusOK {
			t.Fatalf("update with redacted environment URL = %d: %s", status, raw)
		}
	})
}

func TestModelsChangedURLRequiresExplicitToken(t *testing.T) {
	for _, id := range []string{defaultModelID, "lab"} {
		for _, secret := range []struct {
			name  string
			token *string
		}{
			{name: "omitted"},
			{name: "masked", token: func() *string { value := maskedSecret; return &value }()},
		} {
			t.Run(id+"/"+secret.name, func(t *testing.T) {
				oldRequests, newRequests := []modelTestRequest{}, []modelTestRequest{}
				oldServer := modelTestServer(t, &oldRequests)
				newServer := modelTestServer(t, &newRequests)
				e := modelCredentialEngine(t, id, oldServer.URL)
				body := modelCredentialBody(t, id, newServer.URL, secret.token, "")
				status, _, answer, _ := modelRequest(t, e, http.MethodPost, "/api/models/test", body, "")
				if status != http.StatusConflict || answer["code"] != "credentials_required" || len(newRequests) != 0 {
					t.Fatalf("changed URL test = %d, %v, requests %v", status, answer, newRequests)
				}

				token := "saved-model-token"
				explicit := modelCredentialBody(t, id, newServer.URL, &token, "")
				status, _, tested, raw := modelRequest(t, e, http.MethodPost, "/api/models/test", explicit, "")
				testID, _ := tested["test_id"].(string)
				if status != http.StatusOK || testID == "" {
					t.Fatalf("explicit token test = %d: %s", status, raw)
				}
				body = modelCredentialBody(t, id, newServer.URL, secret.token, testID)
				status, _, answer, _ = modelRequest(t, e, http.MethodPut, "/api/models/"+id, body, modelTag(t, e))
				if status != http.StatusConflict || answer["code"] != "credentials_required" {
					t.Fatalf("changed URL save = %d, %v", status, answer)
				}
				stored, ok := e.pending.modelNamed(id)
				if !ok || stored.URL != oldServer.URL || stored.Token != token {
					t.Fatalf("saved model changed after refusal: %+v", stored)
				}
				status, _, _, raw = modelRequest(t, e, http.MethodPut, "/api/models/"+id, modelCredentialBody(t, id, newServer.URL, &token, testID), modelTag(t, e))
				if status != http.StatusOK {
					t.Fatalf("explicit token save = %d: %s", status, raw)
				}
				stored, ok = e.pending.modelNamed(id)
				if !ok || stored.URL != newServer.URL || stored.Token != token {
					t.Fatalf("saved model after explicit token = %+v", stored)
				}
			})
		}
	}
}

func TestModelsChangedURLAllowsExplicitEmptyToken(t *testing.T) {
	for _, id := range []string{defaultModelID, "lab"} {
		t.Run(id, func(t *testing.T) {
			oldRequests, newRequests := []modelTestRequest{}, []modelTestRequest{}
			oldServer := modelTestServer(t, &oldRequests)
			newServer := modelTestServer(t, &newRequests)
			e := modelCredentialEngine(t, id, oldServer.URL)
			empty := ""
			body := modelCredentialBody(t, id, newServer.URL, &empty, "")
			status, _, answer, raw := modelRequest(t, e, http.MethodPost, "/api/models/test", body, "")
			testID, _ := answer["test_id"].(string)
			if status != http.StatusOK || testID == "" {
				t.Fatalf("empty token test = %d: %s", status, raw)
			}
			for _, request := range newRequests {
				if request.Authorization != "" {
					t.Fatalf("empty token sent authorization %q", request.Authorization)
				}
			}
			body = modelCredentialBody(t, id, newServer.URL, &empty, testID)
			status, _, _, raw = modelRequest(t, e, http.MethodPut, "/api/models/"+id, body, modelTag(t, e))
			if status != http.StatusOK {
				t.Fatalf("empty token save = %d: %s", status, raw)
			}
			stored, ok := e.pending.modelNamed(id)
			if !ok || stored.URL != newServer.URL || stored.Token != "" {
				t.Fatalf("saved model = %+v", stored)
			}
		})
	}
}

func TestModelsUnchangedURLOmittedToken(t *testing.T) {
	for _, id := range []string{defaultModelID, "lab"} {
		t.Run(id, func(t *testing.T) {
			requests := []modelTestRequest{}
			server := modelTestServer(t, &requests)
			e := modelCredentialEngine(t, id, server.URL)
			body := modelCredentialBody(t, id, server.URL, nil, "")
			status, _, answer, raw := modelRequest(t, e, http.MethodPost, "/api/models/test", body, "")
			if status != http.StatusOK || answer["test_id"] == nil {
				t.Fatalf("unchanged URL test = %d: %s", status, raw)
			}
			for _, request := range requests {
				if request.Authorization != "Bearer saved-model-token" {
					t.Fatalf("retained token authorization = %q", request.Authorization)
				}
			}
			status, _, _, raw = modelRequest(t, e, http.MethodPut, "/api/models/"+id, body, modelTag(t, e))
			if status != http.StatusOK {
				t.Fatalf("unchanged URL save = %d: %s", status, raw)
			}
			stored, ok := e.pending.modelNamed(id)
			if !ok || stored.URL != server.URL || stored.Token != "saved-model-token" {
				t.Fatalf("saved model = %+v", stored)
			}
		})
	}
}

func TestModelsAPI(t *testing.T) {
	requests := []modelTestRequest{}
	server := modelTestServer(t, &requests)
	e := modelsAPIEngine(t, `budget:
  max_retries: 3
report:
  url: `+server.URL+`
  model: built-in
  token: built-in-model-token
models:
  - id: default
    name: Built in
    uses: [report, logs]
sources:
  - id: default
    priority: 40
`)
	gotEvents := captureEvents(t)

	status, header, list, raw := modelRequest(t, e, http.MethodGet, "/api/models", "", "")
	tag, _ := list["etag"].(string)
	if status != http.StatusOK || tag == "" || header.Get("ETag") != tag || list["saved_in"] != e.s.file {
		t.Fatalf("list answered %d with ETag %q/%q: %s", status, header.Get("ETag"), tag, raw)
	}
	defaultItem := modelResponseItem(t, list["items"], defaultModelID)
	fields, _ := defaultItem["fields"].(map[string]any)
	if defaultItem["builtin"] != true || defaultItem["name"] != "Built in" || fields["token"] != maskedSecret || fields["model"] != "built-in" {
		t.Fatalf("built-in model = %v", defaultItem)
	}
	if kinds, _ := list["kinds"].([]any); len(kinds) != 1 || kinds[0].(map[string]any)["name"] != "openai" {
		t.Fatalf("kinds = %v", list["kinds"])
	}
	if uses, _ := list["uses"].([]any); len(uses) != 4 || uses[3].(map[string]any)["name"] != "mcp" || uses[2].(map[string]any)["name"] != "settings" || uses[2].(map[string]any)["label"] != "Settings assistant" {
		t.Fatalf("uses = %v", list["uses"])
	}

	body := `{"id":"night-qwen","kind":"openai","name":"Night Qwen","uses":["logs"],"fields":{"url":"` + server.URL + `","model":"qwen/qwen3","token":"new-model-token","context_window":32000,"reserved_output":2048,"reasoning_effort":"medium","temperature":0.3,"request_timeout":"40s","chars_per_token":2.7}}`
	if status, _, answer, _ := modelRequest(t, e, http.MethodPost, "/api/models", body, ""); status != http.StatusPreconditionRequired || answer["code"] != "precondition_required" {
		t.Fatalf("create without If-Match = %d, %v", status, answer)
	}
	if status, _, answer, _ := modelRequest(t, e, http.MethodPost, "/api/models", body, `"stale"`); status != http.StatusPreconditionFailed || answer["code"] != "revision_changed" {
		t.Fatalf("create with stale If-Match = %d, %v", status, answer)
	}
	if status, _, answer, _ := modelRequest(t, e, http.MethodPost, "/api/models", body, tag); status != http.StatusConflict || answer["code"] != "model_test_required" {
		t.Fatalf("untested create = %d, %v", status, answer)
	}
	body = testModelBody(t, e, body)
	status, _, created, raw := modelRequest(t, e, http.MethodPost, "/api/models", body, tag)
	newTag, _ := created["etag"].(string)
	createdItem, _ := created["item"].(map[string]any)
	if status != http.StatusCreated || newTag == "" || newTag == tag || createdItem["fields"].(map[string]any)["token"] != maskedSecret {
		t.Fatalf("create answered %d: %s", status, raw)
	}
	moved, _ := created["moved"].([]any)
	if len(moved) != 1 || moved[0].(map[string]any)["use"] != "logs" || moved[0].(map[string]any)["from"] != defaultModelID {
		t.Fatalf("moved = %v", created["moved"])
	}
	if got := modelResponseItem(t, created["items"], defaultModelID)["uses"].([]any); len(got) != 1 || got[0] != "report" {
		t.Fatalf("built-in uses after move = %v", got)
	}

	update := `{"id":"night-qwen","kind":"openai","name":"Renamed","uses":["logs"],"fields":{"url":"` + server.URL + `","model":"qwen/qwen3","token":"` + maskedSecret + `","context_window":48000,"reserved_output":3072,"reasoning_effort":"low","temperature":0.5,"request_timeout":"50s","chars_per_token":3.1}}`
	status, _, replaced, raw := modelRequest(t, e, http.MethodPut, "/api/models/night-qwen", update, newTag)
	newTag, _ = replaced["etag"].(string)
	if status != http.StatusOK || replaced["item"].(map[string]any)["name"] != "Renamed" {
		t.Fatalf("replace answered %d: %s", status, raw)
	}
	content, err := os.ReadFile(e.s.file)
	must(t, err)
	for _, text := range []string{"models:", "sources:", "max_retries: 3", "new-model-token"} {
		if !strings.Contains(string(content), text) {
			t.Errorf("saved file lacks %q:\n%s", text, content)
		}
	}
	if strings.Contains(string(content), maskedSecret) {
		t.Fatalf("saved file contains the mask:\n%s", content)
	}

	status, _, deleted, raw := modelRequest(t, e, http.MethodDelete, "/api/models/night-qwen", `{}`, newTag)
	if status != http.StatusOK || deleted["etag"] == newTag || len(deleted["moved"].([]any)) != 0 {
		t.Fatalf("delete answered %d: %s", status, raw)
	}
	if _, ok := e.s.modelFor("logs"); ok {
		t.Fatal("deleted Activity inquiry model remains assigned")
	}

	records := gotEvents.named("settings.changed")
	encoded, err := json.Marshal(records)
	must(t, err)
	if len(records) != 3 || strings.Contains(string(encoded), "new-model-token") || !strings.Contains(string(encoded), "models.night-qwen.token") || !strings.Contains(string(encoded), "[hidden]") {
		t.Fatalf("settings.changed records = %s", encoded)
	}
}

func TestModelsAPIErrors(t *testing.T) {
	requests := []modelTestRequest{}
	server := modelTestServer(t, &requests)
	e := modelsAPIEngine(t, "models:\n  - id: lab\n    kind: openai\n    url: "+server.URL+"\n    model: lab\n    token: saved-model-token\n")
	_, _, list, _ := modelRequest(t, e, http.MethodGet, "/api/models", "", "")
	tag := list["etag"].(string)
	if item := modelResponseItem(t, list["items"], "lab"); item["uses"] == nil {
		t.Fatalf("unassigned model uses = %v", item["uses"])
	}

	changed := `{"id":"lab","kind":"openai","name":"Lab","uses":[],"fields":{"url":"` + server.URL + `","model":"changed","token":"` + maskedSecret + `"}}`
	if status, _, answer, _ := modelRequest(t, e, http.MethodPut, "/api/models/lab", changed, tag); status != http.StatusConflict || answer["code"] != "model_test_required" {
		t.Fatalf("changed connection = %d, %v", status, answer)
	}
	mismatch := strings.Replace(changed, `"id":"lab"`, `"id":"other"`, 1)
	if status, _, answer, _ := modelRequest(t, e, http.MethodPut, "/api/models/lab", mismatch, tag); status != http.StatusConflict || answer["code"] != "id_mismatch" {
		t.Fatalf("ID mismatch = %d, %v", status, answer)
	}
	wrongKind := strings.Replace(changed, `"kind":"openai"`, `"kind":"missing"`, 1)
	if status, _, answer, _ := modelRequest(t, e, http.MethodPut, "/api/models/lab", wrongKind, tag); status != http.StatusConflict || answer["code"] != "kind_changed" {
		t.Fatalf("kind change = %d, %v", status, answer)
	}
	if status, _, answer, _ := modelRequest(t, e, http.MethodDelete, "/api/models/missing", `{}`, tag); status != http.StatusNotFound || answer["code"] != "not_found" {
		t.Fatalf("missing delete = %d, %v", status, answer)
	}
}

func TestModelsAPITestPassRequired(t *testing.T) {
	requests := []modelTestRequest{}
	server := modelTestServer(t, &requests)
	e := modelsAPIEngine(t, "")
	body := `{"id":"lab","kind":"openai","name":"Lab","uses":["report"],"fields":{"url":"` + server.URL + `","model":"lab","token":"test-pass-model-token"}}`
	tag := modelTag(t, e)
	if status, _, answer, _ := modelRequest(t, e, http.MethodPost, "/api/models", body, tag); status != http.StatusConflict || answer["code"] != "model_test_required" {
		t.Fatalf("untested create = %d, %v", status, answer)
	}
	tested := testModelBody(t, e, body)
	mismatch := strings.Replace(tested, `"model":"lab"`, `"model":"other"`, 1)
	if status, _, answer, _ := modelRequest(t, e, http.MethodPost, "/api/models", mismatch, tag); status != http.StatusConflict || answer["code"] != "model_test_required" {
		t.Fatalf("mismatched pass = %d, %v", status, answer)
	}

	now := sourceTestNow
	base := now()
	sourceTestNow = func() time.Time { return base.Add(sourceTestTTL) }
	t.Cleanup(func() { sourceTestNow = now })
	if status, _, answer, _ := modelRequest(t, e, http.MethodPost, "/api/models", tested, tag); status != http.StatusConflict || answer["code"] != "model_test_required" {
		t.Fatalf("expired pass = %d, %v", status, answer)
	}
	sourceTestNow = now

	tested = testModelBody(t, e, body)
	var value map[string]any
	must(t, json.Unmarshal([]byte(tested), &value))
	testID := value["test_id"].(string)
	status, _, created, raw := modelRequest(t, e, http.MethodPost, "/api/models", tested, tag)
	if status != http.StatusCreated {
		t.Fatalf("tested create = %d: %s", status, raw)
	}
	status, _, removed, raw := modelRequest(t, e, http.MethodDelete, "/api/models/lab", `{}`, created["etag"].(string))
	if status != http.StatusOK {
		t.Fatalf("delete = %d: %s", status, raw)
	}
	replayed := bodyWithTestID(t, body, testID)
	if status, _, answer, _ := modelRequest(t, e, http.MethodPost, "/api/models", replayed, removed["etag"].(string)); status != http.StatusConflict || answer["code"] != "model_test_required" {
		t.Fatalf("replayed pass = %d, %v", status, answer)
	}

	other := modelsAPIEngine(t, "")
	if status, _, answer, _ := modelRequest(t, other, http.MethodPost, "/api/models", tested, modelTag(t, other)); status != http.StatusConflict || answer["code"] != "model_test_required" {
		t.Fatalf("pass after restart = %d, %v", status, answer)
	}
}

func bodyWithTestID(t *testing.T, body, testID string) string {
	t.Helper()
	var value map[string]any
	must(t, json.Unmarshal([]byte(body), &value))
	value["test_id"] = testID
	encoded, err := json.Marshal(value)
	must(t, err)
	return string(encoded)
}

func TestModelsAPIBuiltin(t *testing.T) {
	requests := []modelTestRequest{}
	oldServer := modelTestServer(t, &requests)
	newRequests := []modelTestRequest{}
	newServer := modelTestServer(t, &newRequests)
	e := modelsAPIEngine(t, "report:\n  url: "+oldServer.URL+"\n  model: old-built-in\n  token: old-built-in-token\n")
	body := `{"id":"default","kind":"openai","name":"Primary","uses":["report"],"fields":{"url":"` + newServer.URL + `","model":"new-built-in","token":"new-built-in-token","context_window":36000,"reserved_output":2500,"reasoning_effort":"medium","temperature":0.45,"request_timeout":"55s","chars_per_token":2.8}}`
	body = testModelBody(t, e, body)
	status, _, answer, raw := modelRequest(t, e, http.MethodPut, "/api/models/default", body, modelTag(t, e))
	if status != http.StatusOK {
		t.Fatalf("replace built-in = %d: %s", status, raw)
	}
	item, _ := answer["item"].(map[string]any)
	if item["builtin"] != true || item["name"] != "Primary" || item["fields"].(map[string]any)["model"] != "new-built-in" {
		t.Fatalf("built-in item = %v", item)
	}
	if e.s.str("report", "url") != newServer.URL || e.s.str("report", "model") != "new-built-in" || e.s.str("report", "token") != "new-built-in-token" || e.s.integer("report", "context_window") != 36000 {
		t.Fatalf("report settings = %v", e.s.values["report"])
	}
	status, _, deleted, raw := modelRequest(t, e, http.MethodDelete, "/api/models/default", `{}`, answer["etag"].(string))
	if status != http.StatusOK || len(deleted["items"].([]any)) != 0 {
		t.Fatalf("delete built-in = %d: %s", status, raw)
	}
	if e.s.str("report", "url") != "" || e.s.str("report", "model") != "" || e.s.str("report", "token") != "" || e.s.integer("report", "context_window") != 36000 {
		t.Fatalf("report settings after delete = %v", e.s.values["report"])
	}
}

func TestModelsAPITestMasksToken(t *testing.T) {
	const token = "draft-model-token-8842"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"token `+token+` was refused"}}`)
	}))
	t.Cleanup(server.Close)
	e := modelsAPIEngine(t, "")
	records := captureEvents(t)
	body := `{"id":"lab","kind":"openai","name":"Lab","uses":["report"],"fields":{"url":"` + server.URL + `","model":"lab","token":"` + token + `"}}`
	status, _, answer, raw := modelRequest(t, e, http.MethodPost, "/api/models/test", body, "")
	if status != http.StatusOK || answer["ok"] != false || answer["test_id"] != nil || strings.Contains(raw, token) || strings.Contains(raw, "HTTP") {
		t.Fatalf("failed test = %d: %s", status, raw)
	}
	encoded, err := json.Marshal(records.named("model.test_failed"))
	must(t, err)
	if strings.Contains(string(encoded), token) || strings.Contains(string(encoded), "HTTP") {
		t.Fatalf("failed test record = %s", encoded)
	}
}

func TestModelsAPIEnvironment(t *testing.T) {
	t.Setenv("NIGHTAGENT_MODEL_LAB_URL", "http://environment.example")
	t.Setenv("NIGHTAGENT_MODEL_LAB_TOKEN", "environment-model-token")
	e := modelsAPIEngine(t, `models:
  - id: lab
    kind: openai
    url: http://saved.example
    model: lab
    token: saved-model-token
`)
	_, _, list, _ := modelRequest(t, e, http.MethodGet, "/api/models", "", "")
	tag := list["etag"].(string)
	item := modelResponseItem(t, list["items"], "lab")
	environment := item["environment"].(map[string]any)
	fields := item["fields"].(map[string]any)
	if fields["url"] != "http://environment.example" || fields["token"] != maskedSecret || environment["url"] != "NIGHTAGENT_MODEL_LAB_URL" || environment["token"] != "NIGHTAGENT_MODEL_LAB_TOKEN" {
		t.Fatalf("environment model = %v", item)
	}
	update := `{"id":"lab","kind":"openai","name":"Lab","uses":[],"fields":{"url":"http://typed.example","model":"lab","token":"typed-model-token"}}`
	status, _, _, raw := modelRequest(t, e, http.MethodPut, "/api/models/lab", update, tag)
	if status != http.StatusOK {
		t.Fatalf("environment-locked update = %d: %s", status, raw)
	}
	content, err := os.ReadFile(e.s.file)
	must(t, err)
	if !strings.Contains(string(content), "http://saved.example") || !strings.Contains(string(content), "saved-model-token") || strings.Contains(string(content), "typed") {
		t.Fatalf("environment update changed locked values:\n%s", content)
	}
	if status, _, answer, _ := modelRequest(t, e, http.MethodDelete, "/api/models/lab", `{}`, modelTag(t, e)); status != http.StatusConflict || answer["code"] != "locked_by_environment" {
		t.Fatalf("environment-locked delete = %d, %v", status, answer)
	}

	t.Setenv("VLLM_URL", "http://default.example")
	defaultEngine := modelsAPIEngine(t, "report:\n  url: http://saved.example\n  model: built-in\n")
	if status, _, answer, _ := modelRequest(t, defaultEngine, http.MethodDelete, "/api/models/default", `{}`, modelTag(t, defaultEngine)); status != http.StatusConflict || answer["code"] != "locked_by_environment" {
		t.Fatalf("environment-locked built-in delete = %d, %v", status, answer)
	}
}

func modelTag(t *testing.T, e *engine) string {
	t.Helper()
	_, _, list, _ := modelRequest(t, e, http.MethodGet, "/api/models", "", "")
	return list["etag"].(string)
}

func TestModelsAPIRestart(t *testing.T) {
	e := modelsAPIEngine(t, "models:\n  - id: lab\n    kind: openai\n    url: http://lab.example\n    model: lab\n    token: restart-model-token\n")
	before := modelTag(t, e)
	if again := modelsETag(e.pending); again != before {
		t.Fatalf("tag changed by itself: %s to %s", before, again)
	}
	saved := modelsETagKey
	t.Cleanup(func() { modelsETagKey = saved })
	modelsETagKey = newModelsETagKey()
	if modelsETag(e.pending) == before {
		t.Fatal("tag survived a restart")
	}
	if status, _, answer, _ := modelRequest(t, e, http.MethodDelete, "/api/models/lab", `{}`, before); status != http.StatusPreconditionFailed || answer["code"] != "revision_changed" {
		t.Fatalf("pre-restart tag = %d, %v", status, answer)
	}
}

func TestModelsAPIPreservesSettings(t *testing.T) {
	requests := []modelTestRequest{}
	server := modelTestServer(t, &requests)
	e := modelsAPIEngine(t, "budget:\n  max_retries: 2\nsources:\n  - id: default\n    priority: 35\n")
	body := `{"id":"lab","kind":"openai","name":"Lab","uses":["report"],"fields":{"url":"` + server.URL + `","model":"lab","token":"preserve-model-token"}}`
	body = testModelBody(t, e, body)
	status, _, _, raw := modelRequest(t, e, http.MethodPost, "/api/models", body, modelTag(t, e))
	if status != http.StatusCreated {
		t.Fatalf("create = %d: %s", status, raw)
	}
	reloaded, err := loadSettings(e.s.file)
	must(t, err)
	if reloaded.integer("budget", "max_retries") != 2 || len(reloaded.storedSources) != 1 || len(reloaded.storedModels) != 1 {
		t.Fatalf("reloaded settings = %+v, sources %v, models %v", reloaded.values["budget"], reloaded.storedSources, reloaded.storedModels)
	}
}

func TestSettingsAPIPreservesModels(t *testing.T) {
	e := modelsAPIEngine(t, "models:\n  - id: lab\n    kind: openai\n    url: http://lab.example\n    model: lab\n    token: preserve-model-token\n")
	status, _, _, raw := modelRequest(t, e, http.MethodPut, "/api/settings", `{"budget":{"max_retries":7}}`, "")
	if status != http.StatusOK {
		t.Fatalf("settings save = %d: %s", status, raw)
	}
	content, err := os.ReadFile(e.s.file)
	must(t, err)
	if !strings.Contains(string(content), "models:") || !strings.Contains(string(content), "preserve-model-token") {
		t.Fatalf("settings save lost models:\n%s", content)
	}
}

func TestSourceAPIPreservesModels(t *testing.T) {
	e := modelsAPIEngine(t, `models:
  - id: lab
    kind: openai
    url: http://lab.example
    model: lab
    token: preserve-model-token
sources:
  - id: default
    name: Before
`)
	_, _, sources, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
	body := `{"id":"default","kind":"folder","name":"After","enabled":true,"priority":50,"timeout":"30s","fields":{}}`
	status, _, _, raw := sourceRequest(t, e, http.MethodPut, "/api/sources/default", body, sources["etag"].(string))
	if status != http.StatusOK {
		t.Fatalf("source save = %d: %s", status, raw)
	}
	content, err := os.ReadFile(e.s.file)
	must(t, err)
	if !strings.Contains(string(content), "models:") || !strings.Contains(string(content), "preserve-model-token") {
		t.Fatalf("source save lost models:\n%s", content)
	}
}

func TestModelsAPISaveFailureAtomic(t *testing.T) {
	e := modelsAPIEngine(t, "models:\n  - id: lab\n    kind: openai\n    name: Before\n    url: http://lab.example\n    model: lab\n")
	beforeFile, err := os.ReadFile(e.s.file)
	must(t, err)
	beforeSettings, beforePending := e.s, e.pending
	savedWriter := writeModelSettings
	writeModelSettings = func(path string, _ config, _, _ []map[string]any) error {
		if err := os.WriteFile(path, []byte("partial write"), 0600); err != nil {
			return err
		}
		return errors.New("write failed")
	}
	t.Cleanup(func() { writeModelSettings = savedWriter })
	body := `{"id":"lab","kind":"openai","name":"After","uses":[],"fields":{"url":"http://lab.example","model":"lab"}}`
	status, _, _, _ := modelRequest(t, e, http.MethodPut, "/api/models/lab", body, modelTag(t, e))
	if status != http.StatusInternalServerError {
		t.Fatalf("failed save answered %d", status)
	}
	afterFile, err := os.ReadFile(e.s.file)
	must(t, err)
	if string(afterFile) != string(beforeFile) || e.s != beforeSettings || e.pending != beforePending {
		t.Fatalf("failed save changed file or settings:\n%s", afterFile)
	}
}
