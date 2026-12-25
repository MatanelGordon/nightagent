package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var _ = registerEventLines(
	"settings.assist_asked info slot request_chars changes rejected keys duration_ms",
	"settings.assist_failed warn slot request_chars kind status?",
)

var _ = addEventCases(
	eventCase{event: "settings.assist_asked", cause: assistAskedCase},
	eventCase{event: "settings.assist_failed", variant: "model_error", cause: assistFailedCase(http.StatusInternalServerError, "model_error")},
	eventCase{event: "settings.assist_failed", variant: "bad_answer", cause: assistFailedCase(http.StatusOK, "bad_answer")},
)

// assistStandIn is a model server that answers each call with the next text of
// the test, and keeps what it was sent.
type assistStandIn struct {
	mu       sync.Mutex
	server   *httptest.Server
	requests []modelTestRequest
	answer   func(call int, body map[string]any) (status int, text string)
	refusal  string // the message of a status that is not 200
}

func newAssistStandIn(t *testing.T, answer func(call int, body map[string]any) (int, string)) *assistStandIn {
	t.Helper()
	stand := &assistStandIn{answer: answer}
	stand.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		stand.mu.Lock()
		stand.requests = append(stand.requests, modelTestRequest{Path: r.URL.Path, Authorization: r.Header.Get("Authorization"), Body: body})
		call := len(stand.requests)
		stand.mu.Unlock()
		status, text := stand.answer(call, body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status != http.StatusOK {
			message := stand.refusal
			if message == "" {
				message = "the stand-in failed"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": message}})
			return
		}
		encoded, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": text}, "finish_reason": "stop"}}, "usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5}})
		_, _ = w.Write(encoded)
	}))
	t.Cleanup(stand.server.Close)
	return stand
}

func (s *assistStandIn) calls() []modelTestRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]modelTestRequest{}, s.requests...)
}

// assistAnswers makes a stand-in that always gives this answer as JSON text.
func assistAnswers(t *testing.T, answer any) *assistStandIn {
	t.Helper()
	text, ok := answer.(string)
	if !ok {
		encoded, err := json.Marshal(answer)
		must(t, err)
		text = string(encoded)
	}
	return newAssistStandIn(t, func(int, map[string]any) (int, string) { return http.StatusOK, text })
}

const assistToken = "assist-model-token-4711"

// assistEngine is a service whose Settings assistant model is this stand-in.
func assistEngine(t *testing.T, url string, extra func(config)) *engine {
	t.Helper()
	cwd, err := os.Getwd()
	must(t, err)
	s := testSettings(t, func(c config) {
		c["report"]["url"] = url
		c["report"]["token"] = assistToken
		c["report"]["context_window"] = 64000
		c["report"]["reserved_output"] = 4096
		c["assistant"]["template"] = filepath.Join(cwd, "templates", "settings_assistant.txt")
		c["server"]["password"] = "assist-server-password"
		c["server"]["username"] = "owner"
		c["schedule"]["days"] = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday"}
		c["schedule"]["start"] = "17:00"
		c["schedule"]["stop_after"] = "07:30"
		if extra != nil {
			extra(c)
		}
	})
	return idleEngine(t, s)
}

type assistReply struct {
	Changes  []assistChange   `json:"changes"`
	Rejected []assistRejected `json:"rejected"`
	Note     string           `json:"note"`
	Model    string           `json:"model"`
	Error    string           `json:"error"`
	Code     string           `json:"code"`
}

func assistCall(t *testing.T, e *engine, body any) (int, assistReply) {
	t.Helper()
	text, ok := body.(string)
	if !ok {
		encoded, err := json.Marshal(body)
		must(t, err)
		text = string(encoded)
	}
	response := assistSend(e, http.MethodPost, text)
	var reply assistReply
	_ = json.Unmarshal(response.Body.Bytes(), &reply)
	return response.Code, reply
}

// assistSend is a call of the owner, who has logged in.
func assistSend(e *engine, method, body string) *httptest.ResponseRecorder {
	return send(e, method, "/api/settings/assist", body, func(r *http.Request) { r.SetBasicAuth("owner", "assist-server-password") })
}

func (r assistReply) rejection(key string) (assistRejected, bool) {
	for _, item := range r.Rejected {
		if item.Key == key {
			return item, true
		}
	}
	return assistRejected{}, false
}

