package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// choiceEngine launches nothing by itself and has the project shop, whose
// folder it returns.
func choiceEngine(t *testing.T) (*engine, *settings, string) {
	t.Helper()
	s := placeSettings(t, nil)
	folder := projectFolderIn(t, s, "shop")
	storedProjects(t, s, shopAt(folder))
	return idleEngine(t, s), s, folder
}

// listedAs replaces the list of projects in memory.
func listedAs(e *engine, list ...project) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.projects.Projects = list
}

// inState is the project shop in this state.
func inState(folder, state string) project {
	p := shopAt(folder)
	p.State = state
	return p
}

// choose is the end of a request with this project.
func choose(project string) string { return `"new_chain":true,"project":` + project }

// queuedOne adds a prompt and gives its entry as the chain holds it.
func queuedOne(t *testing.T, e *engine, name, text, tail string) queueEntry {
	t.Helper()
	response, answer := queuePost(t, e, queueUpload(name, text, tail))
	return entryNow(t, e, queuePostedID(t, response, answer))
}

func entryNow(t *testing.T, e *engine, id string) queueEntry {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	entry, ok := queueFind(e.queue, id)
	if !ok {
		t.Fatalf("entry %s is not in the chain", id)
	}
	return entry
}

// wantProjectRefused fails unless the answer names the field project.
func wantProjectRefused(t *testing.T, response *httptest.ResponseRecorder, status int, code, says string) {
	t.Helper()
	answer := queueWant(t, response, status, code)
	named, _ := answer["fields"].(map[string]any)
	if fmt.Sprint(named["project"]) == "<nil>" || !strings.Contains(response.Body.String(), says) {
		t.Errorf("the answer has no fields.project, or does not say %q: %s", says, response.Body)
	}
}

// wantNothingQueued fails when the chain has an entry, or its folder a copy.
func wantNothingQueued(t *testing.T, e *engine) {
	t.Helper()
	names, err := os.ReadDir(queueDir(e.s))
	must(t, err)
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.queue.Entries) != 0 || slices.ContainsFunc(names, func(name os.DirEntry) bool { return name.IsDir() }) {
		t.Errorf("the chain has %+v, and its folder %v", e.queue.Entries, names)
	}
}

// A request with a choice of the wrong form is refused and adds nothing.
func TestProjectChoiceForm(t *testing.T) {
	e, _, _ := choiceEngine(t)
	id := queuedOne(t, e, "kept.md", "Kept", `"new_chain":true`).ID
	for _, bad := range []string{
		`{}`, `{"use":""}`, `{"use":"other"}`, `{"use":"Project","id":"shop"}`, `{"id":"shop"}`,
		`{"use":"none","id":"shop"}`, `{"use":"prompt","id":"shop"}`,
		`{"use":"project"}`, `{"use":"project","id":""}`, `{"use":"project","id":"Web Shop"}`, `{"use":"project","id":"../shop"}`, `{"use":"project","id":"none"}`,
	} {
		t.Run(bad, func(t *testing.T) {
			wantProjectRefused(t, queueCall(t, e, "POST", "/api/queue", queueUpload("new.md", "New", choose(bad))), 400, "invalid_request", "")
			wantProjectRefused(t, queueCall(t, e, "PUT", "/api/queue/"+id, `{"project":`+bad+`}`), 400, "invalid_request", "")
		})
	}
	for _, bad := range []string{`null`, `"shop"`, `{"use":"none","more":1}`, `{"use":"project","id":null}`} {
		t.Run(bad, func(t *testing.T) {
			queueWant(t, queueCall(t, e, "POST", "/api/queue", queueUpload("new.md", "New", choose(bad))), 400, "invalid_request")
			queueWant(t, queueCall(t, e, "PUT", "/api/queue/"+id, `{"project":`+bad+`}`), 400, "invalid_request")
		})
	}
	if entry := entryNow(t, e, id); len(e.queue.Entries) != 1 || entry.Project != nil {
		t.Errorf("a refused request changed the chain: %+v", e.queue.Entries)
	}
}

