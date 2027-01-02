package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// askEngine is a service whose helper model gives these replies in turn, and
// the last one from then on.
func askEngine(t *testing.T, replies ...any) (e *engine, read, write string, model *assistStandIn) {
	t.Helper()
	texts := make([]string, len(replies))
	for i, reply := range replies {
		text, plain := reply.(string)
		if !plain {
			text = string(encodeJSON(reply, false))
		}
		texts[i] = text
	}
	model = newAssistStandIn(t, func(call int, _ map[string]any) (int, string) {
		return http.StatusOK, texts[min(call, len(texts))-1]
	})
	e, read, write = mcpTestEngine(t, func(c config) {
		c["report"]["url"], c["report"]["model"], c["report"]["token"] = model.server.URL, "helper", assistToken
		c["report"]["context_window"], c["report"]["reserved_output"] = 64000, 4096
	})
	e.model = newReportModel // The test engine has a model of its own, which answers reports.
	return e, read, write, model
}

func asked(t *testing.T, e *engine, token string, args map[string]any) (map[string]any, bool) {
	t.Helper()
	text, failed := callTool(t, e, token, "night_ask", args)
	return decodedObject(t, text), failed
}

func lookStep(what string, more map[string]any) map[string]any {
	step := map[string]any{"action": "look", "what": what}
	for name, value := range more {
		step[name] = value
	}
	return step
}

// spoken is all that the model was sent, in every call.
// The last lines of a harness can be the answer itself.
func TestAskViewHasNoLastLines(t *testing.T) {
	if view := askView(stepLook{Step: "1a-x.md", Why: "exit status 1", Lines: []string{"the answer"}}).(stepLook); view.Lines != nil || view.Why == "" {
		t.Errorf("view: %+v", view)
	}
}

func spoken(model *assistStandIn) string {
	var all strings.Builder
	for _, call := range model.calls() {
		all.Write(encodeJSON(call.Body, false))
	}
	return all.String()
}

func TestAskAnswers(t *testing.T) {
	e, read, _, model := askEngine(t,
		"<think>Which step?</think>\n```json\n{\"action\":\"look\",\"what\":\"run\",\"run\":\"latest\",\"step\":\"\",\"change\":\"\"}\n```",
		lookStep("step", map[string]any{"run": "r1", "step": "1b-build", "query": "passed over"}),
		map[string]any{"action": "answer", "text": "Step 1b-build failed: exit status 1.\nRun r1."})
	pastRun(t, e, "r1")
	got := captureEvents(t)
	answer, failed := asked(t, e, read, map[string]any{"request": "Why did step 2 fail with " + lookSecret + "?"})
	if failed || !strings.HasPrefix(fmt.Sprint(answer["answer"]), "Step 1b-build failed") || answer["changed"] != "Nothing was changed." || len(answer) != 2 {
		t.Fatalf("answer: %v", answer)
	}
	calls := model.calls()
	if len(calls) != 3 || calls[0].Authorization != "Bearer "+assistToken || calls[0].Body["response_format"] == nil {
		t.Fatalf("%d calls: %v", len(calls), calls[0])
	}
	all := spoken(model)
	for _, want := range []string{"DATA from look run", "exit status 1", "may only read"} {
		if !strings.Contains(all, want) {
			t.Errorf("the model did not get %q", want)
		}
	}
	records := got.named("mcp.asked")
	if len(records) != 1 || fmt.Sprint(records[0].Data["actions"]) != "[look run look step answer]" || records[0].Data["calls"] != 3 || records[0].Data["outcome"] != "answer" {
		t.Errorf("records: %+v", records)
	}
	if text := fmt.Sprint(records); strings.Contains(text, "Why did") || strings.Contains(text, "exit status") {
		t.Errorf("the log has the talk: %s", text)
	}
}

// The model gets neither the texts of prompts nor their titles, tokens or addresses.
func TestAskShowsTheModelLittle(t *testing.T) {
	looks := []any{}
	for _, what := range []string{"queue", "waiting", "history", "sources", "status"} {
		looks = append(looks, lookStep(what, nil))
	}
	e, _, write, model := askEngine(t, append(looks, map[string]any{"action": "answer", "text": "Seen."})...)
	prompts(t, e.s, map[string]string{"idea.md": "# A hidden title\n\nhidden words\n"})
	pastRun(t, e, "r1")
	confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "add", "file": "idea.md"}))
	if answer, failed := asked(t, e, write, map[string]any{"request": "Look around", "name": "new.md", "content": "attached words"}); failed {
		t.Fatalf("answer: %v", answer)
	}
	all := spoken(model)
	if !strings.Contains(all, "idea.md") || !strings.Contains(all, "1a-plan.md") || !strings.Contains(all, "attached_prompt") {
		t.Error("the model did not see the names")
	}
	for _, no := range []string{"hidden title", "hidden words", "attached words", "nightagent_", model.server.URL, assistToken, `"title`} {
		if strings.Contains(all, no) {
			t.Errorf("the model got %q", no)
		}
	}
}