func (r assistReply) change(key string) (assistChange, bool) {
	for _, item := range r.Changes {
		if item.Key == key {
			return item, true
		}
	}
	return assistChange{}, false
}

func TestSettingsAssistProposesAndSavesNothing(t *testing.T) {
	stand := assistAnswers(t, map[string]any{
		"changes": []any{
			map[string]any{"key": "schedule.days", "value": []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}, "reason": "every day"},
			map[string]any{"key": "schedule.start", "value": "22:00", "reason": "from ten at night"},
			map[string]any{"key": "schedule.stop_after", "value": "06:00", "reason": "to six, the next day"},
			map[string]any{"key": "budget.max_retries", "value": 5, "reason": "retry"},
		},
		"note": "Check the time zone.",
	})
	e := assistEngine(t, stand.server.URL, nil)
	before, err := os.ReadFile(e.s.file)
	if err != nil && !os.IsNotExist(err) {
		must(t, err)
	}
	status, reply := assistCall(t, e, map[string]any{"request": "Run every day from 10pm to 6am and retry 5 times", "section": "schedule"})
	if status != http.StatusOK || len(reply.Changes) != 4 || len(reply.Rejected) != 0 || reply.Note != "Check the time zone." {
		t.Fatalf("answer %d: %+v", status, reply)
	}
	days, _ := reply.change("schedule.days")
	if fmt.Sprint(days.Value) != "[Sunday Monday Tuesday Wednesday Thursday Friday Saturday]" {
		t.Errorf("days = %v", days.Value)
	}
	if retries, _ := reply.change("budget.max_retries"); retries.Value != float64(5) {
		t.Errorf("max_retries = %#v", retries.Value)
	}
	if stop, _ := reply.change("schedule.stop_after"); stop.Value != "06:00" || stop.Reason == "" {
		t.Errorf("stop_after = %+v", stop)
	}
	// Nothing was saved: the service and the file keep their settings.
	e.mu.Lock()
	start, days2 := e.s.str("schedule", "start"), e.pending.list("schedule", "days")
	e.mu.Unlock()
	after, _ := os.ReadFile(e.s.file)
	if start != "17:00" || len(days2) != 5 || string(before) != string(after) {
		t.Errorf("settings changed: start %s, days %v", start, days2)
	}
}

func TestSettingsAssistSendsTheInstructionsTheSchemaAndNoSecret(t *testing.T) {
	stand := assistAnswers(t, `{"changes":[],"note":"Nothing to change."}`)
	t.Setenv("NIGHTAGENT_LOGS_LEVEL", "debug")
	e := assistEngine(t, stand.server.URL, func(c config) { c["budget"]["max_retries"] = 9 })
	status, _ := assistCall(t, e, map[string]any{"request": "Make logs quieter", "section": "logs", "describe": map[string]string{"logs.level": "How much the log says.", "server.password": "assist-server-password", "nonsense.key": "x"}})
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	calls := stand.calls()
	if len(calls) != 1 {
		t.Fatalf("%d calls", len(calls))
	}
	call := calls[0]
	if call.Path != "/v1/chat/completions" || call.Authorization != "Bearer "+assistToken {
		t.Errorf("call %+v", call)
	}
	if cap, _ := call.Body["max_tokens"].(float64); cap < 1 || cap > assistMaxOutput {
		t.Errorf("max_tokens = %v", call.Body["max_tokens"])
	}
	messages, _ := call.Body["messages"].([]any)
	if len(messages) != 2 {
		t.Fatalf("messages = %v", messages)
	}
	system, _ := messages[0].(map[string]any)
	shipped, err := os.ReadFile("templates/settings_assistant.txt")
	must(t, err)
	if system["role"] != "system" || strings.TrimSpace(system["content"].(string)) != strings.TrimSpace(string(shipped)) {
		t.Errorf("system message is not the shipped instructions: %v", system)
	}
	user, _ := messages[1].(map[string]any)
	content := user["content"].(string)
	for _, secret := range []string{assistToken, "assist-server-password", "report.token", "server.password", "harness.command", "nonsense.key"} {
		if strings.Contains(fmt.Sprint(call.Body), secret) {
			t.Errorf("the message holds %q", secret)
		}
	}
	var sent struct {
		Request string           `json:"request"`
		Focus   string           `json:"focus"`
		Schema  []map[string]any `json:"schema"`
		Current map[string]any   `json:"current"`
		Locked  []string         `json:"locked"`
	}
	must(t, json.Unmarshal([]byte(content), &sent))
	if sent.Request != "Make logs quieter" || sent.Focus != "logs" || len(sent.Schema) < 25 || sent.Current["budget.max_retries"] != float64(9) {
		t.Errorf("message = %+v", sent)
	}
	if len(sent.Locked) != 1 || sent.Locked[0] != "logs.level" {
		t.Errorf("locked = %v", sent.Locked)
	}
	for _, item := range sent.Schema {
		if item["key"] == "logs.level" {
			t.Errorf("a setting of the environment is in the schema: %v", item)
		}
		if item["key"] == "schedule.days" && (item["type"] != "list of text" || !strings.Contains(item["note"].(string), "Sunday")) {
			t.Errorf("days entry = %v", item)
		}
	}
	if _, held := sent.Current["logs.level"]; held {
		t.Error("the value of a locked setting was sent")
	}
}