// A project that nobody can work in refuses the prompt, whether the request or
// the text names it. A dry run answers the same.
func TestProjectChoiceRefused(t *testing.T) {
	e, _, folder := choiceEngine(t)
	for name, test := range map[string]struct {
		list []project
		says string
	}{
		"unknown": {nil, "there is no project with this ID"},
		"removed": {[]project{inState(folder, projectStateRemoved)}, "it was removed"},
		"trashed": {[]project{inState(folder, projectStateTrashed)}, "it is in the trash"},
		"made":    {[]project{inState(folder, "creating")}, "it is not ready"},
	} {
		t.Run(name, func(t *testing.T) {
			listedAs(e, test.list...)
			for _, dry := range []string{"", `,"dry_run":true`} {
				for _, body := range []string{
					queueUpload("cart.md", "Work", choose(`{"use":"project","id":"shop"}`)+dry),
					queueUpload("cart.md", promptWith("project: shop", "Work"), `"new_chain":true`+dry),
					queueUpload("cart.md", promptWith("project: shop", "Work"), choose(`{"use":"prompt"}`)+dry),
				} {
					response := queueCall(t, e, "POST", "/api/queue", body)
					wantProjectRefused(t, response, 422, "invalid_prompt", test.says)
					if !strings.Contains(response.Body.String(), "cart.md") || !strings.Contains(response.Body.String(), "project shop") {
						t.Errorf("the message names no prompt or project: %s", response.Body)
					}
				}
			}
			wantNothingQueued(t, e)
			queueWant(t, queueCall(t, e, "POST", "/api/queue", queueUpload("cart.md", promptWith("project: shop", "Work"), choose(`{"use":"none"}`)+`,"dry_run":true`)), 200, "")
		})
	}
}

// A project that goes while the prompt is copied refuses it too.
func TestProjectChoiceRemovedMeanwhile(t *testing.T) {
	for name, hook := range map[string]*func(){"when the text was read": &queueSourceRead, "when the files were copied": &queueFilesStaged} {
		t.Run(name, func(t *testing.T) {
			e, _, folder := choiceEngine(t)
			before := *hook
			t.Cleanup(func() { *hook = before })
			*hook = func() { listedAs(e, inState(folder, projectStateRemoved)) }
			wantProjectRefused(t, queueCall(t, e, "POST", "/api/queue", queueUpload("cart.md", "Work", choose(`{"use":"project","id":"shop"}`))), 422, "invalid_prompt", "it was removed")
			wantNothingQueued(t, e)
		})
	}
}

// A workdir that is a full path cannot be in a project, so the choice is
// refused. The same text is fine without one.
func TestProjectChoiceWorkdir(t *testing.T) {
	e, _, _ := choiceEngine(t)
	full, says := promptWith("workdir: /srv", "Work"), "workdir must be a folder inside the project"
	wantProjectRefused(t, queueCall(t, e, "POST", "/api/queue", queueUpload("cart.md", full, choose(`{"use":"project","id":"shop"}`))), 422, "invalid_prompt", says)
	wantNothingQueued(t, e)

	entry := queuedOne(t, e, "cart.md", "Work", choose(`{"use":"project","id":"shop"}`))
	content, err := json.Marshal(full)
	must(t, err)
	path := "/api/queue/" + entry.ID
	wantProjectRefused(t, queueCall(t, e, "PUT", path, `{"content":`+string(content)+`}`), 422, "invalid_prompt", says)
	if now := entryNow(t, e, entry.ID); !reflect.DeepEqual(now, entry) {
		t.Errorf("a refused text changed the entry: %+v", now)
	}
	queueWant(t, queueCall(t, e, "PUT", path, `{"content":`+string(content)+`,"project":{"use":"prompt"}}`), 200, "")
	wantProjectRefused(t, queueCall(t, e, "PUT", path, `{"project":{"use":"project","id":"shop"}}`), 422, "invalid_prompt", says)
}