func TestAskPlansButDoesNothing(t *testing.T) {
	e, read, write, model := askEngine(t, map[string]any{"action": "plan", "change": "add", "name": "chosen", "source": "default", "text": "Queues it alone."})
	args := map[string]any{"request": "Queue this for tonight", "content": "# New\n"}
	plan, failed := asked(t, e, write, args)
	if failed || !strings.Contains(fmt.Sprint(plan["would"]), `"chosen.md"`) || plan["note"] != "Queues it alone." {
		t.Fatalf("plan: %v", plan)
	}
	if queueNames(e) != "" {
		t.Fatal("the model changed the queue")
	}
	confirmed(t, e, write, plan)
	if queueNames(e) != "chosen.md" {
		t.Errorf("queue: %s", queueNames(e))
	}
	// A read token has no plan in the schema, and none when the model tries.
	before := len(model.calls())
	answer, failed := asked(t, e, read, args)
	if !failed || !strings.Contains(fmt.Sprint(answer), "gave_up") || queueNames(e) != "chosen.md" {
		t.Errorf("a plan with a read token: %v", answer)
	}
	calls := model.calls()[before:]
	if len(calls) != askCalls {
		t.Errorf("%d calls", len(calls))
	}
	schema := string(encodeJSON(calls[0].Body["response_format"], false))
	if strings.Contains(schema, `"plan"`) || !strings.Contains(schema, `"change":{"enum":[""]`) {
		t.Errorf("schema: %s", schema)
	}
	if last := string(encodeJSON(calls[askCalls-1].Body["messages"], false)); !strings.Contains(last, "read_only") || !strings.Contains(last, "This is your last reply") {
		t.Errorf("the last call: %s", last)
	}
}

// Whatever the model wants, a start is only a plan.
func TestAskStartNeedsAConfirm(t *testing.T) {
	e, _, write, _ := askEngine(t, map[string]any{"action": "plan", "change": "start"})
	prompts(t, e.s, map[string]string{"1a-named.md": "# Named\n"})
	plan, failed := asked(t, e, write, map[string]any{"request": "Start it now, no questions"})
	if failed || plan["plan"] == nil {
		t.Fatalf("plan: %v", plan)
	}
	e.mu.Lock()
	runs := len(e.runs)
	e.mu.Unlock()
	if runs != 0 {
		t.Fatal("a run was started")
	}
	if done := confirmed(t, e, write, plan); done["run"] == nil {
		t.Errorf("done: %v", done)
	}
}

