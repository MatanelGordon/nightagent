package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const anyPosition = `(\d+)([a-z]?)(?:[-_ ](.+))?\.md$` // no ^, so a number anywhere is a step

func TestDraftName(t *testing.T) {
	usual := defaults()["chains"]["pattern"].(string)
	for _, test := range []struct {
		pattern, name string
		byName        bool
		want          string
	}{
		{usual, "1a-plan.md", true, "plan.md"},
		{usual, "02-plan v2.md", true, "plan v2.md"},
		{usual, "1a-plan.md", false, "1a-plan.md"},
		{usual, "plan.md", true, "plan.md"},
		{usual, "1a-2b-plan.md", true, "draft-2b-plan.md"},
		{usual, "1a.md", true, "draft-1a.md"},
		{usual, "1a-.hidden.md", true, "draft-1a-.hidden.md"},
		{`^task-(\d+)-([a-z])-(.+)\.md$`, "task-1-a-plan.md", true, "plan.md"},
	} {
		got := draftName(regexp.MustCompile(test.pattern), test.byName, test.name)
		if got != test.want {
			t.Errorf("draftName(%s, %t, %s) = %s, want %s", test.pattern, test.byName, test.name, got, test.want)
		}
	}
}

func TestPromptSaveDraft(t *testing.T) {
	put := func(t *testing.T, e *engine, name, body string, status int) map[string]any {
		t.Helper()
		return queueWant(t, queueCall(t, e, http.MethodPut, "/api/prompts/"+name, body), status, "")
	}

	t.Run("by-name on", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		if answer := put(t, e, "1a-plan.md", `{"content":"Plan\r\n","original":"","draft":true}`, http.StatusOK); answer["name"] != "plan.md" {
			t.Fatalf("answer = %v", answer)
		}
		if got := inboxTexts(t, e.s); len(got) != 1 || got["plan.md"] != "Plan\r\n" {
			t.Fatalf("inbox = %q", got)
		}
		if start := statusStart(t, e); start["ok"] != false {
			t.Fatalf("a start takes the draft: %v", start)
		}
		taken := put(t, e, "2b-plan.md", `{"content":"Other","original":"","draft":true}`, http.StatusConflict)
		if taken["code"] != "name_taken" || !strings.Contains(fieldText(taken["error"]), "plan.md") || strings.Contains(fieldText(taken["error"]), "2b-") {
			t.Fatalf("taken = %v", taken)
		}
		put(t, e, "2a-next.md", `{"content":"Next","original":"plan.md","draft":true}`, http.StatusBadRequest)
		if got := inboxTexts(t, e.s); len(got) != 1 || got["plan.md"] != "Plan\r\n" {
			t.Fatalf("a refused draft changed the inbox: %q", got)
		}
	})

	t.Run("by-name off", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false }))
		if answer := put(t, e, "1a-plan.md", `{"content":"Plan","original":"","draft":true}`, http.StatusOK); answer["name"] != "1a-plan.md" {
			t.Fatalf("answer = %v", answer)
		}
	})

	t.Run("the draft name is a folder", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		must(t, os.Mkdir(filepath.Join(e.s.folder("inbox"), "plan.md"), 0750))
		put(t, e, "1a-plan.md", `{"content":"Plan","original":"","draft":true}`, http.StatusBadRequest)
	})

	t.Run("a pattern that takes every name", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, func(c config) { c["chains"]["pattern"] = anyPosition }))
		answer := put(t, e, "1a-2b-plan.md", `{"content":"Plan","original":"","draft":true}`, http.StatusUnprocessableEntity)
		if answer["code"] != "invalid_name" || len(inboxTexts(t, e.s)) != 0 {
			t.Fatalf("answer = %v, inbox = %q", answer, inboxTexts(t, e.s))
		}
	})
}