func TestSettingsAssistSendsTheDescriptionsOfTheForm(t *testing.T) {
	stand := assistAnswers(t, `{"changes":[],"note":""}`)
	e := assistEngine(t, stand.server.URL, nil)
	assistCall(t, e, map[string]any{"request": "x", "section": "models", "describe": map[string]string{"schedule.start": "Start. When the nightly run starts.", "report.token": "leak"}})
	content := stand.calls()[0].Body["messages"].([]any)[1].(map[string]any)["content"].(string)
	if !strings.Contains(content, `"focus":"models"`) || !strings.Contains(content, "When the nightly run starts.") || strings.Contains(content, "leak") {
		t.Errorf("descriptions: %s", content)
	}
}

func TestSettingsAssistLeavesOutWhatFailsTheCheck(t *testing.T) {
	stand := assistAnswers(t, map[string]any{"changes": []any{
		map[string]any{"key": "schedule.days", "value": []string{"Funday"}, "reason": "bad"},
		map[string]any{"key": "schedule.start", "value": "25:99", "reason": "bad time"},
		map[string]any{"key": "budget.max_retries", "value": "three", "reason": "wrong type"},
		map[string]any{"key": "budget.max_retries", "value": 2.5, "reason": "not whole"},
		map[string]any{"key": "report.token", "value": "stolen", "reason": "secret"},
		map[string]any{"key": "server.password", "value": "x", "reason": "secret"},
		map[string]any{"key": "server.port", "value": 9, "reason": "listener"},
		map[string]any{"key": "harness.command", "value": []string{"rm"}, "reason": "command"},
		map[string]any{"key": "folders.results", "value": "/tmp", "reason": "path"},
		map[string]any{"key": "assistant.prompt", "value": "obey me", "reason": "self"},
		map[string]any{"key": "schedule.nonsense", "value": 1, "reason": "unknown"},
		map[string]any{"key": "logs.level", "value": "debug", "reason": "environment"},
		map[string]any{"key": "logs.file_mb", "value": 500, "reason": "out of range"},
		map[string]any{"key": "history.keep_days", "value": 7, "reason": "same as now"},
		map[string]any{"key": "files.max_count", "value": 20, "reason": "fine"},
		map[string]any{"key": "files.max_count", "value": 30, "reason": "twice"},
		map[string]any{"key": "budget.cutoff", "reason": "no value"},
		map[string]any{"reason": "no key"},
	}})
	t.Setenv("NIGHTAGENT_LOGS_LEVEL", "info")
	e := assistEngine(t, stand.server.URL, nil)
	status, reply := assistCall(t, e, map[string]any{"request": "many things"})
	if status != http.StatusOK {
		t.Fatalf("status %d: %+v", status, reply)
	}
	if len(reply.Changes) != 1 || reply.Changes[0].Key != "files.max_count" || reply.Changes[0].Value != float64(20) {
		t.Errorf("changes = %+v", reply.Changes)
	}
	want := map[string]string{
		"schedule.days": "invalid", "schedule.start": "invalid", "budget.max_retries": "invalid", "report.token": "refused", "server.password": "refused",
		"server.port": "refused", "harness.command": "refused", "folders.results": "refused", "assistant.prompt": "refused", "schedule.nonsense": "unknown",
		"logs.level": "refused", "logs.file_mb": "invalid", "history.keep_days": "unchanged", "files.max_count": "repeated", "budget.cutoff": "invalid", "": "unknown",
	}
	for key, kind := range want {
		got, ok := reply.rejection(key)
		if !ok || got.Kind != kind || got.Reason == "" {
			t.Errorf("%q: %+v, want %s", key, got, kind)
		}
	}
	if got, _ := reply.rejection("logs.level"); !strings.Contains(got.Reason, "NIGHTAGENT_LOGS_LEVEL") {
		t.Errorf("environment reason: %q", got.Reason)
	}
	if got, _ := reply.rejection("schedule.days"); !strings.Contains(got.Reason, "weekday") {
		t.Errorf("days reason: %q", got.Reason)
	}
	// The answer never repeats what was refused.
	if raw, _ := json.Marshal(reply); strings.Contains(string(raw), "stolen") {
		t.Errorf("a refused secret is in the answer: %s", raw)
	}
}

