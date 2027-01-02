package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// wantChoice compares the choice of a step or an entry. The empty use is none.
func wantChoice(t *testing.T, what string, got *projectChoice, use, id string) {
	t.Helper()
	if use == "" && got != nil || use != "" && (got == nil || *got != projectChoice{Use: use, ID: id}) {
		t.Errorf("%s has the choice %+v, want %q of %q", what, got, use, id)
	}
}

// The choice decides where a prompt works, and the front matter when there is
// none. The text, its digest and its bytes are the same in each case.
func TestProjectQueueChoice(t *testing.T) {
	for _, front := range []string{"", "project: text"} {
		for _, test := range []struct{ name, tail, use, id, works string }{
			{"left out", `"new_chain":true`, "", "", "text"},
			{"prompt", choose(`{"use":"prompt"}`), "", "", "text"},
			{"none", choose(`{"use":"none"}`), "none", "", ""},
			{"an ID", choose(`{"use":"project","id":"shop"}`), "project", "shop", "shop"},
			{"an ID that YAML reads as nothing", choose(`{"use":"project","id":"null"}`), "project", "null", "null"},
		} {
			t.Run(test.name+" with "+front, func(t *testing.T) {
				s := placeSettings(t, nil)
				var list []project
				folders := map[string]string{"": resolvedFolder(s.path(s.str("harness", "workdir")))}
				for _, id := range []string{"text", "shop", "null"} {
					folders[id] = projectFolderIn(t, s, id)
					list = append(list, newProject(id, id, folders[id], time.Now()))
				}
				storedProjects(t, s, list...)
				e, text, works := idleEngine(t, s), promptWith(front, "Work"), test.works
				if front == "" && works == "text" {
					works = ""
				}

				dry, answer := queuePost(t, e, queueUpload("work.md", text, test.tail+`,"dry_run":true`))
				preview, _ := answer["entry"].(map[string]any)
				if shown := preview["project"]; dry.Code != 200 || (shown != nil) != (test.use != "") {
					t.Errorf("the dry run answered %d with project %v", dry.Code, shown)
				}
				wantNothingQueued(t, e)

				entry := queuedOne(t, e, "work.md", text, test.tail)
				wantChoice(t, "the entry", entry.Project, test.use, test.id)
				if entry.Digest != digest([]byte(text)) || entry.Bytes != int64(len(text)) || entry.Title != promptTitle([]byte(text)) {
					t.Errorf("the entry is not that of the text: %+v", entry)
				}
				if raw := queueCall(t, e, "GET", "/api/queue/"+entry.ID+"/raw", ""); raw.Body.String() != text {
					t.Errorf("GET raw: %q", raw.Body)
				}
				if kept := string(mustRead(t, filepath.Join(queueDir(s), entry.ID, "prompt.md"))); kept != text {
					t.Errorf("the copy in the chain: %q", kept)
				}

				id := startQueuedNight(t, e).ID
				e.startLoop()
				p := finish(t, e, id, ended).Steps[0]
				wantChoice(t, "the step", p.ProjectChoice, test.use, test.id)
				wantChoice(t, "run.json", runOnDisk(t, e, id).Steps[0].ProjectChoice, test.use, test.id)
				if got := workedIn(t); p.Status != "done" || !reflect.DeepEqual(got, []string{folders[works]}) {
					t.Errorf("the step is %s and worked in %v, want %s", p.Status, got, folders[works])
				}
				if works == "" && p.Project != nil || works != "" && (p.Project == nil || p.Project.ID != works || p.Project.Path != folders[works]) {
					t.Errorf("the record is %+v, want %q", p.Project, works)
				}
				if kept := string(mustRead(t, filepath.Join(s.folder("archive"), id, p.Name))); kept != text {
					t.Errorf("the archived copy: %q", kept)
				}
			})
		}
	}
	t.Run("one start does not run the file twice", func(t *testing.T) {
		s := placeSettings(t, func(c config) { c["folders"]["schedule_by_name"] = true })
		folder, text := projectFolderIn(t, s, "shop"), promptWith("model: small", "Work")
		storedProjects(t, s, shopAt(folder))
		e := idleEngine(t, s)
		scheduleFile(t, s, "1a-work.md", text)
		response, answer := queuePost(t, e, `{"file":"1a-work.md",`+choose(`{"use":"project","id":"shop"}`)+`}`)
		entry := entryNow(t, e, queuePostedID(t, response, answer))
		if !e.queue.holds("", "1a-work.md", digest([]byte(text))) || entry.Project == nil {
			t.Fatalf("the chain does not hold the file with its choice: %+v", entry)
		}
		if r := startQueuedNight(t, e); len(r.Steps) != 1 || r.Steps[0].Entry != entry.ID || r.Steps[0].Project == nil {
			t.Errorf("the run has %d steps, the first %+v", len(r.Steps), r.Steps[0])
		}
	})
}

