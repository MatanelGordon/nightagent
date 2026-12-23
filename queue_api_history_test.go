package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testQueueAPIHistory(t *testing.T) {
	t.Run("kept and edited copy", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		id := finishedHistoryRun(t, e, time.Now(), "manual", historyInboxPrompt(s, "1a-kept.md", "Kept bytes"))

		kept, keptBody := queuePost(t, e, fmt.Sprintf(`{"history":{"run":%q,"step":"1a-kept.md"},"new_chain":true}`, id))
		queuePostedID(t, kept, keptBody)
		entry := keptBody["entry"].(map[string]any)
		rerun := entry["rerun_of"].(map[string]any)
		if entry["from"] != "history" || entry["name"] != "1a-kept.md" || rerun["run"] != id || rerun["step"] != "1a-kept.md" || rerun["edited"] != nil {
			t.Fatalf("kept history entry: %v", entry)
		}

		edited, editedBody := queuePost(t, e, fmt.Sprintf(`{"name":"edited.md","history":{"run":%q,"step":"1a-kept.md","content":"Edited bytes"},"new_chain":true}`, id))
		editedID := queuePostedID(t, edited, editedBody)
		editedEntry := editedBody["entry"].(map[string]any)
		if editedEntry["rerun_of"].(map[string]any)["edited"] != true {
			t.Fatalf("edited history entry: %v", editedEntry)
		}
		detail := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue/"+editedID, ""), http.StatusOK, "")
		if detail["content"] != "Edited bytes" {
			t.Fatalf("edited content: %v", detail)
		}
	})

	t.Run("recurring name", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		e.mu.Lock()
		r, err := e.createRun(time.Now(), []prompt{{Name: "prompt.md", Chain: "a", Order: 1, Slug: "weekly", Raw: []byte("Weekly")}}, &origin{ScheduleID: "weekly"}, nil, "recurring")
		e.mu.Unlock()
		must(t, err)
		response, body := queuePost(t, e, fmt.Sprintf(`{"history":{"run":%q,"step":"prompt.md"},"new_chain":true}`, r.ID))
		queuePostedID(t, response, body)
		if body["entry"].(map[string]any)["name"] != "prompt.md" {
			t.Fatalf("recurring history name: %v", body)
		}
	})

	t.Run("linked steps", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		first := historyInboxPrompt(s, "1a-first.md", "First")
		second := historyInboxPrompt(s, "1b-second.md", "Second")
		third := historyInboxPrompt(s, "2a-join.md", "Join")
		third.After = []string{first.Name, second.Name}
		id := finishedHistoryRun(t, e, time.Now(), "manual", first, second, third)

		request := fmt.Sprintf(`{"history_steps":{"run":%q,"steps":["1a-first.md","1b-second.md","2a-join.md"]},"new_chain":true}`, id)
		response, body := queuePost(t, e, request)
		if response.Code != http.StatusCreated {
			t.Fatalf("linked history answered %d: %s", response.Code, response.Body)
		}
		entries := body["entries"].([]any)
		if len(entries) != 3 {
			t.Fatalf("linked entries: %v", body)
		}
		ids := make([]string, 3)
		for n, value := range entries {
			entry := value.(map[string]any)
			ids[n] = fmt.Sprint(entry["id"])
			if entry["from"] != "history" || entry["rerun_of"].(map[string]any)["step"] != []string{"1a-first.md", "1b-second.md", "2a-join.md"}[n] {
				t.Fatalf("history step %d: %v", n, entry)
			}
			if n == 2 {
				after := entry["after"].([]any)
				if len(after) != 2 || after[0] != ids[0] || after[1] != ids[1] {
					t.Fatalf("history step %d links: %v", n, entry)
				}
			}
		}
	})

	t.Run("a gap in the selection", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		id := finishedHistoryRun(t, e, time.Now(), "manual",
			historyInboxPrompt(s, "1a-first.md", "First"),
			historyInboxPrompt(s, "2a-second.md", "Second"),
			historyInboxPrompt(s, "3a-third.md", "Third"))
		request := fmt.Sprintf(`{"history_steps":{"run":%q,"steps":["1a-first.md","3a-third.md"]},"new_chain":true}`, id)
		response, _ := queuePost(t, e, request)
		if response.Code != http.StatusCreated {
			t.Fatalf("history with a gap answered %d: %s", response.Code, response.Body)
		}
		first, third := e.queue.Entries[0], e.queue.Entries[1]
		// 3a ran after 1a, through 2a, so it waits for 1a, as removing 2a from the queue would splice it.
		if len(third.After) != 1 || third.After[0] != first.ID || third.Chain != first.Chain {
			t.Fatalf("history with a gap: %+v then %+v", first, third)
		}
	})

	t.Run("a join without the parent of its chain", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		first := historyInboxPrompt(s, "1a-first.md", "First")
		second := historyInboxPrompt(s, "1b-second.md", "Second")
		join := historyInboxPrompt(s, "2a-join.md", "Join")
		join.After = []string{first.Name, second.Name}
		id := finishedHistoryRun(t, e, time.Now(), "manual", first, second, join)
		request := fmt.Sprintf(`{"history_steps":{"run":%q,"steps":["1b-second.md","2a-join.md"]},"new_chain":true}`, id)
		response, _ := queuePost(t, e, request)
		if response.Code != http.StatusCreated {
			t.Fatalf("a join without the parent of its chain answered %d: %s", response.Code, response.Body)
		}
		parent, child := e.queue.Entries[0], e.queue.Entries[1]
		if len(child.After) != 1 || child.After[0] != parent.ID || child.Chain != parent.Chain {
			t.Fatalf("a join without the parent of its chain: %+v then %+v", parent, child)
		}
	})

	t.Run("all or nothing", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		id := finishedHistoryRun(t, e, time.Now(), "manual",
			historyInboxPrompt(s, "1a-first.md", "First"),
			historyInboxPrompt(s, "2a-second.md", "---\nunknown: true\n---\nSecond"),
			historyInboxPrompt(s, "3a-third.md", "Third"))
		request := fmt.Sprintf(`{"history_steps":{"run":%q,"steps":["1a-first.md","2a-second.md","3a-third.md"]},"new_chain":true}`, id)
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", request), http.StatusUnprocessableEntity, "invalid_prompt")
		if len(e.queue.Entries) != 0 {
			t.Fatalf("part of invalid history was queued: %+v", e.queue.Entries)
		}

		missing := fmt.Sprintf(`{"history_steps":{"run":%q,"steps":["1a-first.md","missing.md"]},"new_chain":true}`, id)
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", missing), http.StatusNotFound, "not_found")
		if len(e.queue.Entries) != 0 {
			t.Fatalf("part of missing history was queued: %+v", e.queue.Entries)
		}
	})

	t.Run("removed and missing", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		removedID := finishedHistoryRun(t, e, time.Now(), "manual", historyInboxPrompt(s, "1a-removed.md", "Removed"))
		locked(e, removedID, func(r *run) { r.Archive = &outputState{State: "removed", At: time.Now(), KeepDays: 7} })
		removed := fmt.Sprintf(`{"history":{"run":%q,"step":"1a-removed.md"},"new_chain":true}`, removedID)
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", removed), http.StatusGone, "prompt_removed")

		missingID := finishedHistoryRun(t, e, time.Now(), "manual", historyInboxPrompt(s, "1a-missing.md", "Missing"))
		must(t, os.Remove(filepath.Join(s.folder("archive"), missingID, "1a-missing.md")))
		missing := fmt.Sprintf(`{"history":{"run":%q,"step":"1a-missing.md"},"new_chain":true}`, missingID)
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", missing), http.StatusGone, "prompt_missing")

		notFound := `{"history":{"run":"2026-01-01_0000","step":"1a-no.md"},"new_chain":true}`
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", notFound), http.StatusNotFound, "not_found")
	})

	t.Run("request shape", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		for _, body := range []string{
			`{"history_steps":{"run":"run","steps":[]},"new_chain":true}`,
			`{"history_steps":{"run":"run","steps":["one.md","one.md"]},"new_chain":true}`,
			`{"history_steps":{"run":"run","steps":["one.md"]},"after":["1a"]}`,
		} {
			queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", body), http.StatusBadRequest, "invalid_request")
		}
	})
}
