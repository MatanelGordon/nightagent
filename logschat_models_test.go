package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func modelsWithTemplate(t *testing.T, text string) *engine {
	t.Helper()
	cwd, err := os.Getwd()
	must(t, err)
	return modelsAPIEngine(t, text+"logs:\n  chat_template: "+filepath.Join(cwd, "templates", "logs-chat.txt")+"\n")
}

func TestModelUseRequests(t *testing.T) {
	reportRequests, logsRequests := []modelTestRequest{}, []modelTestRequest{}
	reportServer := modelTestServer(t, &reportRequests)
	logsServer := modelTestServer(t, &logsRequests)
	e := modelsWithTemplate(t, `models:
  - id: report-model
    kind: openai
    url: `+reportServer.URL+`/v1
    model: report-id
    token: report-model-token
    context_window: 30000
    reserved_output: 1200
    reasoning_effort: low
    temperature: 0.4
    request_timeout: 30s
    chars_per_token: 2.5
    uses: [report]
  - id: logs-model
    kind: openai
    url: `+logsServer.URL+`/v1
    model: logs-id
    token: logs-model-token
    context_window: 20000
    reserved_output: 2400
    reasoning_effort: high
    temperature: 0.6
    request_timeout: 35s
    chars_per_token: 2.2
    uses: [logs]
`)

	report, ok := e.s.modelFor("report")
	if !ok {
		t.Fatal("Report generation has no model")
	}
	client := newModelClient(report)
	answer, err := client.ask(context.Background(), "report", "Make the report")
	client.client.CloseIdleConnections()
	if err != nil || answer != "NIGHTAGENT_OK" {
		t.Fatalf("report call = %q, %v", answer, err)
	}
	if len(reportRequests) != 1 {
		t.Fatalf("report requests = %+v", reportRequests)
	}
	assertModelRequest(t, reportRequests[0], "report-model-token", "report-id", 1200, 0.4, "low")

	response := chatTestPost(t, e, chatTestAsk("action", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("logs call = %d: %s", response.Code, response.Body)
	}
	if len(logsRequests) < 2 {
		t.Fatalf("logs requests = %+v", logsRequests)
	}
	completion := logsRequests[len(logsRequests)-1]
	assertModelRequest(t, completion, "logs-model-token", "logs-id", 2400, 0, "high")
}

func TestReportUsesAssignedModel(t *testing.T) {
	base := testSettings(t, nil)
	stored := cloneConfig(base.stored)
	stored["report"]["url"] = "http://wrong.internal"
	stored["report"]["model"] = "wrong-model"
	models := []map[string]any{{
		"id": "selected", "kind": "openai", "url": "http://fake.internal", "model": "selected-report",
		"context_window": 3000, "reserved_output": 350, "uses": []string{"report"},
	}}
	s, err := effectiveWith(base.file, stored, base.contextSet, base.storedSources, models)
	must(t, err)
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	e := engineFor(t, s)
	id := startTest(t, e)
	run := finish(t, e, id, func(run *run) bool { return ended(run) && run.Steps[0].Report == "ready" })
	page, err := os.ReadFile(filepath.Join(s.folder("responses"), id, outputName(run.Steps[0].Name, ".html")))
	must(t, err)
	if !strings.Contains(string(page), "selected-report") || strings.Contains(string(page), "wrong-model") {
		t.Fatalf("report page used the wrong model: %s", page)
	}
}

func assertModelRequest(t *testing.T, request modelTestRequest, token, model string, maxTokens int, temperature float64, effort string) {
	t.Helper()
	if request.Path != "/v1/chat/completions" || request.Authorization != "Bearer "+token || request.Body["model"] != model || request.Body["max_tokens"] != float64(maxTokens) {
		t.Fatalf("model request = %+v", request)
	}
	if got, _ := request.Body["temperature"].(float64); got != temperature {
		t.Fatalf("temperature = %v, want %v in %+v", got, temperature, request)
	}
	if request.Body["reasoning_effort"] != effort {
		t.Fatalf("reasoning effort = %v, want %s", request.Body["reasoning_effort"], effort)
	}
}

func TestModelUseLimits(t *testing.T) {
	e := modelsWithTemplate(t, `models:
  - id: report
    kind: openai
    url: http://report.example
    model: report
    context_window: 64000
    reserved_output: 4096
    chars_per_token: 3
    uses: [report]
  - id: logs
    kind: openai
    url: http://logs.example
    model: logs
    context_window: 10000
    reserved_output: 1800
    chars_per_token: 2
    uses: [logs]
`)
	s := e.s
	info := logChatStatus(s)
	if !info.Ready || info.Model != "logs" || info.Host != "logs.example" || info.Context != 10000 || info.Reply != 1800 || info.Limit != 8000 || info.CharsPerToken != 2 {
		t.Fatalf("chat info = %+v", info)
	}
}

func TestLogChatNoModel(t *testing.T) {
	e := modelsWithTemplate(t, `report:
  url: http://built-in.example
  model: built-in
models:
  - id: default
    uses: [report]
`)
	info := logChatStatus(e.s)
	const reason = "Choose a model for Activity inquiry in Settings › LLM models."
	if info.Ready || info.Code != "no_model" || info.Reason != reason || info.Context != 0 || info.Reply != 0 || info.Limit != 0 {
		t.Fatalf("chat status = %+v", info)
	}
	response := chatTestPost(t, e, chatTestAsk("action", nil))
	if reply := chatTestDecode(t, response); response.Code != http.StatusServiceUnavailable || reply.Error != reason || reply.Code != "no_model" {
		t.Fatalf("chat call = %d: %s", response.Code, response.Body)
	}
}

func TestLogChatOldConfigCompatibility(t *testing.T) {
	requests := []modelTestRequest{}
	server := modelTestServer(t, &requests)
	e := modelsWithTemplate(t, "report:\n  url: "+server.URL+"\n  model: old-model\n  token: old-model-token\n")
	model := newReportModel(e.s)
	answer, err := model.ask(context.Background(), "report", "Make the report")
	model.client.CloseIdleConnections()
	if err != nil || answer != "NIGHTAGENT_OK" {
		t.Fatalf("old report call = %q, %v", answer, err)
	}
	info := logChatStatus(e.s)
	if !info.Ready || info.Code != "" || info.Model != "old-model" {
		t.Fatalf("old chat status = %+v", info)
	}
	response := chatTestPost(t, e, chatTestAsk("action", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("old chat call = %d: %s", response.Code, response.Body)
	}
	if len(requests) < 3 || requests[len(requests)-1].Authorization != "Bearer old-model-token" || requests[len(requests)-1].Body["model"] != "old-model" {
		t.Fatalf("old chat requests = %+v", requests)
	}
}

func TestLogChatOldEnvironmentCompatibility(t *testing.T) {
	requests := []modelTestRequest{}
	server := modelTestServer(t, &requests)
	t.Setenv("VLLM_URL", server.URL)
	t.Setenv("VLLM_MODEL", "environment-model")
	t.Setenv("VLLM_TOKEN", "environment-model-token")
	e := modelsWithTemplate(t, "")

	model := newReportModel(e.s)
	answer, err := model.ask(context.Background(), "report", "Make the report")
	model.client.CloseIdleConnections()
	if err != nil || answer != "NIGHTAGENT_OK" {
		t.Fatalf("environment report call = %q, %v", answer, err)
	}
	response := chatTestPost(t, e, chatTestAsk("action", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("environment chat call = %d: %s", response.Code, response.Body)
	}
	if len(requests) < 3 || requests[len(requests)-1].Authorization != "Bearer environment-model-token" || requests[len(requests)-1].Body["model"] != "environment-model" {
		t.Fatalf("environment model requests = %+v", requests)
	}
}

func TestReportModelChecks(t *testing.T) {
	reportRequests, defaultRequests := []modelTestRequest{}, []modelTestRequest{}
	reportServer := modelTestServer(t, &reportRequests)
	defaultServer := modelTestServer(t, &defaultRequests)
	e := modelsAPIEngine(t, `report:
  url: `+defaultServer.URL+`
  model: built-in
models:
  - id: custom
    kind: openai
    url: `+reportServer.URL+`
    model: report-check
    token: report-check-token
    uses: [report]
`)
	status, _, answer, raw := modelRequest(t, e, http.MethodPost, "/api/test/vllm", `{}`, "")
	if status != http.StatusOK || answer["model"] != "report-check" {
		t.Fatalf("legacy test endpoint = %d: %s", status, raw)
	}
	if len(reportRequests) != 1 || len(defaultRequests) != 0 {
		t.Fatalf("report requests %v, default requests %v", reportRequests, defaultRequests)
	}
	if reportRequests[0].Authorization != "Bearer report-check-token" {
		t.Fatalf("authorization = %q", reportRequests[0].Authorization)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := testModel(ctx, e.s)
	if err != nil || out != "NIGHTAGENT_OK" || len(reportRequests) != 2 {
		t.Fatalf("model health check = %q, %v; requests %d", out, err, len(reportRequests))
	}
}

func TestModelSettingsChangedMasking(t *testing.T) {
	requests := []modelTestRequest{}
	server := modelTestServer(t, &requests)
	e := modelsAPIEngine(t, "")
	records := captureEvents(t)
	body := `{"id":"lab","kind":"openai","name":"Lab","uses":["report"],"fields":{"url":"` + server.URL + `","model":"lab","token":"settings-record-model-token"}}`
	body = testModelBody(t, e, body)
	status, _, _, raw := modelRequest(t, e, http.MethodPost, "/api/models", body, modelTag(t, e))
	if status != http.StatusCreated {
		t.Fatalf("create = %d: %s", status, raw)
	}
	encoded, err := json.Marshal(records.named("settings.changed"))
	must(t, err)
	if strings.Contains(string(encoded), "settings-record-model-token") || !strings.Contains(string(encoded), "[hidden]") {
		t.Fatalf("settings record = %s", encoded)
	}
}