// What can be right again by the time the prompt runs is only a warning.
func TestProjectChoiceWarnings(t *testing.T) {
	shop, named := choose(`{"use":"project","id":"shop"}`), promptWith("project: shop", "Work")
	warnings := func(t *testing.T, response *httptest.ResponseRecorder, status int) []any {
		t.Helper()
		list, _ := queueWant(t, response, status, "")["warnings"].([]any)
		return list
	}
	t.Run("a folder that is missing", func(t *testing.T) {
		e, _, folder := choiceEngine(t)
		must(t, os.Remove(folder))
		want := []any{"The project shop cannot be used now: its folder " + folder + " is missing. If that is still so when the prompt starts, its step fails."}
		for name, body := range map[string]string{"chosen.md": queueUpload("chosen.md", "Work", shop), "named.md": queueUpload("named.md", named, `"new_chain":true`)} {
			dry := strings.TrimSuffix(body, "}") + `,"dry_run":true}`
			if got := warnings(t, queueCall(t, e, "POST", "/api/queue", dry), 200); !reflect.DeepEqual(got, want) {
				t.Errorf("%s, dry run: %q, want %q", name, got, want)
			}
			if got := warnings(t, queueCall(t, e, "POST", "/api/queue", body), 201); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %q, want %q", name, got, want)
			}
		}
		if len(e.queue.Entries) != 2 {
			t.Fatalf("the chain has %d prompts, want 2", len(e.queue.Entries))
		}
		path := "/api/queue/" + e.queue.Entries[0].ID
		if got := warnings(t, queueCall(t, e, "PUT", path, `{"project":{"use":"project","id":"shop"}}`), 200); !reflect.DeepEqual(got, want) {
			t.Errorf("PUT: %q, want %q", got, want)
		}
		for _, body := range []string{`{"name":"other.md"}`, `{"project":{"use":"none"}}`} {
			if response := queueCall(t, e, "PUT", path, body); response.Code != 200 || strings.Contains(response.Body.String(), "warnings") {
				t.Errorf("PUT %s: %d %s", body, response.Code, response.Body)
			}
		}
	})
	t.Run("one for each reason", func(t *testing.T) {
		e, s, folder := choiceEngine(t)
		must(t, os.Remove(folder))
		id := finishedHistoryRun(t, e, time.Now(), "manual", historyInboxPrompt(s, "1a-one.md", named), historyInboxPrompt(s, "2a-two.md", named), historyInboxPrompt(s, "3a-in.md", promptWith("project: shop\nworkdir: cart", "Work")))
		body := fmt.Sprintf(`{"history_steps":{"run":%q,"steps":["1a-one.md","2a-two.md","3a-in.md"]},"new_chain":true,"dry_run":true}`, id)
		for _, missing := range []string{"its folder " + folder, "its workdir " + filepath.Join(folder, "cart")} {
			if got := warnings(t, queueCall(t, e, "POST", "/api/queue", body), 200); len(got) != 1 || !strings.Contains(fmt.Sprint(got), missing+" is missing") {
				t.Errorf("warnings %q, want one that says that %s is missing", got, missing)
			}
			_ = os.Mkdir(folder, 0700) // then only the workdir is missing
		}
	})
	t.Run("a share that does not answer", func(t *testing.T) {
		e, _, _ := choiceEngine(t)
		shortProjectLook(t, 100*time.Millisecond)
		blockedProjectLook(t)
		begun := time.Now()
		got := warnings(t, queueCall(t, e, "POST", "/api/queue", queueUpload("cart.md", "Work", shop)), 201)
		if len(got) != 1 || !strings.Contains(fmt.Sprint(got), "did not answer within") || time.Since(begun) > 2*time.Second || len(e.queue.Entries) != 1 {
			t.Errorf("after %s: %q, and the chain has %d prompts", time.Since(begun), got, len(e.queue.Entries))
		}
	})
	t.Run("no start waits for a look", func(t *testing.T) {
		e, _, _ := choiceEngine(t)
		looks, before := 0, projectLook
		t.Cleanup(func() { projectLook = before })
		projectLook = func(*settings, project, string) (projectPlace, *projectProblem) {
			e.mu.Lock()
			defer e.mu.Unlock()
			if looks++; e.queueStaging != 0 || len(e.queue.Entries) != 1 {
				t.Errorf("look %d: %d changes are open and the chain has %d prompts", looks, e.queueStaging, len(e.queue.Entries))
			}
			return projectPlace{}, nil
		}
		id := queuedOne(t, e, "cart.md", "Work", shop).ID
		queueWant(t, queueCall(t, e, "PUT", "/api/queue/"+id, `{"project":{"use":"project","id":"shop"}}`), 200, "")
		if looks != 2 {
			t.Errorf("%d looks at the folder, want 2", looks)
		}
	})
	t.Run("one limit for all looks", func(t *testing.T) {
		e, s, folder := choiceEngine(t)
		list, items, names := []project{}, []prompt{}, []string{}
		for n := range 8 {
			id, name := fmt.Sprintf("p%d", n), fmt.Sprintf("%da-work.md", n+1)
			list = append(list, newProject(id, id, filepath.Join(folder, id), time.Now()))
			items, names = append(items, historyInboxPrompt(s, name, promptWith("project: "+id, "Work"))), append(names, fmt.Sprintf("%q", name))
		}
		listedAs(e, list...)
		id := finishedHistoryRun(t, e, time.Now(), "manual", items...)
		const limit = time.Second
		shortProjectLook(t, limit/2)
		blockedProjectLook(t)
		blocked := projectLook
		projectLook = func(s *settings, p project, workdir string) (projectPlace, *projectProblem) {
			switch filepath.Base(p.Path) {
			case "p0", "p1": // slow, and one of them alone uses more than half of the limit
				time.Sleep(limit * 6 / 10)
				return projectPlace{}, nil
			case "p7":
				return projectPlace{}, &projectProblem{why: "missing", path: p.Path, text: "it is missing"}
			}
			return blocked(s, p, workdir)
		}
		begun := time.Now()
		got := warnings(t, queueCall(t, e, "POST", "/api/queue", fmt.Sprintf(`{"history_steps":{"run":%q,"steps":[%s]},"new_chain":true}`, id, strings.Join(names, ","))), 201)
		if took := time.Since(begun); len(got) != 6 || !strings.Contains(fmt.Sprint(got[len(got)-1]), "p7 cannot be used now: it is missing") || took > limit*3/2 {
			t.Errorf("after %s: %q, want p2 to p7 within %s", took, got, limit)
		}
	})
	t.Run("a list that cannot be read", func(t *testing.T) {
		s := placeSettings(t, nil)
		projectsFileOf(t, s, `{"version":2,"projects":[]}`)
		got := warnings(t, queueCall(t, idleEngine(t, s), "POST", "/api/queue", queueUpload("cart.md", "Work", shop)), 201)
		if len(got) != 1 || !strings.Contains(fmt.Sprint(got), "cannot read the projects") || strings.Contains(fmt.Sprint(got), "..") {
			t.Errorf("warnings: %q", got)
		}
	})
	t.Run("none without a problem", func(t *testing.T) {
		e, _, _ := choiceEngine(t)
		for name, tail := range map[string]string{"plain.md": `"new_chain":true`, "chosen.md": shop} {
			if response := queueCall(t, e, "POST", "/api/queue", queueUpload(name, "Work", tail)); response.Code != 201 || strings.Contains(response.Body.String(), "warnings") {
				t.Errorf("%s: %d %s", name, response.Code, response.Body)
			}
		}
	})
}