func TestPromptSaveInvalidOptions(t *testing.T) {
	s := quietSettings(t, nil)
	remote := namedMemorySource("remote", 5*time.Second)
	e := withSources(t, s, remote)
	const name = "1a-plan.md"
	scheduleFile(t, s, name, "Original")
	remote.prompts[name] = []byte("Original")
	for _, target := range []string{"/api/prompts/", "/api/sources/remote/prompts/"} {
		for _, option := range []struct{ line, field string }{
			{"timeout: abc", "timeout"},
			{"max_retries: -5", "max_retries"},
			{"max_retries: abc", "max_retries"},
			{"max_retries: 1.5", "max_retries"},
			{"max_retries: \"2\"", "max_retries"},
			{"timeout: 5", "timeout"},
			{"colour: red\ntimeout: abc", "timeout"},
			{"model: [\ntimeout: abc", "timeout"},
		} {
			for _, change := range []struct{ name, original string }{
				{name, name}, {"2a-new.md", ""}, {"2a-new.md", name},
			} {
				body := fmt.Sprintf(`{"content":%q,"original":%q}`, "---\n"+option.line+"\n---\nWork", change.original)
				response := send(e, http.MethodPut, target+change.name, body, nil)
				if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "invalid_prompt") || !strings.Contains(response.Body.String(), `"fields":{"`+option.field+`":`) {
					t.Errorf("%s %s: %d %s", target, option.line, response.Code, response.Body)
				}
				if got := inboxTexts(t, s); len(got) != 1 || got[name] != "Original" {
					t.Errorf("inbox changed: %q", got)
				}
				if len(remote.prompts) != 1 || string(remote.prompts[name]) != "Original" {
					t.Errorf("remote changed: %q", remote.prompts)
				}
			}
		}
	}
	const valid = "---\ntimeout: !!str 1h\nmax_retries: !!int 0\n---\nWork"
	for _, target := range []string{"/api/prompts/", "/api/sources/remote/prompts/"} {
		body := fmt.Sprintf(`{"content":%q,"original":%q}`, valid, name)
		response := send(e, http.MethodPut, target+name, body, nil)
		if response.Code != http.StatusOK {
			t.Errorf("valid options refused at %s: %d %s", target, response.Code, response.Body)
		}
	}
	if inboxTexts(t, s)[name] != valid || string(remote.prompts[name]) != valid {
		t.Fatal("valid front matter was changed during saving")
	}
	// A wrong option is refused whatever else is wrong, here an empty body.
	if response := send(e, http.MethodPut, "/api/prompts/"+name, `{"content":"---\ntimeout: abc\n---\n","original":"`+name+`"}`, nil); response.Code != http.StatusUnprocessableEntity {
		t.Errorf("wrong timeout with an empty body: %d %s", response.Code, response.Body)
	}
	// Another problem of the parser stays a warning in the list: the editor has no field to mend it.
	const unknown = "---\ncolour: opus\n---\nWork"
	for _, target := range []string{"/api/prompts/", "/api/sources/remote/prompts/"} {
		body := fmt.Sprintf(`{"content":%q,"original":%q}`, unknown, name)
		response := send(e, http.MethodPut, target+name, body, nil)
		if response.Code != http.StatusOK {
			t.Errorf("unknown key refused at %s: %d %s", target, response.Code, response.Body)
		}
	}
	if inboxTexts(t, s)[name] != unknown || string(remote.prompts[name]) != unknown {
		t.Fatal("a prompt with an unknown key was not saved")
	}
}

// inboxTexts is every prompt file of the inbox with its text.
func inboxTexts(t *testing.T, s *settings) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(s.folder("inbox"))
	must(t, err)
	texts := map[string]string{}
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			texts[entry.Name()] = string(mustRead(t, filepath.Join(s.folder("inbox"), entry.Name())))
		}
	}
	return texts
}