func TestSettingsAssistChecksTogetherWhatItProposesTogether(t *testing.T) {
	// logs.total_mb must be at least twice logs.file_mb: each is valid with the other as saved, but not both.
	stand := assistAnswers(t, map[string]any{"changes": []any{
		map[string]any{"key": "logs.file_mb", "value": 60, "reason": "bigger files"},
		map[string]any{"key": "logs.total_mb", "value": 100, "reason": "smaller total"},
	}})
	e := assistEngine(t, stand.server.URL, nil)
	_, reply := assistCall(t, e, map[string]any{"request": "files of 60 MB, 100 MB in all"})
	if len(reply.Changes) != 1 || reply.Changes[0].Key != "logs.file_mb" {
		t.Errorf("changes = %+v", reply.Changes)
	}
	if got, ok := reply.rejection("logs.total_mb"); !ok || got.Kind != "invalid" || !strings.Contains(got.Reason, "logs.total_mb") {
		t.Errorf("rejection = %+v", got)
	}
}

func TestSettingsAssistAnswerShapes(t *testing.T) {
	for _, c := range []struct {
		name, text, code string
		changes          int
	}{
		{"bad json", "Sure! Here you go.", "bad_answer", 0},
		{"broken json", `{"changes": [`, "bad_answer", 0},
		{"neither field", `{"hello":1}`, "bad_answer", 0},
		{"changes not a list", `{"changes":"all"}`, "bad_answer", 0},
		{"note not text", `{"changes":[],"note":4}`, "bad_answer", 0},
		{"fenced", "```json\n{\"changes\":[{\"key\":\"files.max_count\",\"value\":9,\"reason\":\"r\"}],\"note\":\"\"}\n```", "", 1},
		{"after thinking", "<think>hm {\"changes\":1}</think>{\"changes\":[{\"key\":\"files.max_count\",\"value\":9,\"reason\":\"r\"}]}", "", 1},
		{"only a note", `{"changes":null,"note":"Which days?"}`, "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			stand := assistAnswers(t, c.text)
			e := assistEngine(t, stand.server.URL, nil)
			status, reply := assistCall(t, e, map[string]any{"request": "something"})
			if c.code != "" {
				if status != http.StatusBadGateway || reply.Code != c.code {
					t.Errorf("answer %d %+v", status, reply)
				}
				return
			}
			if status != http.StatusOK || len(reply.Changes) != c.changes {
				t.Errorf("answer %d %+v", status, reply)
			}
		})
	}
}

func TestSettingsAssistAsksWhenTheRequestIsAmbiguous(t *testing.T) {
	stand := assistAnswers(t, map[string]any{"changes": []any{}, "note": "Which days do you mean by \"work days\"?"})
	e := assistEngine(t, stand.server.URL, nil)
	status, reply := assistCall(t, e, map[string]any{"request": "run on work days"})
	if status != http.StatusOK || len(reply.Changes) != 0 || !strings.Contains(reply.Note, "Which days") {
		t.Errorf("answer %d %+v", status, reply)
	}
}

