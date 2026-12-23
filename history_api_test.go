package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// listed sends GET /api/history with a query, below server.base_path, and
// returns the answer and its items.
func listed(t *testing.T, e *engine, query string) (map[string]any, []map[string]any) {
	t.Helper()
	e.mu.Lock()
	base := e.s.str("server", "base_path")
	e.mu.Unlock()
	response, list := historyCall(t, e, "GET", base+"/api/history"+query, "")
	if response.Code != 200 {
		t.Fatalf("GET /api/history%s answered %d %s", query, response.Code, response.Body)
	}
	var items []map[string]any
	for _, item := range list["items"].([]any) {
		items = append(items, item.(map[string]any))
	}
	return list, items
}

// historyNames are the run/step of the entries.
func historyNames(items []map[string]any) []string {
	var names []string
	for _, item := range items {
		names = append(names, fmt.Sprint(item["run"], "/", item["step"]))
	}
	return names
}

// writeHistorySince sets when this release first looked at history.
func writeHistorySince(t *testing.T, s *settings, since string) {
	t.Helper()
	write(t, filepath.Join(s.folder("results"), historySinceFile), since)
}

func TestHistoryList(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		list, items := listed(t, e, "")
		if len(items) != 0 || list["next_cursor"] != nil || list["keep_days"] != float64(7) || list["kept_since"] == nil || list["retention_issue"] != nil {
			t.Fatalf("an empty history: %v", list)
		}
		if !strings.Contains(send(e, "GET", "/api/history", "", nil).Body.String(), `"items":[]`) {
			t.Error("no items are not an empty list")
		}
	})
	t.Run("entries", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["server"]["base_path"] = "/night" })
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2026-01-01T00:00:00Z")
		ended := time.Date(2026, 12, 18, 5, 12, 0, 0, time.UTC)
		id := finishedHistoryRun(t, e, ended, "schedule",
			historyInboxPrompt(s, "01a-refactor.md", "---\nmodel: m\n---\n\n## Refactor \x07the parser\nThen test it"),
			historyInboxPrompt(s, "02a-tests.md", "Tests"))
		locked(e, id, func(r *run) {
			r.getStep("01a-refactor.md").Report, r.getStep("01a-refactor.md").Page = "ready", true
		})
		e.mu.Lock()
		schedule, err := e.createRun(ended.Add(time.Hour), []prompt{{Name: "prompt.md", Chain: "a", Order: 1, Slug: "monday-review", Raw: []byte("Review")}}, &origin{ScheduleID: "monday-review"}, nil, "recurring")
		e.mu.Unlock()
		must(t, err)
		again := finishedHistoryRun(t, e, ended.Add(2*time.Hour), "rerun", prompt{Name: "01a-refactor.md", Chain: "a", Order: 1, Slug: "refactor", Raw: []byte("Again"), Source: "lab", RerunOf: &rerunOf{Run: id, Step: "01a-refactor.md", Edited: true}})

		list, items := listed(t, e, "")
		if names := historyNames(items); strings.Join(names, " ") != again+"/01a-refactor.md "+schedule.ID+"/prompt.md "+id+"/01a-refactor.md "+id+"/02a-tests.md" {
			t.Fatalf("the list is in the order %v", names)
		}
		if list["keep_days"] != float64(7) || list["kept_since"] != "2026-01-01T00:00:00Z" {
			t.Errorf("the list says %v", list)
		}
		first := items[2]
		want := map[string]any{
			"run": id, "step": "01a-refactor.md", "chain": "a", "slug": "refactor", "trigger": "schedule", "schedule": "", "source": "",
			"rerun_of": nil, "status": "done", "attempts": float64(1), "started": "2026-12-18T04:12:00Z", "finished": "2026-12-18T05:12:00Z",
			"run_finished": "2026-12-18T05:12:00Z", "prompt": "kept", "removes_at": "2026-12-25T05:12:00Z", "title": "Refactor  the parser",
			"bytes": float64(len("---\nmodel: m\n---\n\n## Refactor \x07the parser\nThen test it")), "report": "ready", "page": true, "output": nil,
		}
		for key, value := range want {
			if fmt.Sprint(first[key]) != fmt.Sprint(value) {
				t.Errorf("%s is %v, want %v", key, first[key], value)
			}
		}
		links := first["links"].(map[string]any)
		if links["answer"] != "/night/results/"+id+"/01a-refactor.md" || links["report"] != "/night/responses/"+id+"/01a-refactor.html" || links["page"] != "/night/pages/"+id+"/01a-refactor.html" {
			t.Errorf("links: %v", links)
		}
		if links := items[3]["links"].(map[string]any); len(links) != 1 || links["answer"] == nil {
			t.Errorf("the links of a step without report or page: %v", links)
		}
		recurring := items[1]
		if recurring["trigger"] != "recurring" || recurring["schedule"] != "monday-review" || recurring["removes_at"] != nil || recurring["status"] != "queued" || len(recurring["links"].(map[string]any)) != 0 {
			t.Errorf("an unfinished recurring step: %v", recurring)
		}
		rerun := items[0]
		if rerun["trigger"] != "rerun" || rerun["source"] != "lab" || fmt.Sprint(rerun["rerun_of"]) != fmt.Sprintf("map[edited:true run:%s step:01a-refactor.md]", id) {
			t.Errorf("a rerun: %v", rerun)
		}
		for query, wantNames := range map[string]string{
			"?q=MONDAY":            schedule.ID + "/prompt.md",
			"?q=lab":               again + "/01a-refactor.md",
			"?q=tests":             id + "/02a-tests.md",
			"?q=" + id[:7]:         again + "/01a-refactor.md " + schedule.ID + "/prompt.md " + id + "/01a-refactor.md " + id + "/02a-tests.md",
			"?status=queued":       schedule.ID + "/prompt.md",
			"?run=" + id:           id + "/01a-refactor.md " + id + "/02a-tests.md",
			"?run=2026-01-01_0000": "",
			"?recurring=true":      schedule.ID + "/prompt.md",
			"?recurring=false":     again + "/01a-refactor.md " + id + "/01a-refactor.md " + id + "/02a-tests.md",
			"?limit=1&status=done": again + "/01a-refactor.md",
		} {
			if _, items := listed(t, e, query); strings.Join(historyNames(items), " ") != wantNames {
				t.Errorf("%s lists %v, want %s", query, historyNames(items), wantNames)
			}
		}
		for _, query := range []string{"?status=finished", "?recurring=yes", "?run=..", "?limit=0", "?limit=201", "?cursor=no*cursor"} {
			if response, answer := historyCall(t, e, "GET", "/night/api/history"+query, ""); response.Code != 400 || answer["code"] != "invalid_request" {
				t.Errorf("%s answered %d %s", query, response.Code, response.Body)
			}
		}
	})
	t.Run("pages", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		var want []string
		for run := 0; run < 25; run++ {
			var items []prompt
			for step := 0; step < 10; step++ {
				items = append(items, historyInboxPrompt(s, fmt.Sprintf("%da-step.md", step+1), "Step"))
			}
			id := finishedHistoryRun(t, e, time.Now().Add(time.Duration(run)*time.Minute), "manual", items...)
			var names []string
			for step := 0; step < 10; step++ {
				names = append(names, fmt.Sprintf("%s/%da-step.md", id, step+1))
			}
			want = append(names, want...)
		}
		var got []string
		var cursors []string
		query := "?limit=100"
		for page := 0; ; page++ {
			list, items := listed(t, e, query)
			got = append(got, historyNames(items)...)
			if list["next_cursor"] == nil {
				if page != 2 || len(items) != 50 {
					t.Errorf("the last page is page %d with %d items", page, len(items))
				}
				break
			}
			cursors = append(cursors, list["next_cursor"].(string))
			query = "?limit=100&cursor=" + url.QueryEscape(list["next_cursor"].(string))
		}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Fatalf("the pages list\n%v\nwant\n%v", got, want)
		}
		gone, _, _ := strings.Cut(want[99], "/")
		locked(e, gone, func(r *run) { r.Archive = &outputState{State: "removed", At: time.Now().UTC(), KeepDays: 7} })
		if response, answer := historyCall(t, e, "GET", "/api/history?limit=100&cursor="+url.QueryEscape(cursors[0]), ""); response.Code != 409 || answer["code"] != "list_changed" {
			t.Errorf("a cursor whose entry went answered %d %s", response.Code, response.Body)
		}
		if _, items := listed(t, e, "?run="+gone); len(items) != 0 {
			t.Errorf("the run whose copies went still lists %v", historyNames(items))
		}
	})
	t.Run("removes_at", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["history"]["keep_days"] = 1 })
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2026-01-01T00:00:00Z")
		at := func(year int, month time.Month, day, hour, minute int) time.Time {
			return time.Date(year, month, day, hour, minute, 0, 0, s.zone)
		}
		for _, c := range []struct {
			ended, removes time.Time
			hours          float64
		}{
			{at(2026, 10, 24, 17, 30), at(2026, 10, 25, 17, 30), 25}, // Asia/Jerusalem falls back in the night.
			{at(2027, 3, 25, 17, 30), at(2027, 3, 26, 17, 30), 23},   // and springs forward.
			{at(2026, 6, 1, 9, 0), at(2026, 6, 2, 9, 0), 24},
		} {
			id := finishedHistoryRun(t, e, c.ended, "manual", historyInboxPrompt(s, "1a-dst.md", "DST"))
			_, items := listed(t, e, "?run="+id)
			if items[0]["removes_at"] != c.removes.UTC().Format(time.RFC3339) || c.removes.Sub(c.ended).Hours() != c.hours {
				t.Errorf("a run that ended at %s goes at %v, want %s after %v hours", c.ended, items[0]["removes_at"], c.removes.UTC().Format(time.RFC3339), c.hours)
			}
		}
		// A run that ended before this release first looked counts from then.
		writeHistorySince(t, s, "2026-12-01T10:00:00Z")
		id := finishedHistoryRun(t, e, at(2026, 11, 1, 12, 0), "manual", historyInboxPrompt(s, "1a-old.md", "Old"))
		if _, items := listed(t, e, "?run="+id); items[0]["removes_at"] != "2026-12-02T10:00:00Z" {
			t.Errorf("an old run goes at %v, want a day after the first look", items[0]["removes_at"])
		}
		forever := *s
		forever.values = cloneConfig(s.values)
		forever.values["history"]["keep_days"] = 0
		e.mu.Lock()
		e.s = &forever
		e.mu.Unlock()
		if list, items := listed(t, e, "?run="+id); items[0]["removes_at"] != nil || list["keep_days"] != float64(0) {
			t.Errorf("with keep_days 0 the copy goes at %v", items[0]["removes_at"])
		}
	})
	t.Run("marker", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		id := finishedHistoryRun(t, e, time.Now(), "manual", historyInboxPrompt(s, "1a-one.md", "One"))
		since := filepath.Join(s.folder("results"), historySinceFile)
		for _, damage := range []struct {
			name   string
			damage func()
		}{
			{"a folder", func() { must(t, os.Mkdir(since, 0700)) }},
			{"not dated", func() { must(t, os.RemoveAll(since)); write(t, since, "yesterday") }},
		} {
			name := damage.name
			damage.damage()
			list, items := listed(t, e, "")
			issue, _ := list["retention_issue"].(string)
			if !strings.Contains(issue, historySinceFile) || list["kept_since"] != nil || len(items) != 1 || items[0]["removes_at"] != nil || items[0]["run"] != id {
				t.Errorf("with %s as the marker the list says %v", name, list)
			}
		}
		must(t, os.RemoveAll(since))
		before := time.Now().Add(-time.Second)
		list, _ := listed(t, e, "")
		written, err := os.ReadFile(since)
		must(t, err)
		first, err := time.Parse(time.RFC3339, string(written))
		if err != nil || first.Before(before.Truncate(time.Second)) || list["kept_since"] != string(written) || list["retention_issue"] != nil {
			t.Errorf("the marker is %q after the first look, and the list says %v", written, list)
		}
		listed(t, e, "")
		if again, _ := os.ReadFile(since); !bytes.Equal(again, written) {
			t.Errorf("a second look wrote the marker again: %s", again)
		}
	})
	t.Run("unreadable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores file permissions")
		}
		got := captureEvents(t)
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		id := finishedHistoryRun(t, e, time.Now(), "manual", historyInboxPrompt(s, "1a-locked.md", "Locked"), historyInboxPrompt(s, "2a-gone.md", "Gone"))
		must(t, os.Remove(archivedPath(s, id, "2a-gone.md")))
		if _, items := listed(t, e, ""); len(items) != 2 || items[1]["prompt"] != "missing" || len(got.named("request.failed")) != 0 {
			t.Fatalf("a missing copy is listed as %v", items)
		}
		must(t, os.Chmod(archivedPath(s, id, "1a-locked.md"), 0))
		response, answer := historyCall(t, e, "GET", "/api/history", "")
		if response.Code != 500 || answer["code"] != "internal_error" {
			t.Errorf("a copy that cannot be read answered %d %s", response.Code, response.Body)
		}
		failed := got.named("request.failed")
		wantRequestFailed(t, failed, "GET", "/api/history", 500)
		if len(failed) != 1 || !strings.Contains(fieldText(failed[0].Data["err"]), "1a-locked.md") {
			t.Errorf("request.failed: %+v", failed)
		}
	})
	t.Run("many", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		const total = 100000
		started := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		runs := make([]*run, 0, total)
		for i := total; i > 0; i-- {
			at := started.Add(time.Duration(i) * time.Minute)
			runs = append(runs, &run{ID: fmt.Sprintf("r%06d", i), Started: at, Finished: at, Steps: []*step{{Name: "1a-work.md", Chain: "a", Slug: "work", Status: "done", Attempts: 1}}})
		}
		e.mu.Lock()
		e.runs = runs
		e.mu.Unlock()
		opens := countArchiveOpens(t)
		list, items := listed(t, e, "?limit=50")
		if len(items) != 50 || items[0]["run"] != fmt.Sprintf("r%06d", total) || items[0]["prompt"] != "missing" || opens.Load() != 50 {
			t.Fatalf("a page of %d entries opened %d copies: %v", len(items), opens.Load(), items[0])
		}
		listed(t, e, "?limit=50&cursor="+url.QueryEscape(list["next_cursor"].(string)))
		if _, items := listed(t, e, "?q=r000001"); len(items) != 1 || opens.Load() != 101 {
			t.Errorf("three pages opened %d copies", opens.Load())
		}
	})
}