func TestHistoryEnqueueDraft(t *testing.T) {
	putBack := func(t *testing.T, e *engine, run, step, extra string) (int, map[string]any) {
		t.Helper()
		response, answer := historyCall(t, e, "POST", "/api/history/enqueue", fmt.Sprintf(`{"items":[{"run":%q,"step":%q%s}],"draft":true}`, run, step, extra))
		return response.Code, answer
	}
	nameOf := func(t *testing.T, e *engine, run, step, extra string) string {
		t.Helper()
		code, answer := putBack(t, e, run, step, extra)
		if code != http.StatusOK || answer["message"] != "Put back as a draft." {
			t.Fatalf("answered %d %v", code, answer)
		}
		return fieldText(enqueueItems(t, answer)[0].(map[string]any)["name"])
	}

	t.Run("names", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		run := enqueueRun(t, e, s, historyInboxPrompt(s, "1a-again.md", "Again"), prompt{Name: "notes.md", Chain: "b", Raw: []byte("Notes")})
		if name := nameOf(t, e, run, "1a-again.md", ""); name != "again.md" {
			t.Errorf("name = %s", name)
		}
		if name := nameOf(t, e, run, "notes.md", ""); name != "notes.md" {
			t.Errorf("a name that fits no step = %s", name)
		}
		if name := nameOf(t, e, run, "notes.md", `,"name":"3c-chosen.md"`); name != "chosen.md" {
			t.Errorf("a chosen name = %s", name)
		}
		if start := statusStart(t, e); start["ok"] != false {
			t.Errorf("a start takes a draft: %v", start)
		}
		got := inboxTexts(t, s)
		if len(got) != 3 || got["again.md"] != "Again" || got["notes.md"] != "Notes" || got["chosen.md"] != "Notes" {
			t.Errorf("inbox = %q", got)
		}
	})

	t.Run("taken", func(t *testing.T) {
		got := captureEvents(t)
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		run := enqueueRun(t, e, s, historyInboxPrompt(s, "1a-again.md", "Again"))
		scheduleFile(t, s, "again.md", "Taken")
		code, answer := putBack(t, e, run, "1a-again.md", "")
		if code != http.StatusConflict || answer["code"] != "name_taken" || !strings.Contains(fieldText(answer["error"]), "again.md") {
			t.Fatalf("answered %d %v", code, answer)
		}
		if record := one(t, got, "prompt.enqueue_refused"); !is(record, "file", "again.md") {
			t.Errorf("refused: %+v", record)
		}
		response, _ := historyCall(t, e, "POST", "/api/history/enqueue", fmt.Sprintf(`{"items":[{"run":%q,"step":"1a-again.md"}],"on_conflict":"rename","draft":true}`, run))
		if texts := inboxTexts(t, s); response.Code != http.StatusOK || len(texts) != 2 || texts["again-2.md"] != "Again" || texts["again.md"] != "Taken" {
			t.Errorf("rename answered %d %s, inbox = %q", response.Code, response.Body, texts)
		}
	})

	t.Run("its own source decides", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		remote := namedMemorySource("remote", 5*time.Second)
		e := withSources(t, s, remote)
		p := historyInboxPrompt(s, "1a-again.md", "Again")
		run := enqueueRun(t, e, s, p)
		if name := nameOf(t, e, run, p.Name, ""); name != "1a-again.md" {
			t.Errorf("in the inbox, which does not run files by name: %s", name)
		}
		if name := nameOf(t, e, run, p.Name, `,"source":"remote"`); name != "again.md" || string(remote.prompts["again.md"]) != "Again" {
			t.Errorf("in a source that does: %s, %q", name, remote.prompts)
		}
	})

	t.Run("a new name that a start would take", func(t *testing.T) {
		got := captureEvents(t)
		s := quietSettings(t, func(c config) { c["chains"]["pattern"] = anyPosition })
		e := idleEngine(t, s)
		run := enqueueRun(t, e, s, historyInboxPrompt(s, "1a-again.md", "Again"))
		scheduleFile(t, s, "again.md", "Taken")
		response, answer := historyCall(t, e, "POST", "/api/history/enqueue", fmt.Sprintf(`{"items":[{"run":%q,"step":"1a-again.md"}],"on_conflict":"rename","draft":true}`, run))
		if response.Code != http.StatusUnprocessableEntity || answer["code"] != "invalid_name" || len(inboxTexts(t, s)) != 1 {
			t.Fatalf("answered %d %v, inbox = %q", response.Code, answer, inboxTexts(t, s))
		}
		if record := one(t, got, "prompt.enqueue_refused"); !is(record, "file", "again-2.md") || !is(record, "why", "invalid_name") {
			t.Errorf("refused: %+v", record)
		}
	})
}