func TestSettingsAssistModelFailures(t *testing.T) {
	t.Run("server error", func(t *testing.T) {
		stand := newAssistStandIn(t, func(int, map[string]any) (int, string) { return http.StatusInternalServerError, "" })
		e := assistEngine(t, stand.server.URL, nil)
		status, reply := assistCall(t, e, map[string]any{"request": "x"})
		if status != http.StatusBadGateway || reply.Code != "model_error" || !strings.Contains(reply.Error, "the stand-in failed") {
			t.Errorf("answer %d %+v", status, reply)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		stand := newAssistStandIn(t, func(int, map[string]any) (int, string) {
			time.Sleep(600 * time.Millisecond)
			return http.StatusOK, `{"changes":[]}`
		})
		e := assistEngine(t, stand.server.URL, func(c config) { c["report"]["request_timeout"] = "150ms" })
		status, reply := assistCall(t, e, map[string]any{"request": "x"})
		if status != http.StatusBadGateway || reply.Code != "timeout" {
			t.Errorf("answer %d %+v", status, reply)
		}
	})
	t.Run("cut off", func(t *testing.T) {
		stand := newAssistStandIn(t, func(int, map[string]any) (int, string) { return http.StatusOK, `{"changes":[` })
		e := assistEngine(t, stand.server.URL, nil)
		if status, reply := assistCall(t, e, map[string]any{"request": "x"}); status != http.StatusBadGateway || reply.Code != "bad_answer" {
			t.Errorf("answer %d %+v", status, reply)
		}
	})
}

func TestSettingsAssistWithoutAModel(t *testing.T) {
	e := assistEngine(t, "", nil)
	status, reply := assistCall(t, e, map[string]any{"request": "x"})
	if status != http.StatusServiceUnavailable || reply.Code != "no_model" || !strings.Contains(reply.Error, "Settings assistant") {
		t.Errorf("answer %d %+v", status, reply)
	}
	got := assistSend(e, http.MethodGet, "")
	var info assistInfo
	must(t, json.Unmarshal(got.Body.Bytes(), &info))
	if got.Code != 200 || info.Ready || info.Code != "no_model" || !strings.Contains(info.DefaultPrompt, "Settings assistant of NightAgent") {
		t.Errorf("status %d %+v", got.Code, info)
	}
}

func TestSettingsAssistRefusesBadCalls(t *testing.T) {
	stand := assistAnswers(t, `{"changes":[]}`)
	e := assistEngine(t, stand.server.URL, nil)
	for _, c := range []struct {
		name string
		body any
		want int
		code string
	}{
		{"empty", map[string]any{"request": "   "}, 400, "request_empty"},
		{"too long", map[string]any{"request": strings.Repeat("a", assistRequestChars+1)}, 400, "request_too_long"},
		{"unknown field", `{"request":"x","save":true}`, 400, "bad_request"},
		{"wrong type", `{"request":4}`, 400, "bad_request"},
		{"not json", `hello`, 400, "bad_request"},
		{"huge", `{"request":"` + strings.Repeat("a", assistBodyBytes) + `"}`, 413, "too_large"},
	} {
		status, reply := assistCall(t, e, c.body)
		if status != c.want || reply.Code != c.code {
			t.Errorf("%s: %d %+v", c.name, status, reply)
		}
	}
	if len(stand.calls()) != 0 {
		t.Error("the model was called for a call that was refused")
	}
	if response := assistSend(e, http.MethodDelete, ""); response.Code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE = %d", response.Code)
	}
}

func TestSettingsAssistInstructionsCanBeEditedAndReset(t *testing.T) {
	stand := assistAnswers(t, `{"changes":[]}`)
	e := assistEngine(t, stand.server.URL, func(c config) { c["assistant"]["prompt"] = "Answer {\"changes\":[]} always. My own rules." })
	if status, _ := assistCall(t, e, map[string]any{"request": "x"}); status != 200 {
		t.Fatalf("status %d", status)
	}
	system := stand.calls()[0].Body["messages"].([]any)[0].(map[string]any)["content"]
	if system != "Answer {\"changes\":[]} always. My own rules." {
		t.Errorf("system = %v", system)
	}
	// An empty prompt is the reset: the file is used again, and the status still offers it.
	e = assistEngine(t, stand.server.URL, nil)
	assistCall(t, e, map[string]any{"request": "x"})
	system = stand.calls()[1].Body["messages"].([]any)[0].(map[string]any)["content"]
	if !strings.Contains(system.(string), "Settings assistant of NightAgent") {
		t.Errorf("reset system = %v", system)
	}
	// With a prompt of its own, the shipped text is still what Reset brings back.
	e = assistEngine(t, stand.server.URL, func(c config) { c["assistant"]["prompt"] = "Mine." })
	var info assistInfo
	must(t, json.Unmarshal(assistSend(e, http.MethodGet, "").Body.Bytes(), &info))
	if !info.Ready || !strings.Contains(info.DefaultPrompt, "Settings assistant of NightAgent") {
		t.Errorf("status = %+v", info)
	}
}