// The choice is there after a restart of the chain, and between two attempts.
func TestProjectChoiceRestart(t *testing.T) {
	s := placeSettings(t, func(c config) { c["budget"]["retry_minutes"] = 60.0 })
	folder, other := projectFolderIn(t, s, "shop"), projectFolderIn(t, s, "other")
	storedProjects(t, s, shopAt(folder), newProject("other", "Other", other, time.Now()))
	e := idleEngine(t, s)
	entry := queuedOne(t, e, "work.md", promptWith("project: other", "[BUDGET:1] Work"), choose(`{"use":"project","id":"shop"}`))
	e = restarted(t, e, s)
	wantChoice(t, "the entry after a restart", entryNow(t, e, entry.ID).Project, "project", "shop")

	id := startQueuedNight(t, e).ID
	e.startLoop()
	finish(t, e, id, stepIn("work.md", "waiting_for_budget"))
	e = restarted(t, e, s)
	locked(e, id, func(r *run) { r.Steps[0].Next = time.Now() })
	e.startLoop()
	p := finish(t, e, id, ended).Steps[0]
	if got := workedIn(t); p.Status != "done" || !reflect.DeepEqual(got, []string{folder, folder}) {
		t.Errorf("the step is %s and worked in %v, want %s twice", p.Status, got, folder)
	}
	wantChoice(t, "the step", p.ProjectChoice, "project", "shop")
}

// Retry reads the archived text again, and the choice still wins.
func TestProjectChoiceRetry(t *testing.T) {
	s := placeSettings(t, func(c config) { c["budget"]["max_retries"] = 0 })
	storedProjects(t, s, shopAt(projectFolderIn(t, s, "shop")))
	e := idleEngine(t, s)
	queuedOne(t, e, "work.md", promptWith("project: shop", "[FAIL] Work"), choose(`{"use":"none"}`))
	id := startQueuedNight(t, e).ID
	e.startLoop()
	finish(t, e, id, ended)
	locked(e, id, func(r *run) { must(t, e.control(r, r.Steps[0], "retry")) })
	e.notify()
	finish(t, e, id, func(r *run) bool { return ended(r) && len(workedIn(t)) == 2 })
	home := resolvedFolder(s.path(s.str("harness", "workdir")))
	if got := workedIn(t); !reflect.DeepEqual(got, []string{home, home}) {
		t.Errorf("the step worked in %v, want %s twice", got, home)
	}
}

// A step that made no attempt goes back to the chain with its choice.
func TestProjectChoiceBackToChain(t *testing.T) {
	e, s := chainEngine(t, nil)
	listedAs(e, shopAt(projectFolderIn(t, s, "shop")))
	first := queuedPrompt(1, "first.md", "a", "upload", "", "First")
	second := queuedPrompt(2, "second.md", "a", "upload", "", "Second", first.entry.ID)
	second.entry.Project = &projectChoice{Use: "project", ID: "shop"}
	e.mu.Lock()
	withQueue(t, e, first, second)
	e.mu.Unlock()
	chainTick(e, saturday(s, "07:00:00"))
	atWork(e, "first.md")
	advanceRun(t, e, saturday(s, "07:30:00"))
	if chain := chainNames(e); chain != "[2a second.md]" {
		t.Fatalf("the chain is %s", chain)
	}
	wantChoice(t, "the entry", e.queue.Entries[0].Project, "project", "shop")
}