func TestHistoryRead(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	text := "---\nmodel: big\nmax_retries: 2\n---\n# Plan the week\nThen do it\r\n"
	large := append(bytes.Repeat([]byte("x"), maxRequestBytes), "!"...)
	broken := []byte("# Bytes \xff\xfe\nhere\n")
	e.mu.Lock()
	r, err := e.createRun(time.Now(), []prompt{
		historyInboxPrompt(s, "1a-plan.md", text),
		{Name: "1b-broken.md", Chain: "b", Order: 1, Slug: "broken", Raw: broken},
		{Name: "1c-large.md", Chain: "c", Order: 1, Slug: "large", Raw: large},
		{Name: "1d-refused.md", Chain: "d", Order: 1, Slug: "refused", Raw: []byte("---\ntimeout: soon\n---\nWork")},
		{Name: "1e-missing.md", Chain: "e", Order: 1, Slug: "missing", Raw: []byte("Missing")},
	}, nil, nil, "manual")
	e.mu.Unlock()
	must(t, err)
	recurring := finishedHistoryRun(t, e, time.Now(), "recurring", prompt{Name: "prompt.md", Chain: "a", Order: 1, Slug: "monday-review", Raw: []byte("Review the week")})
	read := func(name string) (int, map[string]any) {
		response, answer := historyCall(t, e, "GET", "/api/history/"+r.ID+"/"+name, "")
		return response.Code, answer
	}
	t.Run("kept", func(t *testing.T) {
		code, detail := read("1a-plan.md")
		options, _ := detail["options"].(map[string]any)
		if code != 200 || detail["content"] != text || detail["utf8"] != true || detail["too_large"] != false || detail["digest"] != digest([]byte(text)) ||
			detail["issue"] != "" || detail["title"] != "Plan the week" || detail["prompt"] != "kept" || options["model"] != "big" || options["max_retries"] != float64(2) || detail["status"] != "queued" {
			t.Fatalf("%d %v", code, detail)
		}
		response, detail := historyCall(t, e, "GET", "/api/history/"+recurring+"/prompt.md", "")
		if response.Code != 200 || detail["issue"] != "" || detail["chain"] != "a" || detail["content"] != "Review the week" {
			t.Errorf("a recurring prompt: %d %v", response.Code, detail)
		}
		if code, detail := read("1d-refused.md"); code != 200 || detail["issue"] != "timeout must be a positive duration" {
			t.Errorf("a copy that would not run: %d %v", code, detail)
		}
	})
	t.Run("not utf8", func(t *testing.T) {
		code, detail := read("1b-broken.md")
		if code != 200 || detail["content"] != nil || detail["utf8"] != false || detail["too_large"] != false || detail["digest"] != digest(broken) || detail["title"] != "Bytes \uFFFD" {
			t.Errorf("%d %v", code, detail)
		}
	})
	t.Run("large", func(t *testing.T) {
		code, detail := read("1c-large.md")
		if code != 200 || detail["content"] != nil || detail["utf8"] != true || detail["too_large"] != true || detail["bytes"] != float64(len(large)) || detail["digest"] != digest(large) {
			t.Errorf("%d %v", code, detail["too_large"])
		}
		if response := send(e, "GET", "/api/history/"+r.ID+"/1c-large.md/raw", "", nil); response.Code != 200 || !bytes.Equal(response.Body.Bytes(), large) {
			t.Errorf("raw of a large copy answered %d with %d bytes", response.Code, response.Body.Len())
		}
	})
	t.Run("missing", func(t *testing.T) {
		must(t, os.Remove(archivedPath(s, r.ID, "1e-missing.md")))
		for _, path := range []string{"/api/history/" + r.ID + "/1e-missing.md", "/api/history/" + r.ID + "/1e-missing.md/raw"} {
			if response, answer := historyCall(t, e, "GET", path, ""); response.Code != 410 || answer["code"] != "prompt_missing" {
				t.Errorf("%s answered %d %s", path, response.Code, response.Body)
			}
		}
		_, items := listed(t, e, "?run="+r.ID+"&q=missing")
		if len(items) != 1 || items[0]["prompt"] != "missing" || items[0]["bytes"] != float64(0) || items[0]["title"] != "" {
			t.Errorf("a missing copy is listed as %v", items)
		}
		// A link in the archive is not a copy.
		target := filepath.Join(t.TempDir(), "secret")
		write(t, target, "secret")
		must(t, os.Symlink(target, archivedPath(s, r.ID, "1e-missing.md")))
		if code, answer := read("1e-missing.md"); code != 410 || answer["code"] != "prompt_missing" {
			t.Errorf("a link answered %d %v", code, answer)
		}
	})
	t.Run("removed", func(t *testing.T) {
		id := finishedHistoryRun(t, e, time.Now(), "manual", historyInboxPrompt(s, "1a-gone.md", "Gone"))
		locked(e, id, func(r *run) { r.Archive = &outputState{State: "removed", At: time.Now().UTC(), KeepDays: 3} })
		for _, path := range []string{"/api/history/" + id + "/1a-gone.md", "/api/history/" + id + "/1a-gone.md/raw"} {
			response, answer := historyCall(t, e, "GET", path, "")
			if response.Code != 410 || answer["code"] != "prompt_removed" || !strings.Contains(fmt.Sprint(answer["error"]), "removed 3 days after it ended") {
				t.Errorf("%s answered %d %s", path, response.Code, response.Body)
			}
		}
		if _, items := listed(t, e, "?run="+id); len(items) != 0 {
			t.Errorf("removed copies are listed: %v", items)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		for _, path := range []string{"/api/history/2026-01-01_0000/1a-plan.md", "/api/history/" + r.ID + "/9z-none.md", "/api/history/" + r.ID + "/9z-none.md/raw"} {
			if response, answer := historyCall(t, e, "GET", path, ""); response.Code != 404 || answer["code"] != "not_found" {
				t.Errorf("%s answered %d %s", path, response.Code, response.Body)
			}
		}
	})
}

// TestHistoryRaw: the copy as it is, for a download.
func TestHistoryRaw(t *testing.T) {
	s := quietSettings(t, func(c config) { c["server"]["base_path"] = "/night" })
	e := idleEngine(t, s)
	original := []byte("\uFEFF# Ünïcode\r\ntrailing   \r\n\x00end")
	prompts(t, s, map[string]string{"1a-raw file.md": string(original)})
	r, err := triggered(e, "schedule")
	must(t, err)
	response := send(e, "GET", "/night/api/history/"+r.ID+"/1a-raw%20file.md/raw", "", nil)
	header := response.Header()
	if response.Code != 200 || !bytes.Equal(response.Body.Bytes(), original) {
		t.Fatalf("raw answered %d with %q", response.Code, response.Body)
	}
	for key, want := range map[string]string{
		"Content-Type": "text/markdown; charset=utf-8", "Content-Disposition": `attachment; filename="1a-raw file.md"`,
		"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff", "Content-Length": fmt.Sprint(len(original)),
	} {
		if header.Get(key) != want {
			t.Errorf("%s is %q, want %q", key, header.Get(key), want)
		}
	}
	if _, err := os.Stat(filepath.Join(s.folder("inbox"), "1a-raw file.md")); !os.IsNotExist(err) {
		t.Error("move mode left the original in the inbox")
	}
}

// TestHistoryRoutes: names, methods and the checks every route of the API has.
func TestHistoryRoutes(t *testing.T) {
	s := quietSettings(t, func(c config) {
		c["server"]["username"] = "night"
		c["server"]["password"] = "history-routes-pass"
	})
	e := idleEngine(t, s)
	id := finishedHistoryRun(t, e, time.Now(), "manual", historyInboxPrompt(s, "1a-one.md", "One"))
	call := func(method, path string, change func(*http.Request)) (int, string, http.Header) {
		response := send(e, method, path, "{}", func(req *http.Request) {
			req.SetBasicAuth("night", "history-routes-pass")
			if change != nil {
				change(req)
			}
		})
		return response.Code, response.Body.String(), response.Header()
	}
	for _, c := range []struct {
		method, path string
		status       int
		code, allow  string
	}{
		{"GET", "/api/history", 200, "", ""},
		{"GET", "/api/history/", 200, "", ""},
		{"GET", "/api/history/" + id + "/1a-one.md", 200, "", ""},
		{"GET", "/api/history/" + id + "/..", 400, "invalid_request", ""},
		{"GET", "/api/history/../1a-one.md/raw", 400, "invalid_request", ""},
		{"GET", "/api/history/" + id + "/.hidden.md", 400, "invalid_request", ""},
		{"GET", "/api/history/" + id + "/a%5Cb.md", 400, "invalid_request", ""},
		{"GET", "/api/history/" + id + "/a%2Fb.md", 404, "not_found", ""},
		{"GET", "/api/history/" + id + "/1a-one.md/text", 404, "not_found", ""},
		{"GET", "/api/history/" + id, 404, "not_found", ""},
		{"GET", "/api/history/nowhere/1a-one.md", 404, "not_found", ""},
		{"POST", "/api/history", 405, "method_not_allowed", "GET"},
		{"GET", "/api/history/enqueue", 405, "method_not_allowed", "POST"},
		{"DELETE", "/api/history/" + id + "/1a-one.md", 405, "method_not_allowed", "GET"},
		{"PUT", "/api/history/" + id + "/1a-one.md/raw", 405, "method_not_allowed", "GET"},
	} {
		status, body, header := call(c.method, c.path, nil)
		if status != c.status || c.code != "" && !strings.Contains(body, `"code":"`+c.code+`"`) || header.Get("Allow") != c.allow || header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s answered %d %s (Allow %q), want %d %s", c.method, c.path, status, body, header.Get("Allow"), c.status, c.code)
		}
	}
	for _, path := range []string{"/api/history/enqueue"} {
		if status, body, _ := call("POST", path, func(req *http.Request) { req.Header.Set("Content-Type", "text/plain") }); status != 415 {
			t.Errorf("POST %s as text answered %d %s", path, status, body)
		}
		if status, body, _ := call("POST", path, func(req *http.Request) { req.Header.Set("Sec-Fetch-Site", "cross-site") }); status != 403 {
			t.Errorf("POST %s from another site answered %d %s", path, status, body)
		}
	}
	for _, path := range []string{"/api/history", "/api/history/" + id + "/1a-one.md/raw"} {
		if status, _, _ := call("GET", path, func(req *http.Request) { req.SetBasicAuth("night", "wrong") }); status != 401 {
			t.Errorf("GET %s with a wrong password answered %d", path, status)
		}
	}
}