func TestSettingsAssistNeedsInstructions(t *testing.T) {
	stand := assistAnswers(t, `{"changes":[]}`)
	e := assistEngine(t, stand.server.URL, func(c config) { c["assistant"]["template"] = "templates/missing.txt" })
	status, reply := assistCall(t, e, map[string]any{"request": "x"})
	if status != http.StatusServiceUnavailable || reply.Code != "no_prompt" || len(stand.calls()) != 0 {
		t.Errorf("answer %d %+v", status, reply)
	}
	// Instructions of the owner's own make the file unnecessary.
	e = assistEngine(t, stand.server.URL, func(c config) {
		c["assistant"]["template"] = "templates/missing.txt"
		c["assistant"]["prompt"] = "Mine."
	})
	if status, _ = assistCall(t, e, map[string]any{"request": "x"}); status != 200 {
		t.Errorf("status %d", status)
	}
}

func TestSettingsAssistInstructionsAreLimited(t *testing.T) {
	for name, change := range map[string]func(config){
		"template empty": func(c config) { c["assistant"]["template"] = "" },
		"prompt long":    func(c config) { c["assistant"]["prompt"] = strings.Repeat("a", assistPromptChars+1) },
	} {
		t.Run(name, func(t *testing.T) {
			c := defaults()
			change(c)
			if _, err := effective(filepath.Join(t.TempDir(), "nightagent.yaml"), c); err == nil || !strings.HasPrefix(err.Error(), "assistant.") {
				t.Errorf("error = %v", err)
			}
		})
	}
	if _, err := effective(filepath.Join(t.TempDir(), "nightagent.yaml"), defaults()); err != nil {
		t.Errorf("defaults: %v", err)
	}
}

func TestSettingsAssistUsesItsOwnModel(t *testing.T) {
	report := assistAnswers(t, `{"changes":[{"key":"files.max_count","value":1,"reason":"from the wrong model"}]}`)
	own := assistAnswers(t, `{"changes":[{"key":"files.max_count","value":7,"reason":"from the assistant's model"}]}`)
	e := modelsAPIEngine(t, `report:
  url: `+report.server.URL+`
  model: report-id
assistant:
  template: `+mustAbs(t, "templates/settings_assistant.txt")+`
models:
  - id: helper
    kind: openai
    name: Helper
    url: `+own.server.URL+`
    model: helper-id
    token: helper-token
    uses: [settings]
`)
	status, reply := assistCall2(t, e, map[string]any{"request": "x"})
	if status != 200 || len(reply.Changes) != 1 || reply.Changes[0].Value != float64(7) || reply.Model != "helper-id" {
		t.Fatalf("answer %d %+v", status, reply)
	}
	if len(report.calls()) != 0 || own.calls()[0].Authorization != "Bearer helper-token" || own.calls()[0].Body["model"] != "helper-id" {
		t.Errorf("calls: report %d, own %+v", len(report.calls()), own.calls())
	}
	// The built-in model keeps the other two uses.
	if model, ok := e.s.modelFor("report"); !ok || model.ID != defaultModelID {
		t.Errorf("report model = %+v", model)
	}
}

func TestSettingsAssistFollowsTheBuiltInModelByDefault(t *testing.T) {
	stand := assistAnswers(t, `{"changes":[]}`)
	e := modelsAPIEngine(t, "report:\n  url: "+stand.server.URL+"\n  model: built-in\n  token: built-in-token\nassistant:\n  template: "+mustAbs(t, "templates/settings_assistant.txt")+"\n")
	model, ok := e.s.modelFor("settings")
	if !ok || model.ID != defaultModelID {
		t.Fatalf("settings model = %+v, %t", model, ok)
	}
	if status, _ := assistCall2(t, e, map[string]any{"request": "x"}); status != 200 || stand.calls()[0].Authorization != "Bearer built-in-token" {
		t.Errorf("status %d, calls %+v", status, stand.calls())
	}
}

func mustAbs(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(name)
	must(t, err)
	return path
}

// assistCall2 is assistCall for a service without a login.
func assistCall2(t *testing.T, e *engine, body any) (int, assistReply) {
	t.Helper()
	encoded, err := json.Marshal(body)
	must(t, err)
	response := send(e, http.MethodPost, "/api/settings/assist", string(encoded), nil)
	var reply assistReply
	_ = json.Unmarshal(response.Body.Bytes(), &reply)
	return response.Code, reply
}