// Run again uses the choice of the step, unless the request or a new text says
// another project.
func TestProjectChoiceRunAgain(t *testing.T) {
	e, s, folder := choiceEngine(t)
	listedAs(e, shopAt(folder), newProject("other", "Other", projectFolderIn(t, s, "other"), time.Now()))
	chosen := func(name, front string, c *projectChoice) prompt {
		return historyInboxPrompt(s, name, promptWith(front, "Work")).withProject(c)
	}
	id := finishedHistoryRun(t, e, time.Now(), "manual",
		chosen("1a-shop.md", "project: other", &projectChoice{Use: "project", ID: "shop"}),
		chosen("2a-none.md", "project: other", &projectChoice{Use: "none"}),
		chosen("3a-text.md", "project: other", nil))
	for _, test := range []struct{ name, step, content, project, use, id string }{
		{name: "kept", step: "1a-shop.md", use: "project", id: "shop"},
		{name: "kept none", step: "2a-none.md", use: "none"},
		{name: "kept text", step: "3a-text.md"},
		{name: "the request", step: "1a-shop.md", project: `{"use":"none"}`, use: "none"},
		{name: "the request says the text", step: "1a-shop.md", project: `{"use":"prompt"}`},
		{name: "an edit of the work", step: "1a-shop.md", content: promptWith("project: other", "More work"), use: "project", id: "shop"},
		{name: "an edit of the project", step: "1a-shop.md", content: promptWith("project: shop", "Work")},
		{name: "an edit without the project", step: "1a-shop.md", content: "Work"},
		{name: "an edit and the request", step: "1a-shop.md", content: "Work", project: `{"use":"project","id":"other"}`, use: "project", id: "other"},
	} {
		t.Run(test.name, func(t *testing.T) {
			history := fmt.Sprintf(`"history":{"run":%q,"step":%q`, id, test.step)
			if test.content != "" {
				history += fmt.Sprintf(`,"content":%q`, test.content)
			}
			tail := `"new_chain":true`
			if test.project != "" {
				tail = choose(test.project)
			}
			name := strings.ReplaceAll(test.name, " ", "-") + ".md"
			response, answer := queuePost(t, e, fmt.Sprintf(`{"name":%q,%s},%s}`, name, history, tail))
			wantChoice(t, "the entry", entryNow(t, e, queuePostedID(t, response, answer)).Project, test.use, test.id)
			if test.project == "" {
				started := queueWant(t, queueCall(t, e, "POST", "/api/runs", "{"+history+"}}"), http.StatusCreated, "")
				locked(e, fmt.Sprint(started["id"]), func(r *run) {
					wantChoice(t, "the step", r.Steps[0].ProjectChoice, test.use, test.id)
					want := "other"
					if test.use != "" {
						want = test.id
					} else if test.content != "" {
						want, _ = optionsOf(t, test.content).projectID()
					}
					if pin := r.Steps[0].Project; want == "" && pin != nil || want != "" && (pin == nil || pin.ID != want) {
						t.Errorf("the record is %+v, want %q", pin, want)
					}
				})
			}
		})
	}
	t.Run("history_steps", func(t *testing.T) {
		steps := fmt.Sprintf(`"history_steps":{"run":%q,"steps":["1a-shop.md","2a-none.md","3a-text.md"]}`, id)
		queueWant(t, queueCall(t, e, "POST", "/api/queue", "{"+steps+`,"new_chain":true}`), 201, "")
		last := e.queue.Entries[len(e.queue.Entries)-3:]
		wantChoice(t, "the first", last[0].Project, "project", "shop")
		wantChoice(t, "the second", last[1].Project, "none", "")
		wantChoice(t, "the third", last[2].Project, "", "")
		for _, entry := range last { // their names are free again
			queueWant(t, queueCall(t, e, "DELETE", "/api/queue/"+entry.ID, `{}`), 200, "")
		}
		queueWant(t, queueCall(t, e, "POST", "/api/queue", "{"+steps+","+choose(`{"use":"project","id":"other"}`)+"}"), 201, "")
		for _, entry := range e.queue.Entries[len(e.queue.Entries)-3:] {
			wantChoice(t, entry.Name, entry.Project, "project", "other")
		}
		started := queueWant(t, queueCall(t, e, "POST", "/api/runs", "{"+steps+"}"), http.StatusCreated, "")
		locked(e, fmt.Sprint(started["id"]), func(r *run) { wantChoice(t, "the step", r.Steps[0].ProjectChoice, "project", "shop") })
	})
}

// A run that starts at once is not refused for its project. Its step fails.
func TestProjectChoiceRunsNotRefused(t *testing.T) {
	e, _, _ := choiceEngine(t)
	started := queueWant(t, queueCall(t, e, "POST", "/api/runs", fmt.Sprintf(`{"name":"work.md","content":%q}`, promptWith("project: gone", "Work"))), http.StatusCreated, "")
	e.startLoop()
	p := finish(t, e, fmt.Sprint(started["id"]), ended).Steps[0]
	if p.Status != "failed" || p.Project == nil || p.Project.Problem == "" || len(workedIn(t)) != 0 {
		t.Errorf("the step is %s with %+v, and worked in %v", p.Status, p.Project, workedIn(t))
	}
}