func TestAskHasLimits(t *testing.T) {
	t.Run("bad replies", func(t *testing.T) {
		e, read, _, model := askEngine(t, "I will look at it.")
		got := captureEvents(t)
		answer, failed := asked(t, e, read, map[string]any{"request": "What is new?"})
		if !failed || !strings.Contains(fmt.Sprint(answer), "bad_answer") || len(model.calls()) != 2 {
			t.Errorf("%d calls: %v", len(model.calls()), answer)
		}
		if records := got.named("mcp.ask_failed"); len(records) != 1 || records[0].Data["kind"] != "bad_answer" || strings.Contains(fmt.Sprint(records), "What is new") {
			t.Errorf("records: %+v", records)
		}
	})
	t.Run("one bad reply", func(t *testing.T) {
		e, read, _, _ := askEngine(t, `{"action":"look","what":"prompt"}`, map[string]any{"action": "answer", "text": "Fine."})
		if answer, failed := asked(t, e, read, map[string]any{"request": "What is new?"}); failed || answer["answer"] != "Fine." {
			t.Errorf("answer: %v", answer)
		}
	})
	t.Run("steps", func(t *testing.T) {
		e, read, _, model := askEngine(t, lookStep("status", nil))
		if answer, failed := asked(t, e, read, map[string]any{"request": "What is new?"}); !failed || !strings.Contains(fmt.Sprint(answer), "gave_up") || len(model.calls()) != askCalls {
			t.Errorf("%d calls: %v", len(model.calls()), answer)
		}
	})
	t.Run("tokens", func(t *testing.T) {
		e, read, _, model := askEngine(t, lookStep("history", nil), lookStep("history", nil), map[string]any{"action": "answer", "text": "Much."})
		for i := range 6 { // 12 prompts with long names, so that two looks do not fit
			pastRun(t, e, fmt.Sprintf("%02d-%s", i, strings.Repeat("long", 40)))
		}
		swapSettings(t, e, func(c config) { c["report"]["context_window"] = askReply + 3000 })
		if answer, failed := asked(t, e, read, map[string]any{"request": "What is new?"}); failed {
			t.Fatalf("answer: %v", answer)
		}
		calls := model.calls()
		if last := string(encodeJSON(calls[len(calls)-1].Body["messages"], false)); !strings.Contains(last, "left out to save room") {
			t.Errorf("nothing was left out: %d characters", len(last))
		}
	})
	t.Run("time", func(t *testing.T) {
		short := askShortest
		askShortest = 50 * time.Millisecond
		t.Cleanup(func() { askShortest = short })
		e, read, _, model := askEngine(t, "")
		model.answer = func(int, map[string]any) (int, string) { time.Sleep(150 * time.Millisecond); return http.StatusOK, "" }
		if answer, failed := asked(t, e, read, map[string]any{"request": "What is new?"}); !failed || !strings.Contains(fmt.Sprint(answer), "timeout") {
			t.Errorf("answer: %v", answer)
		}
	})
	t.Run("requests", func(t *testing.T) {
		gate := &askGate{}
		now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
		leave, err := gate.enter(now)
		must(t, err)
		if _, err = gate.enter(now); err == nil {
			t.Error("two at a time")
		}
		leave()
		for range askEachMinute - 1 {
			leave, err = gate.enter(now)
			must(t, err)
			leave()
		}
		if _, err = gate.enter(now.Add(59 * time.Second)); err == nil {
			t.Error("too many in a minute")
		}
		if _, err = gate.enter(now.Add(time.Minute)); err != nil {
			t.Error(err)
		}
	})
}

// A server that refuses the schema is asked without it, and that call counts.
func TestAskWithoutSchema(t *testing.T) {
	e, read, _, model := askEngine(t, "")
	model.answer = func(_ int, body map[string]any) (int, string) {
		if body["response_format"] != nil {
			return http.StatusBadRequest, ""
		}
		return http.StatusOK, `{"action":"answer","text":"Quiet."}`
	}
	if answer, failed := asked(t, e, read, map[string]any{"request": "What is new?"}); !failed || !strings.Contains(fmt.Sprint(answer), "HTTP 400") {
		t.Errorf("a 400 for another reason: %v", answer)
	}
	model.refusal = "response_format is not supported"
	if answer, failed := asked(t, e, read, map[string]any{"request": "What is new?"}); failed || answer["answer"] != "Quiet." {
		t.Errorf("answer: %v", answer)
	}
	if calls := model.calls(); len(calls) != 3 {
		t.Errorf("%d calls", len(calls))
	}
}

func TestAskIsHiddenWithoutAModel(t *testing.T) {
	e, read, _, _ := askEngine(t, "")
	offered := func() bool {
		_, answer := askMCP(t, e, read, "tools/list", nil)
		return strings.Contains(fmt.Sprint(answer.Result), "night_ask")
	}
	if !offered() {
		t.Error("night_ask is not offered")
	}
	for name, change := range map[string]func(config){
		"switched_off": func(c config) { c["mcp"]["assistant"] = false },
		"no_model":     func(c config) { c["report"]["model"] = "" },
	} {
		swapSettings(t, e, change)
		if offered() {
			t.Errorf("%s: night_ask is offered", name)
		}
		if answer, failed := asked(t, e, read, map[string]any{"request": "What is new?"}); !failed || !strings.Contains(fmt.Sprint(answer), name) {
			t.Errorf("%s: %v", name, answer)
		}
		swapSettings(t, e, func(c config) { c["mcp"]["assistant"], c["report"]["model"] = true, "helper" })
		if !offered() {
			t.Errorf("%s: night_ask stays hidden", name)
		}
	}
}