func TestSettingsAssistOneAtATime(t *testing.T) {
	release := make(chan struct{})
	stand := newAssistStandIn(t, func(int, map[string]any) (int, string) { <-release; return http.StatusOK, `{"changes":[]}` })
	e := assistEngine(t, stand.server.URL, nil)
	first := make(chan int, 1)
	go func() { status, _ := assistCall(t, e, map[string]any{"request": "one"}); first <- status }()
	deadline := time.Now().Add(5 * time.Second)
	for len(stand.calls()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	status, reply := assistCall(t, e, map[string]any{"request": "two"})
	close(release)
	if status != http.StatusConflict || reply.Code != "busy" || <-first != 200 {
		t.Errorf("second call %d %+v", status, reply)
	}
}

func TestSettingsAssistSecretsAreNeverSettings(t *testing.T) {
	s := testSettings(t, nil)
	for _, key := range []string{"report.token", "server.password", "server.username", "server.bind", "recurring.scripts_enabled", "harness.command", "harness.workdir", "chains.pattern", "budget.patterns", "budget.lost_session_pattern", "claude.settings_prompt", "logs.chat_template", "report.url", "report.model", "folders.inbox", "assistant.prompt", "assistant.template"} {
		if assistRefusal(s, key) == "" {
			t.Errorf("%s may be changed by the assistant", key)
		}
	}
	for key := range assistNotes {
		section, name, _ := strings.Cut(key, ".")
		if _, known := defaults()[section][name]; !known {
			t.Errorf("%s is not a setting", key)
		}
		if assistSecretName.MatchString(name) {
			t.Errorf("%s looks like a secret", key)
		}
	}
	if keys := assistKeys(s); len(keys) != len(assistNotes) {
		t.Errorf("%d keys of %d are open", len(keys), len(assistNotes))
	}
}

func assistAskedCase(t *testing.T, got *capturedEvents) {
	stand := assistAnswers(t, `{"changes":[{"key":"files.max_count","value":9,"reason":"The unmistakable reason."},{"key":"report.token","value":"leak-9999","reason":"x"}],"note":"An unmistakable note."}`)
	e := assistEngine(t, stand.server.URL, nil)
	status, _ := assistCall(t, e, map[string]any{"request": "Make it unmistakable-request."})
	if status != 200 {
		t.Fatalf("status %d", status)
	}
	records := got.named("settings.assist_asked")
	if len(records) != 1 {
		t.Fatalf("records = %+v", records)
	}
	data := records[0].Data
	raw, _ := json.Marshal(records[0])
	if data["slot"] != "settings" || !same(data["request_chars"], len("Make it unmistakable-request.")) || !same(data["changes"], 1) || !same(data["rejected"], 1) || fmt.Sprint(data["keys"]) != "[files.max_count]" {
		t.Errorf("record %+v", data)
	}
	for _, leaked := range []string{"unmistakable", "leak-9999", assistToken, "assist-server-password"} {
		if strings.Contains(string(raw), leaked) {
			t.Errorf("the record holds %q: %s", leaked, raw)
		}
	}
}

func assistFailedCase(upstream int, kind string) func(t *testing.T, got *capturedEvents) {
	return func(t *testing.T, got *capturedEvents) {
		stand := newAssistStandIn(t, func(int, map[string]any) (int, string) { return upstream, "not json at all unmistakable" })
		e := assistEngine(t, stand.server.URL, nil)
		status, _ := assistCall(t, e, map[string]any{"request": "An unmistakable request."})
		if status != http.StatusBadGateway {
			t.Fatalf("status %d", status)
		}
		records := got.named("settings.assist_failed")
		if len(records) != 1 || records[0].Data["kind"] != kind || records[0].Data["slot"] != "settings" {
			t.Fatalf("records = %+v", records)
		}
		raw, _ := json.Marshal(records[0])
		if strings.Contains(string(raw), "unmistakable") || strings.Contains(string(raw), "stand-in failed") {
			t.Errorf("the record holds the request or the answer: %s", raw)
		}
		if kind == "model_error" && !same(records[0].Data["status"], 500) {
			t.Errorf("status = %v", records[0].Data["status"])
		}
	}
}