// A prompt that starts at once takes the choice that is sent with it. It wins
// over the text and over the choice that a kept step had.
func TestProjectChoiceRunsNow(t *testing.T) {
	e, s, _ := choiceEngine(t)
	upload := func(text, project string) string {
		return fmt.Sprintf(`{"name":"work.md","content":%q%s}`, text, project)
	}
	start := func(t *testing.T, body string) (id string, p step) {
		t.Helper()
		id = fmt.Sprint(queueWant(t, queueCall(t, e, "POST", "/api/runs", body), http.StatusCreated, "")["id"])
		locked(e, id, func(r *run) { p = *r.Steps[0] })
		return id, p
	}
	inShop, other := promptWith("project: shop", "Work"), `,"project":{"use":"project","id":"other"}`
	id, p := start(t, upload(inShop, other))
	wantChoice(t, "the chosen project", p.ProjectChoice, "project", "other")
	if p.Project == nil || p.Project.ID != "other" {
		t.Errorf("the record is %+v, want other", p.Project)
	}
	_, p = start(t, upload(inShop, `,"project":{"use":"none"}`))
	wantChoice(t, "no project", p.ProjectChoice, "none", "")
	_, p = start(t, upload(inShop, `,"project":{"use":"prompt"}`))
	wantChoice(t, "as the text says", p.ProjectChoice, "", "")
	kept := fmt.Sprintf(`{"history_steps":{"run":%q,"steps":[%q]}`, id, p.Name)
	_, p = start(t, kept+"}")
	wantChoice(t, "the kept choice", p.ProjectChoice, "project", "other")
	_, p = start(t, kept+`,"project":{"use":"prompt"}}`)
	wantChoice(t, "the text again", p.ProjectChoice, "", "")

	// The other ways to name a prompt: one kept step, as it is or with an edited text, and a file that waits.
	one := fmt.Sprintf(`{"history":{"run":%q,"step":%q}`, id, p.Name)
	_, p = start(t, one+other+"}")
	wantChoice(t, "one kept step", p.ProjectChoice, "project", "other")
	_, p = start(t, fmt.Sprintf(`{"history":{"run":%q,"step":%q,"content":%q},"project":{"use":"none"}}`, id, p.Name, promptWith("project: text", "Edited")))
	wantChoice(t, "one kept step with another text", p.ProjectChoice, "none", "")
	inbox := s.path(s.str("folders", "inbox"))
	if err := os.MkdirAll(inbox, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(inbox, "waits.md"), inShop)
	_, p = start(t, `{"source":"","file":"waits.md"`+other+"}")
	wantChoice(t, "a waiting file", p.ProjectChoice, "project", "other")

	runs := len(e.runs)
	for _, body := range []string{upload("Work", `,"project":{"use":"project"}`), upload("Work", `,"project":{"use":"later"}`), `{"project":{"use":"none"}}`} {
		queueWant(t, queueCall(t, e, "POST", "/api/runs", body), 400, "invalid_request")
	}
	wantProjectRefused(t, queueCall(t, e, "POST", "/api/runs", upload(promptWith("workdir: /srv", "Work"), other)), 422, "invalid_prompt", "workdir must be a folder inside the project")
	if len(e.runs) != runs {
		t.Errorf("a refused start made a run: %d, want %d", len(e.runs), runs)
	}
}

// An edited text can have a workdir that is wrong beside the kept choice. Such
// a prompt can never run, so it starts nothing.
func TestProjectChoiceRunsWorkdir(t *testing.T) {
	e, _, _ := choiceEngine(t)
	queuedOne(t, e, "cart.md", "Work", choose(`{"use":"project","id":"shop"}`))
	id := startQueuedNight(t, e).ID
	e.startLoop()
	name := finish(t, e, id, ended).Steps[0].Name
	body := func(workdir string) string {
		return fmt.Sprintf(`{"history":{"run":%q,"step":%q,"content":%q}}`, id, name, promptWith("workdir: "+workdir, "Work"))
	}
	wantProjectRefused(t, queueCall(t, e, "POST", "/api/runs", body("/srv")), 422, "invalid_prompt", "workdir must be a folder inside the project")
	e.mu.Lock()
	runs := len(e.runs)
	e.mu.Unlock()
	if runs != 1 {
		t.Errorf("there are %d runs, want 1", runs)
	}
	queueWant(t, queueCall(t, e, "POST", "/api/runs", body("cart")), http.StatusCreated, "")
}

// A choice in run.json that cannot be read fails the step. It must not work in
// another folder.
func TestProjectChoiceDamagedStep(t *testing.T) {
	for _, damaged := range []projectChoice{{}, {Use: projectUsePrompt}, {Use: projectUseID}, {Use: "later"}} {
		p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
		p.in.choice = &damaged
		if o := p.attempt(t.Context()); o.err == nil || !o.final || !strings.Contains(o.err.Error(), "the stored choice of a project must be") || len(workedIn(t)) != 0 {
			t.Errorf("%+v: the attempt ended with %v (final %t) and worked in %v", damaged, o.err, o.final, workedIn(t))
		}
	}
}