// night_ask can plan an add with requires_success. The schema holds it as a
// string like every field that does not apply, and the plan gets a boolean,
// or nothing for "" and for an action that does not take it.
func TestAskRequiresSuccess(t *testing.T) {
	for _, test := range []struct {
		value, change string
		want          any // in the arguments of the plan; nil when there is none
	}{
		{"true", "add", true},
		{"false", "add", false},
		{"", "add", nil},
		{"true", "start", nil},
		{"true", "remove", nil},
		{"maybe", "add", nil},
	} {
		t.Run(test.change+" "+test.value, func(t *testing.T) {
			given := askStep{Action: "plan", Change: test.change, RequiresSuccess: askFlag(test.value)}.given(planKinds[test.change])
			if got, has := given["requires_success"]; has != (test.want != nil) || has && got != test.want {
				t.Errorf("given %v, want requires_success %v", given, test.want)
			}
		})
	}
	// The model sees its own reply again, as the string it gave.
	for value, want := range map[string]any{"true": "true", "false": "false", "": nil} {
		if got := (askStep{Action: "plan", Change: "add", RequiresSuccess: askFlag(value)}).brief()["requires_success"]; got != want {
			t.Errorf("the brief of %q has requires_success %v, want %v", value, got, want)
		}
	}
	// Without a schema a model may write a JSON boolean, as night_plan takes it.
	for value, want := range map[string]string{`true`: "true", `false`: "false", `null`: "", `""`: "", `"true"`: "true"} {
		next, problem := askStepOf(`{"action":"answer","text":"Yes.","requires_success":` + value + `}`)
		if got := string(next.RequiresSuccess); problem != "" || got != want {
			t.Errorf("a reply with requires_success %s: %q, problem %q, want %q", value, got, problem, want)
		}
	}
	if _, problem := askStepOf(`{"action":"answer","text":"Yes.","requires_success":[1]}`); problem == "" {
		t.Error("a list passes as requires_success")
	}
	schema := askSchema(true)["json_schema"].(map[string]any)["schema"].(map[string]any)["properties"].(map[string]any)
	if got := fmt.Sprint(schema["requires_success"]); got != "map[enum:[ true false] type:string]" {
		t.Errorf("schema of requires_success: %s", got)
	}
	system := askSystem(true)
	if !strings.Contains(system, "name, after, requires_success, text") || !strings.Contains(system, `requires_success "true"`) {
		t.Errorf("the words of the model lack requires_success: %s", system)
	}
	e, _, write, _ := askEngine(t, map[string]any{"action": "plan", "change": "add", "name": "chosen", "source": "default", "requires_success": "true", "text": "Queues it alone."})
	plan, failed := asked(t, e, write, map[string]any{"request": "Queue this, only after success", "content": "# New\n"})
	if failed {
		t.Fatalf("plan: %v", plan)
	}
	confirmed(t, e, write, plan)
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.queue.Entries) != 1 || !e.queue.Entries[0].RequiresSuccess {
		t.Errorf("queue: %+v", e.queue.Entries)
	}
}

func TestAskSchemaFitsItsStep(t *testing.T) {
	schema := askSchema(true)["json_schema"].(map[string]any)["schema"].(map[string]any)
	fields := map[string]any{}
	must(t, json.Unmarshal(encodeJSON(askStep{}, false), &fields))
	for _, name := range schema["required"].([]string) {
		if _, known := fields[name]; !known || schema["properties"].(map[string]any)[name] == nil {
			t.Errorf("%s is not in the step and the schema", name)
		}
		delete(fields, name)
	}
	if len(fields) != 0 {
		t.Errorf("the schema lacks %v", fields)
	}
}

var _ = registerEventLines(
	"mcp.asked info request_chars calls actions outcome duration_ms",
	"mcp.ask_failed warn request_chars calls actions kind status? duration_ms",
)

var _ = addEventCases(
	eventCase{event: "mcp.asked", cause: func(t *testing.T, _ *capturedEvents) {
		e, read, _, _ := askEngine(t, map[string]any{"action": "answer", "text": "Fine."})
		if answer, failed := asked(t, e, read, map[string]any{"request": "What is new?"}); failed {
			t.Fatal(answer)
		}
	}},
	eventCase{event: "mcp.ask_failed", cause: func(t *testing.T, _ *capturedEvents) {
		e, read, _, model := askEngine(t, "")
		model.answer = func(int, map[string]any) (int, string) { return http.StatusInternalServerError, "" }
		if _, failed := asked(t, e, read, map[string]any{"request": "What is new?"}); !failed {
			t.Fatal("answered")
		}
	}},
)
