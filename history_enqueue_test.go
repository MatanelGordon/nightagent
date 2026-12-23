package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func enqueueRun(t *testing.T, e *engine, s *settings, items ...prompt) string {
	t.Helper()
	return finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", items...)
}

func enqueueOne(t *testing.T, e *engine, run, step, extra string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	body := fmt.Sprintf(`{"items":[{"run":%q,"step":%q%s}]}`, run, step, extra)
	return historyCall(t, e, "POST", "/api/history/enqueue", body)
}

func enqueueItems(t *testing.T, answer map[string]any) []any {
	t.Helper()
	items, ok := answer["items"].([]any)
	if !ok {
		t.Fatalf("answer has no items: %+v", answer)
	}
	return items
}

func TestHistoryEnqueue(t *testing.T) {
	t.Run("waiting name and rename", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		e := idleEngine(t, s)
		p := prompt{Name: "prompt.md", Chain: "a", Order: 1, Slug: "report", Raw: []byte("Report")}
		run := enqueueRun(t, e, s, p)
		write(t, filepath.Join(s.folder("inbox"), "prompt.md"), "Taken")
		response, answer := historyCall(t, e, "POST", "/api/history/enqueue", fmt.Sprintf(`{"items":[{"run":%q,"step":%q}],"on_conflict":"rename"}`, run, p.Name))
		if response.Code != http.StatusOK || len(enqueueItems(t, answer)) != 1 {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		if b, err := os.ReadFile(filepath.Join(s.folder("inbox"), "prompt-2.md")); err != nil || string(b) != "Report" {
			t.Fatalf("renamed waiting file is %q (%v)", b, err)
		}
	})

	t.Run("limits", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		for name, body := range map[string]string{
			"empty":     `{"items":[]}`,
			"unknown":   `{"items":[],"tomorrow":true}`,
			"conflict":  `{"items":[{"run":"r","step":"s"}],"on_conflict":"replace"}`,
			"duplicate": `{"items":[{"run":"r","step":"s"},{"run":"r","step":"s"}]}`,
		} {
			t.Run(name, func(t *testing.T) {
				response, answer := historyCall(t, e, "POST", "/api/history/enqueue", body)
				if response.Code != http.StatusBadRequest || answer["code"] != "invalid_request" {
					t.Fatalf("answered %d %s", response.Code, response.Body)
				}
			})
		}
		items := make([]map[string]string, 201)
		for i := range items {
			items[i] = map[string]string{"run": "r", "step": fmt.Sprintf("%da-x.md", i+1)}
		}
		body, err := json.Marshal(map[string]any{"items": items})
		must(t, err)
		response := send(e, "POST", "/api/history/enqueue", string(body), nil)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `"code":"invalid_request"`) {
			t.Fatalf("201 items answered %d %s", response.Code, response.Body)
		}
		response = send(e, "POST", "/api/history/enqueue", `{"items":[],"padding":"`+strings.Repeat("x", maxRequestBytes)+`"}`, nil)
		if response.Code != http.StatusRequestEntityTooLarge || !strings.Contains(response.Body.String(), `"code":"too_large"`) {
			t.Fatalf("large body answered %d %s", response.Code, response.Body)
		}
	})

	t.Run("missing", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		name := "1a-missing.md"
		run := enqueueRun(t, e, s, historyInboxPrompt(s, name, "Missing"))
		must(t, os.Remove(archivedPath(s, run, name)))
		response, answer := enqueueOne(t, e, run, name, "")
		if response.Code != http.StatusGone || answer["code"] != "prompt_missing" {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
	})

	t.Run("invalid", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		name := "1a-invalid.md"
		run := enqueueRun(t, e, s, historyInboxPrompt(s, name, "Valid"))
		response, answer := enqueueOne(t, e, run, name, `,"content":"---\nunknown: true\n---\nBad"`)
		if response.Code != http.StatusUnprocessableEntity || answer["code"] != "invalid_prompt" {
			t.Fatalf("invalid prompt answered %d %s", response.Code, response.Body)
		}
		response, answer = enqueueOne(t, e, run, name, `,"name":"../bad.md"`)
		if response.Code != http.StatusUnprocessableEntity || answer["code"] != "invalid_name" {
			t.Fatalf("invalid name answered %d %s", response.Code, response.Body)
		}
	})

	t.Run("recurring name", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		p := prompt{Name: "prompt.md", Chain: "a", Order: 1, Slug: "monday-review", Raw: []byte("Review")}
		run := enqueueRun(t, e, s, p)
		response, answer := enqueueOne(t, e, run, p.Name, "")
		if response.Code != http.StatusOK || len(enqueueItems(t, answer)) != 1 {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		if b, err := os.ReadFile(filepath.Join(s.folder("inbox"), "1a-monday-review.md")); err != nil || string(b) != "Review" {
			t.Fatalf("waiting file is %q (%v)", b, err)
		}

		s = quietSettings(t, func(c config) { c["chains"]["pattern"] = `^task-(\d+)-([a-z])-(.+)\.md$` })
		e = idleEngine(t, s)
		run = enqueueRun(t, e, s, p)
		response, answer = enqueueOne(t, e, run, p.Name, "")
		if response.Code != http.StatusUnprocessableEntity || answer["code"] != "name_required" {
			t.Fatalf("custom pattern answered %d %s", response.Code, response.Body)
		}
	})

	t.Run("conflicts", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		one := historyInboxPrompt(s, "1a-one.md", "One")
		two := historyInboxPrompt(s, "2a-two.md", "Two")
		run := enqueueRun(t, e, s, one, two)
		prompts(t, s, map[string]string{"1a-one.md": "Taken", "2a-two.md": "Taken"})
		response, answer := enqueueOne(t, e, run, one.Name, "")
		if response.Code != http.StatusConflict || answer["code"] != "name_taken" {
			t.Fatalf("taken name answered %d %s", response.Code, response.Body)
		}
		response, answer = enqueueOne(t, e, run, one.Name, `,"name":"1a-new.md"`)
		if response.Code != http.StatusConflict || answer["code"] != "position_taken" {
			t.Fatalf("taken position answered %d %s", response.Code, response.Body)
		}
		response, answer = historyCall(t, e, "POST", "/api/history/enqueue", fmt.Sprintf(`{"items":[{"run":%q,"step":%q},{"run":%q,"step":%q}],"on_conflict":"rename"}`, run, one.Name, run, two.Name))
		if response.Code != http.StatusOK || len(enqueueItems(t, answer)) != 2 {
			t.Fatalf("rename answered %d %s", response.Code, response.Body)
		}
		for name, want := range map[string]string{"1b-one.md": "One", "2b-two.md": "Two"} {
			if b, err := os.ReadFile(filepath.Join(s.folder("inbox"), name)); err != nil || string(b) != want {
				t.Errorf("%s is %q (%v), want %q", name, b, err, want)
			}
		}

		s = quietSettings(t, nil)
		e = idleEngine(t, s)
		one = historyInboxPrompt(s, "1x-run-one.md", "One source")
		one.File = "1a-source-one.md"
		two = historyInboxPrompt(s, "2y-run-two.md", "Two source")
		two.File = "2a-source-two.md"
		run = enqueueRun(t, e, s, one, two)
		prompts(t, s, map[string]string{"1a-source-one.md": "Taken", "2a-source-two.md": "Taken", "1b-blocked.md": "Taken"})
		response, answer = historyCall(t, e, "POST", "/api/history/enqueue", fmt.Sprintf(`{"items":[{"run":%q,"step":%q},{"run":%q,"step":%q}],"on_conflict":"rename"}`, run, one.Name, run, two.Name))
		if response.Code != http.StatusOK || len(enqueueItems(t, answer)) != 2 {
			t.Fatalf("source-name batch answered %d %s", response.Code, response.Body)
		}
		for _, name := range []string{"1c-source-one.md", "2c-source-two.md"} {
			if _, err := os.Stat(filepath.Join(s.folder("inbox"), name)); err != nil {
				t.Errorf("the source-name batch did not keep chain c for %s: %v", name, err)
			}
		}

		s = quietSettings(t, nil)
		e = idleEngine(t, s)
		base := historyInboxPrompt(s, "1a-full.md", "Full")
		run = enqueueRun(t, e, s, base)
		files := map[string]string{"1a-full.md": "Taken"}
		for chain := 'b'; chain <= 'z'; chain++ {
			files[fmt.Sprintf("1%c-full.md", chain)] = "Taken"
		}
		for order := 2; order <= 21; order++ {
			files[fmt.Sprintf("%da-full.md", order)] = "Taken"
		}
		prompts(t, s, files)
		body := fmt.Sprintf(`{"items":[{"run":%q,"step":%q}],"on_conflict":"rename"}`, run, base.Name)
		response, answer = historyCall(t, e, "POST", "/api/history/enqueue", body)
		if response.Code != http.StatusConflict || answer["code"] != "no_free_name" {
			t.Fatalf("full names answered %d %s", response.Code, response.Body)
		}
	})

	t.Run("source", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		got := captureEvents(t)
		p := historyInboxPrompt(s, "1a-source.md", "Source")
		p.Source = "gone"
		run := enqueueRun(t, e, s, p)
		response, answer := enqueueOne(t, e, run, p.Name, "")
		if response.Code != http.StatusConflict || answer["code"] != "source_gone" {
			t.Fatalf("gone source answered %d %s", response.Code, response.Body)
		}
		if len(got.named("prompt.enqueue_failed")) != 1 {
			t.Fatalf("the refused source wrote no failure event: %+v", got.all())
		}
		response, answer = enqueueOne(t, e, run, p.Name, `,"source":""`)
		if response.Code != http.StatusOK || len(enqueueItems(t, answer)) != 1 {
			t.Fatalf("inbox override answered %d %s", response.Code, response.Body)
		}
	})

	t.Run("source file name", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		p := historyInboxPrompt(s, "1a-run-name.md", "Source file")
		p.File = "2b-source-name.md"
		run := enqueueRun(t, e, s, p)
		response, answer := enqueueOne(t, e, run, p.Name, "")
		if response.Code != http.StatusOK || len(enqueueItems(t, answer)) != 1 {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		if b, err := os.ReadFile(filepath.Join(s.folder("inbox"), p.File)); err != nil || string(b) != "Source file" {
			t.Fatalf("source file is %q (%v)", b, err)
		}
	})

	t.Run("source unavailable", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		p := historyInboxPrompt(s, "1a-unavailable.md", "Unavailable")
		run := enqueueRun(t, e, s, p)
		body := fmt.Sprintf(`{"items":[{"run":%q,"step":%q}]}`, run, p.Name)
		req := httptest.NewRequest("POST", "/api/history/enqueue", strings.NewReader(body))
		req = req.WithContext(enqueueUnavailableContext{Context: req.Context()})
		_, err := e.historyEnqueue(httptest.NewRecorder(), req, historyRef{})
		issue := wantCode(t, err, "source_unavailable")
		if issue.Status != http.StatusServiceUnavailable || !issue.Retryable {
			t.Fatalf("unavailable source gave %+v", issue)
		}
	})

	t.Run("partial", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		ps := []prompt{historyInboxPrompt(s, "1a-first.md", "First"), historyInboxPrompt(s, "2a-second.md", "Second"), historyInboxPrompt(s, "3a-third.md", "Third")}
		run := enqueueRun(t, e, s, ps...)
		prompts(t, s, map[string]string{"2a-second.md": "Taken"})
		body := fmt.Sprintf(`{"items":[{"run":%q,"step":%q},{"run":%q,"step":%q},{"run":%q,"step":%q}]}`, run, ps[0].Name, run, ps[1].Name, run, ps[2].Name)
		response, answer := historyCall(t, e, "POST", "/api/history/enqueue", body)
		failed, _ := answer["failed"].(map[string]any)
		if response.Code != http.StatusOK || len(enqueueItems(t, answer)) != 1 || failed["index"] != float64(1) || failed["code"] != "name_taken" {
			t.Fatalf("partial answer %d: %+v", response.Code, answer)
		}
		if _, err := os.Stat(filepath.Join(s.folder("inbox"), ps[2].Name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the third item was tried: %v", err)
		}
		if string(archiveBytes(t, s, run, ps[0].Name)) != "First" {
			t.Error("putting a prompt back removed its history copy")
		}
	})

	t.Run("storage", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		p := historyInboxPrompt(s, "1a-storage.md", "Storage")
		run := enqueueRun(t, e, s, p)
		must(t, os.RemoveAll(s.folder("inbox")))
		write(t, s.folder("inbox"), "not a folder")
		response, answer := enqueueOne(t, e, run, p.Name, "")
		if response.Code != http.StatusInternalServerError || answer["code"] != "internal_error" {
			t.Fatalf("storage answered %d %s", response.Code, response.Body)
		}
	})

	t.Run("same name", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		p := historyInboxPrompt(s, "1a-same.md", "Same")
		run := enqueueRun(t, e, s, p)
		start := make(chan struct{})
		codes := make(chan int, 2)
		var wg sync.WaitGroup
		for range []int{0, 1} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				response, _ := enqueueOne(t, e, run, p.Name, "")
				codes <- response.Code
			}()
		}
		close(start)
		wg.Wait()
		close(codes)
		seen := map[int]int{}
		for code := range codes {
			seen[code]++
		}
		if seen[http.StatusOK] != 1 || seen[http.StatusConflict] != 1 {
			t.Fatalf("concurrent answers: %v", seen)
		}
		if b, err := os.ReadFile(filepath.Join(s.folder("inbox"), p.Name)); err != nil || string(b) != "Same" {
			t.Fatalf("waiting file is %q (%v)", b, err)
		}
	})

	t.Run("during snapshot", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		p := historyInboxPrompt(s, "1a-unlocked.md", "Unlocked")
		run := enqueueRun(t, e, s, p)
		link := linkPrompt
		t.Cleanup(func() { linkPrompt = link })
		linkPrompt = func(from, to string) error {
			if !e.mu.TryLock() {
				t.Error("history enqueue held e.mu during the waiting-file write")
			} else {
				e.mu.Unlock()
			}
			return link(from, to)
		}
		response, answer := enqueueOne(t, e, run, p.Name, "")
		if response.Code != http.StatusOK || answer["message"] != "Put back as a waiting file." {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
	})

	t.Run("copy read unlocked", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		p := historyInboxPrompt(s, "1a-slow-share.md", "Slow share")
		run := enqueueRun(t, e, s, p)
		open := openArchived
		t.Cleanup(func() { openArchived = open })
		openArchived = func(s *settings, runID, stepName string) (*os.File, fs.FileInfo, error) {
			if !e.mu.TryLock() {
				t.Error("history enqueue read the archived copy while holding e.mu")
			} else {
				e.mu.Unlock()
			}
			return open(s, runID, stepName)
		}
		response, _ := enqueueOne(t, e, run, p.Name, "")
		if response.Code != http.StatusOK {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		if b, err := os.ReadFile(filepath.Join(s.folder("inbox"), p.Name)); err != nil || string(b) != "Slow share" {
			t.Fatalf("waiting file is %q (%v)", b, err)
		}
	})
}