// A stored choice that no request can make is a damaged queue.
func TestProjectChoiceStored(t *testing.T) {
	for stored, good := range map[string]bool{
		`{"use":"none"}`: true, `{"use":"project","id":"shop"}`: true,
		`{}`: false, `{"use":"prompt"}`: false, `{"use":"other"}`: false, `{"use":"none","id":"shop"}`: false, `{"use":"prompt","id":"shop"}`: false,
		`{"use":"project"}`: false, `{"use":"project","id":"Web Shop"}`: false, `{"use":"project","id":"new"}`: false,
	} {
		q := &queueState{Revision: newQueueRevision(), Chains: []string{"a"}, Entries: []queueEntry{addedQueueEntry(1, "cart.md", "a", []byte("Work"))}}
		must(t, json.Unmarshal([]byte(stored), &q.Entries[0].Project))
		if err := queueCheck(q); (err == nil) != good || err != nil && !strings.Contains(err.Error(), "leave it out when the front matter decides") {
			t.Errorf("%s: %v, want good %t", stored, err, good)
		}
	}
}

// Files with a choice are loaded and saved again with the same bytes.
func TestProjectChoiceKeepsBytes(t *testing.T) {
	run := strings.Replace(pinnedRun, `        "inode": 18446744073709551615
      }
`, `        "inode": 18446744073709551615
      },
      "project_choice": {
        "use": "project",
        "id": "shop"
      }
`, 1)
	if run == pinnedRun {
		t.Fatal("the run has no choice")
	}
	keepsItsBytes(t, run)

	s := quietSettings(t, nil)
	chain := strings.Replace(queueBeforeProjects, `      "requires_success": true
`, `      "requires_success": true,
      "project": {
        "use": "none"
      }
`, 1)
	write(t, queuePath(s), chain)
	for entry, text := range map[string]string{"0000000000000001": "Check the logs.\n", "0000000000000002": "Then report.\n"} {
		must(t, os.MkdirAll(filepath.Join(queueDir(s), entry), 0700))
		write(t, filepath.Join(queueDir(s), entry, "prompt.md"), text)
	}
	e := idleEngine(t, s)
	if e.queueFault != nil || len(e.queue.Entries) != 2 || e.queue.Entries[1].Project == nil {
		t.Fatalf("loaded: %v, %+v", e.queueFault, e.queue)
	}
	must(t, os.Remove(queuePath(s)))
	must(t, writeQueue(s, e.queue))
	if got := string(mustRead(t, queuePath(s))); got != chain {
		t.Errorf("queue.json changed: %s", got)
	}
}

// The events say what was chosen beside the text, and queue.changed only when
// that changed.
func TestProjectChoiceEvents(t *testing.T) {
	e, _, _ := choiceEngine(t)
	got := captureEvents(t)
	wantEvent := func(r record, use, id string) {
		t.Helper()
		if use == "" && !lacks(r, "project_use") || use != "" && !is(r, "project_use", use) || id == "" && !lacks(r, "project") || id != "" && !is(r, "project", id) {
			t.Errorf("%s has %v, want the choice %q of %q", r.Event, r.Data, use, id)
		}
	}
	text := promptWith("project: shop", "Work")
	id := queuedOne(t, e, "text.md", text, `"new_chain":true`).ID
	queuedOne(t, e, "none.md", text, choose(`{"use":"none"}`))
	queuedOne(t, e, "shop.md", "Work", choose(`{"use":"project","id":"shop"}`))
	added := got.named("queue.added")
	if len(added) != 3 {
		t.Fatalf("queue.added: %+v", added)
	}
	wantEvent(added[0], "", "")
	wantEvent(added[1], "none", "")
	wantEvent(added[2], "project", "shop")
	for _, body := range []string{`{"name":"first.md"}`, `{"project":{"use":"project","id":"shop"}}`, `{"name":"new.md","project":{"use":"project","id":"shop"}}`, `{"project":{"use":"none"}}`, `{"project":{"use":"prompt"}}`} {
		queueWant(t, queueCall(t, e, "PUT", "/api/queue/"+id, body), 200, "")
	}
	changed := got.named("queue.changed")
	if len(changed) != 5 {
		t.Fatalf("queue.changed: %+v", changed)
	}
	wantEvent(changed[0], "", "")
	wantEvent(changed[1], "project", "shop")
	wantEvent(changed[2], "", "")
	wantEvent(changed[3], "none", "")
	wantEvent(changed[4], "prompt", "")
}