// PUT sets, changes and removes the choice, and leaves the text as it is.
func TestProjectChoicePut(t *testing.T) {
	text := promptWith("project: shop", "Work")
	t.Run("set, change and remove", func(t *testing.T) {
		e, _, _ := choiceEngine(t)
		first := queuedOne(t, e, "cart.md", text, `"new_chain":true`)
		path, tag := "/api/queue/"+first.ID, `"`+e.queue.Revision+`"`
		for _, step := range []struct {
			body string
			want *projectChoice
		}{
			{`{"project":{"use":"none"}}`, &projectChoice{Use: "none"}},
			{`{"project":{"use":"project","id":"shop"}}`, &projectChoice{Use: "project", ID: "shop"}},
			{`{"name":"cart.md"}`, &projectChoice{Use: "project", ID: "shop"}},
			{`{"project":{"use":"prompt"}}`, nil},
		} {
			old := tag
			response := queuePutTagged(t, e, first.ID, tag, step.body)
			answer := queueWant(t, response, 200, "")
			tag = response.Header().Get("ETag")
			now := entryNow(t, e, first.ID)
			if !reflect.DeepEqual(now.Project, step.want) || now.Digest != first.Digest || now.Bytes != first.Bytes || now.Title != first.Title {
				t.Errorf("%s: the entry is %+v, want the choice %+v", step.body, now, step.want)
			}
			if _, shown := answer["project"]; shown != (step.want != nil) {
				t.Errorf("%s answered project %v", step.body, answer["project"])
			}
			queueWant(t, queuePutTagged(t, e, first.ID, old, `{"project":{"use":"none"}}`), 412, "queue_changed")
			if raw := queueCall(t, e, "GET", path+"/raw", ""); raw.Body.String() != text {
				t.Errorf("%s: the text is %q", step.body, raw.Body)
			}
		}
	})
	t.Run("with content and name", func(t *testing.T) {
		e, _, _ := choiceEngine(t)
		id := queuedOne(t, e, "cart.md", text, `"new_chain":true`).ID
		queueWant(t, queueCall(t, e, "PUT", "/api/queue/"+id, `{"content":"Other","name":"other.md","project":{"use":"project","id":"shop"}}`), 200, "")
		if now := entryNow(t, e, id); now.Name != "other.md" || now.Digest != digest([]byte("Other")) || now.Project == nil || now.Project.ID != "shop" {
			t.Errorf("the entry is %+v", now)
		}
		for _, body := range []string{`{"project":{"use":"none"},"after_steps":[]}`, `{"project":{"use":"none"},"requires_success":true}`} {
			queueWant(t, queueCall(t, e, "PUT", "/api/queue/"+id, body), 400, "invalid_request")
		}
	})
	t.Run("a text that names another project decides", func(t *testing.T) {
		for content, kept := range map[string]bool{
			promptWith("project: shop", "Other work"): true,
			promptWith("project: other", "Work"):      false,
			"Work":                                    false,
			promptWith("project: shop\nmodel: small", "And a model"): true,
		} {
			e, _, folder := choiceEngine(t)
			listedAs(e, shopAt(folder), newProject("other", "Other", folder, time.Now()))
			got := captureEvents(t)
			entry := queuedOne(t, e, "cart.md", text, choose(`{"use":"none"}`))
			answer := queueWant(t, queueCall(t, e, "PUT", "/api/queue/"+entry.ID, fmt.Sprintf(`{"content":%q}`, content)), 200, "")
			if told := strings.Contains(fmt.Sprint(answer["warnings"]), "was set to work in no project, whatever its text says. The new text"); told == kept {
				t.Errorf("%q: the answer has the warnings %v", content, answer["warnings"])
			}
			if now := entryNow(t, e, entry.ID); (now.Project != nil) != kept || now.Digest != digest([]byte(content)) {
				t.Errorf("%q: the choice is %+v, want kept %t", content, now.Project, kept)
			}
			changed := got.named("queue.changed")
			if len(changed) != 1 || kept != lacks(changed[0], "project_use") || !kept && !is(changed[0], "project_use", "prompt") {
				t.Errorf("%q: %+v", content, changed)
			}
		}
	})
	t.Run("a copy that cannot be read", func(t *testing.T) {
		e, s, _ := choiceEngine(t)
		entry := queuedOne(t, e, "cart.md", text, choose(`{"use":"none"}`))
		write(t, filepath.Join(queueDir(s), entry.ID, "prompt.md"), "changed by hand")
		path := "/api/queue/" + entry.ID
		wantProjectRefused(t, queueCall(t, e, "PUT", path, `{"content":"New"}`), 422, "invalid_prompt", "Send project with the new text")
		queueWant(t, queueCall(t, e, "PUT", path, `{"content":"New","project":{"use":"none"}}`), 200, "")
	})
	t.Run("a project that is gone", func(t *testing.T) {
		e, _, _ := choiceEngine(t)
		chosen, named := queuedOne(t, e, "chosen.md", "Work", choose(`{"use":"project","id":"shop"}`)), queuedOne(t, e, "named.md", text, `"new_chain":true`)
		listedAs(e)
		for _, entry := range []queueEntry{chosen, named} {
			path := "/api/queue/" + entry.ID
			queueWant(t, queueCall(t, e, "PUT", path, `{"name":"new-`+entry.Name+`"}`), 200, "")
			wantProjectRefused(t, queueCall(t, e, "PUT", path, `{"project":{"use":"project","id":"shop"}}`), 422, "invalid_prompt", "there is no project")
		}
		// The page sends the text with the name, also when only the name is new.
		if response := queueCall(t, e, "PUT", "/api/queue/"+named.ID, fmt.Sprintf(`{"name":"again.md","content":%q}`, text)); response.Code != 200 || strings.Contains(response.Body.String(), "warnings") {
			t.Errorf("a new name with the same text: %d %s", response.Code, response.Body)
		}
		wantProjectRefused(t, queueCall(t, e, "PUT", "/api/queue/"+chosen.ID, `{"content":"Other"}`), 422, "invalid_prompt", "there is no project")
		if now := entryNow(t, e, chosen.ID); now.Digest != chosen.Digest || now.Name != "new-chosen.md" {
			t.Errorf("a refused text changed the entry: %+v", now)
		}
		queueWant(t, queueCall(t, e, "PUT", "/api/queue/"+chosen.ID, `{"project":{"use":"none"}}`), 200, "")
	})
	t.Run("a failed write", func(t *testing.T) {
		e, _, _ := choiceEngine(t)
		entry := queuedOne(t, e, "cart.md", text, choose(`{"use":"none"}`))
		save := writeQueue
		t.Cleanup(func() { writeQueue = save })
		writeQueue = func(*settings, *queueState) error { return errors.New("disk full") }
		if response := queueCall(t, e, "PUT", "/api/queue/"+entry.ID, `{"project":{"use":"project","id":"shop"}}`); response.Code != http.StatusInternalServerError {
			t.Errorf("answered %d: %s", response.Code, response.Body)
		}
		if now := entryNow(t, e, entry.ID); !reflect.DeepEqual(now, entry) {
			t.Errorf("the entry is %+v, want %+v", now, entry)
		}
	})
}