type enqueueUnavailableContext struct{ context.Context }

func (enqueueUnavailableContext) Err() error { return errSourceUnavailable }

func TestHistoryEnqueueExact(t *testing.T) {
	cases := [][]byte{
		[]byte("---\r\nmodel: test\r\n---\r\nTrailing spaces  \r\n"),
		[]byte("\xef\xbb\xbfBOM and NUL \x00\n"),
		{0xff, 0xfe, 'b', 'y', 't', 'e', 's'},
	}
	for i, raw := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			name := fmt.Sprintf("%da-exact.md", i+1)
			p := historyInboxPrompt(s, name, "placeholder")
			p.Raw = bytes.Clone(raw)
			run := enqueueRun(t, e, s, p)
			response, _ := enqueueOne(t, e, run, name, "")
			if response.Code != http.StatusOK {
				t.Fatalf("answered %d %s", response.Code, response.Body)
			}
			got, err := os.ReadFile(filepath.Join(s.folder("inbox"), name))
			must(t, err)
			if !bytes.Equal(got, raw) || !bytes.Equal(archiveBytes(t, s, run, name), raw) {
				t.Fatalf("got %q, want %q", got, raw)
			}
		})
	}
}

func TestHistoryEnqueueEndToEnd(t *testing.T) {
	s := quietSettings(t, nil)
	original := "---\nmodel: test\n---\nEnd to end\n"
	e, run := startNight(t, s, map[string]string{"1a-end-to-end.md": original})
	finish(t, e, run, ended)
	if entries, err := os.ReadDir(s.folder("inbox")); err != nil || len(entries) != 0 {
		t.Fatalf("the completed run left %v in the inbox (%v)", entries, err)
	}
	answerPath := filepath.Join(s.folder("results"), run, "1a-end-to-end.md")
	reportPath := filepath.Join(s.folder("responses"), run, "1a-end-to-end.html")
	answerBefore, err := os.ReadFile(answerPath)
	must(t, err)
	must(t, os.MkdirAll(filepath.Dir(reportPath), 0750))
	write(t, reportPath, "kept report")
	response, answer := enqueueOne(t, e, run, "1a-end-to-end.md", "")
	if response.Code != http.StatusOK || answer["message"] != "Put back as a waiting file." || len(enqueueItems(t, answer)) != 1 {
		t.Fatalf("answered %d %s", response.Code, response.Body)
	}
	waiting, err := os.ReadFile(filepath.Join(s.folder("inbox"), "1a-end-to-end.md"))
	must(t, err)
	if string(waiting) != original || string(archiveBytes(t, s, run, "1a-end-to-end.md")) != original {
		t.Fatal("the waiting file or its kept history copy changed")
	}
	answerAfter, err := os.ReadFile(answerPath)
	must(t, err)
	reportAfter, err := os.ReadFile(reportPath)
	must(t, err)
	if !bytes.Equal(answerAfter, answerBefore) || string(reportAfter) != "kept report" {
		t.Fatal("put back changed an answer or report")
	}
	e.mu.Lock()
	runs := len(e.runs)
	e.mu.Unlock()
	if runs != 1 {
		t.Fatalf("put back scheduled a run; there are %d runs", runs)
	}
}
