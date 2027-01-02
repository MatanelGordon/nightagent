package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// usedBy is in_use as a client reads it.
type usedBy struct {
	Runs []struct {
		Run  string `json:"run"`
		Step string `json:"step"`
		// Stopping is not there while the run is unfinished.
		Stopping bool `json:"stopping"`
	} `json:"runs"`
	Queue []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"queue"`
	Schedules []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
	} `json:"schedules"`
	Unknown []string `json:"unknown"`
}

// words are the users in a fixed order, and how many reasons there are for more.
func (u *usedBy) words() string {
	if u == nil {
		return "no in_use"
	}
	if u.Runs == nil || u.Queue == nil || u.Schedules == nil || u.Unknown == nil {
		return "a list that is null"
	}
	words := []string{}
	for _, r := range u.Runs {
		word := "run " + r.Step
		if r.Stopping {
			word += " stopping"
		}
		words = append(words, word)
	}
	for _, q := range u.Queue {
		words = append(words, "queue "+q.Name)
	}
	for _, s := range u.Schedules {
		words = append(words, fmt.Sprintf("schedule %s %s %t", s.ID, s.Name, s.Enabled))
	}
	if len(u.Unknown) > 0 {
		words = append(words, fmt.Sprintf("%d unknown", len(u.Unknown)))
	}
	return strings.Join(words, ", ")
}

type useRefused struct {
	Error  string            `json:"error"`
	Code   string            `json:"code"`
	Fields map[string]string `json:"fields"`
	InUse  *usedBy           `json:"in_use"`
}

// useEngine launches nothing by itself, has the project shop, whose folder it
// returns, and its schedules started.
func useEngine(t *testing.T) (*engine, string) {
	t.Helper()
	s := recurringSettings(t, nil)
	folder := projectFolderIn(t, s, "shop")
	storedProjects(t, s, shopAt(folder))
	e := idleEngine(t, s)
	must(t, e.startRecurring())
	return e, folder
}

// usedNow is status.in_use of the project shop, which must be the same for the
// project and in the list.
func usedNow(t *testing.T, e *engine) *usedBy {
	t.Helper()
	type item struct {
		ID     string `json:"id"`
		Status struct {
			InUse *usedBy `json:"in_use"`
		} `json:"status"`
	}
	var one item
	var list struct {
		Items []item `json:"items"`
	}
	must(t, json.Unmarshal(send(e, "GET", "/api/projects/shop", "", nil).Body.Bytes(), &one))
	must(t, json.Unmarshal(send(e, "GET", "/api/projects", "", nil).Body.Bytes(), &list))
	if len(list.Items) == 0 || list.Items[0].Status.InUse.words() != one.Status.InUse.words() {
		t.Errorf("the project says %q and the list %+v", one.Status.InUse.words(), list.Items)
	}
	return one.Status.InUse
}

// wantInUse fails unless the answer is 409 project_in_use, and returns it.
func wantInUse(t *testing.T, response *httptest.ResponseRecorder) useRefused {
	t.Helper()
	var refused useRefused
	must(t, json.Unmarshal(response.Body.Bytes(), &refused))
	if response.Code != 409 || refused.Code != "project_in_use" || refused.InUse == nil {
		t.Fatalf("answered %d %s, want 409 project_in_use with in_use", response.Code, response.Body)
	}
	return refused
}

// scheduleByHand writes a schedule as a person does and lets NightAgent see it.
func scheduleByHand(t *testing.T, e *engine, id, settings, text string) {
	t.Helper()
	writeSchedule(t, e.recurring.root, id, filesFor(settings, text))
	scanned(e)
}

// retired waits until the scans have accepted that the schedule is gone.
func retired(t *testing.T, e *engine, id string) {
	t.Helper()
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		scanned(e)
		if record, err := e.recurring.store.read(id); err == nil && record.Retired {
			return
		}
		if time.Now().After(until) {
			t.Fatalf("the record of %s is not retired", id)
		}
	}
}

// scanned scans until an edit of the folder counts.
func scanned(e *engine) {
	now := time.Now()
	e.recurring.scan(now)
	e.recurring.scan(now.Add(settleDelay))
}

// waitingRun starts a run of these prompts that nothing launches.
func waitingRun(t *testing.T, e *engine, items ...prompt) *run {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	r, err := e.createRun(time.Now(), items, nil, nil, "manual")
	must(t, err)
	return r
}

// stepsOf changes the steps of a run under the lock.
func stepsOf(e *engine, r *run, change func(*step)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, st := range r.Steps {
		change(st)
	}
}

var inShop = promptWith("project: shop", "Work")

// Everything that uses a project is in its status, and stops its removal. The
// same tag works once nothing uses it.
func TestProjectUseKinds(t *testing.T) {
	far := func(enabled bool) string { return settingsJSON("Nightly", enabled, farInterval) }
	for name, test := range map[string]struct {
		set  func(*testing.T, *engine)
		want string
	}{
		"nothing": {func(*testing.T, *engine) {}, ""},
		"a prompt of the chain by its front matter": {func(t *testing.T, e *engine) {
			queuedOne(t, e, "cart.md", inShop, `"new_chain":true`)
		}, "queue cart.md"},
		"a prompt of the chain by its choice": {func(t *testing.T, e *engine) {
			queuedOne(t, e, "cart.md", "Work", choose(`{"use":"project","id":"shop"}`))
		}, "queue cart.md"},
		"a choice of no project over the front matter": {func(t *testing.T, e *engine) {
			queuedOne(t, e, "cart.md", inShop, choose(`{"use":"none"}`))
		}, ""},
		"a prompt of the chain without a project": {func(t *testing.T, e *engine) {
			queuedOne(t, e, "cart.md", "Work", `"new_chain":true`)
		}, ""},
		"a step that waits": {func(t *testing.T, e *engine) {
			waitingRun(t, e, inProject(e.s, "1a-work.md", "shop"))
		}, "run 1a-work.md"},
		"a step by its choice": {func(t *testing.T, e *engine) {
			waitingRun(t, e, historyInboxPrompt(e.s, "1a-work.md", "Work").withProject(&projectChoice{Use: projectUseID, ID: "shop"}))
		}, "run 1a-work.md"},
		"a step at work": {func(t *testing.T, e *engine) {
			stepsOf(e, waitingRun(t, e, inProject(e.s, "1a-work.md", "shop")), func(st *step) { st.Status = "running" })
		}, "run 1a-work.md"},
		"a finished step of an unfinished run": {func(t *testing.T, e *engine) {
			r := waitingRun(t, e, inProject(e.s, "1a-done.md", "shop"), historyInboxPrompt(e.s, "2a-wait.md", "Work"))
			stepsOf(e, r, func(st *step) {
				if st.Name == "1a-done.md" {
					st.Status = "done"
				}
			})
		}, "run 1a-done.md"},
		"a finished run": {func(t *testing.T, e *engine) {
			finishedHistoryRun(t, e, time.Now(), "manual", inProject(e.s, "1a-work.md", "shop"))
		}, ""},
		"a canceled step whose harness still works": {func(t *testing.T, e *engine) {
			r := finishedHistoryRun(t, e, time.Now(), "manual", inProject(e.s, "1a-work.md", "shop"), inProject(e.s, "1b-done.md", "shop"))
			at := job{r, "1a-work.md"}
			e.mu.Lock()
			defer e.mu.Unlock()
			e.workers[at] = func() {}
			t.Cleanup(func() { e.mu.Lock(); defer e.mu.Unlock(); delete(e.workers, at) })
		}, "run 1a-work.md stopping"},
		"steps of an earlier release": {func(t *testing.T, e *engine) {
			r := waitingRun(t, e, inProject(e.s, "1a-done.md", "shop"), inProject(e.s, "1b-wait.md", "shop"), historyInboxPrompt(e.s, "1c-plain.md", "Work"))
			stepsOf(e, r, func(st *step) {
				if st.Project = nil; st.Name == "1a-done.md" {
					st.Status = "done"
				}
			})
		}, "run 1b-wait.md"},
		"a schedule": {func(t *testing.T, e *engine) {
			scheduleByHand(t, e, "nightly", far(true), inShop)
		}, "schedule nightly Nightly true"},
		"a schedule that is off": {func(t *testing.T, e *engine) {
			scheduleByHand(t, e, "nightly", far(false), inShop)
		}, "schedule nightly Nightly false"},
		"a schedule with a broken settings.json": {func(t *testing.T, e *engine) {
			scheduleByHand(t, e, "nightly", "{", inShop)
		}, "schedule nightly nightly false"},
		"a schedule whose prompt cannot run": {func(t *testing.T, e *engine) {
			scheduleByHand(t, e, "nightly", far(true), promptWith("project: shop\ntimeout: soon", "Work"))
		}, "schedule nightly Nightly true"},
		"a schedule with broken front matter": {func(t *testing.T, e *engine) {
			scheduleByHand(t, e, "nightly", far(true), "---\nproject: shop\nWork")
		}, "1 unknown"},
		"a schedule in UTF-16": {func(t *testing.T, e *engine) {
			text := "\xff\xfe"
			for _, letter := range inShop {
				text += string(letter) + "\x00"
			}
			scheduleByHand(t, e, "nightly", far(true), text)
		}, "1 unknown"},
		"a schedule without prompt.md": {func(t *testing.T, e *engine) {
			scheduleByHand(t, e, "nightly", far(true), inShop)
			must(t, os.Remove(filepath.Join(e.recurring.root, "nightly", schedulePromptFile)))
			scanned(e)
		}, ""},
		"a schedule whose prompt.md is a link": {func(t *testing.T, e *engine) {
			scheduleByHand(t, e, "nightly", far(true), inShop)
			path := filepath.Join(e.recurring.root, "nightly", schedulePromptFile)
			must(t, os.Rename(path, path+".away"))
			must(t, os.Symlink(path+".away", path))
			scanned(e)
		}, "1 unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := useEngine(t)
			tag := projectTagOf(t, e, "shop")
			test.set(t, e)
			if got := usedNow(t, e).words(); got != test.want {
				t.Errorf("status.in_use is %q, want %q", got, test.want)
			}
			before := projectsFile(t, e.s)
			got := captureEvents(t)
			response := sendRemoval(t, e, "/api/projects/shop", "{}", ifMatch(tag))
			if test.want == "" {
				if response.Code != 200 {
					t.Errorf("the removal: %d %s", response.Code, response.Body)
				}
				return
			}
			if refused := wantInUse(t, response); refused.InUse.words() != test.want {
				t.Errorf("the refusal has %q, want %q", refused.InUse.words(), test.want)
			}
			if projectsFile(t, e.s) != before || len(got.named("project.removed")) != 0 {
				t.Error("a refused removal changed the file or wrote an event")
			}
		})
	}
}

// What cannot be known counts as in use.
func TestProjectUseUnknown(t *testing.T) {
	for name, test := range map[string]struct {
		set    func(*testing.T, *engine)
		says   string
		status bool // whether the status says it too, which does not look at the folder
	}{
		"the chain cannot be used": {func(_ *testing.T, e *engine) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.queueFault = errors.New("damaged")
		}, "The chain", true},
		"a damaged copy in the chain": {func(t *testing.T, e *engine) {
			entry := queuedOne(t, e, "cart.md", "Work", `"new_chain":true`)
			write(t, filepath.Join(queueDir(e.s), entry.ID, "prompt.md"), "changed by hand")
		}, "cart.md", true},
		"a damaged choice in a run": {func(t *testing.T, e *engine) {
			stepsOf(e, waitingRun(t, e, historyInboxPrompt(e.s, "1a-work.md", "Work")), func(st *step) { st.ProjectChoice = &projectChoice{Use: "other"} })
		}, "1a-work.md", true},
		"a copy of a step that is gone": {func(t *testing.T, e *engine) {
			r := waitingRun(t, e, historyInboxPrompt(e.s, "1a-work.md", "Work"))
			must(t, os.Remove(filepath.Join(e.s.folder("archive"), r.ID, "1a-work.md")))
		}, "1a-work.md", true},
		"the state of a run was not saved": {func(_ *testing.T, e *engine) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.fault = errors.New("disk full")
		}, "state of a run", true},
		"the schedules folder is a file": {func(t *testing.T, e *engine) {
			must(t, os.RemoveAll(e.recurring.root))
			write(t, e.recurring.root, "in the way")
			scanned(e)
		}, "folder of the schedules", true},
		"the schedules folder is gone": {func(t *testing.T, e *engine) {
			must(t, os.RemoveAll(e.recurring.root))
			scanned(e)
		}, "folder of the schedules", true},
		"another folder is in its place": {func(t *testing.T, e *engine) {
			must(t, os.RemoveAll(e.recurring.root))
			must(t, os.Mkdir(e.recurring.root, 0750))
		}, "folder of the schedules", false},
		"another folder with a lock file of its own": {func(t *testing.T, e *engine) {
			must(t, os.Rename(e.recurring.root, e.recurring.root+"-away"))
			must(t, os.Mkdir(e.recurring.root, 0750))
			write(t, filepath.Join(e.recurring.root, ".nightagent.lock"), "")
		}, "folder of the schedules", false},
		"two versions of an unfinished save": {func(t *testing.T, e *engine) {
			for _, folder := range []string{"nightly", transactionsFolder + "/nightly" + stagedSuffix, transactionsFolder + "/nightly" + replacedSuffix} {
				must(t, os.MkdirAll(filepath.Join(e.recurring.root, folder), 0750))
			}
		}, transactionsFolder, false},
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := useEngine(t)
			test.set(t, e)
			if got := usedNow(t, e).words(); (got == "1 unknown") != test.status {
				t.Errorf("status.in_use is %q", got)
			}
			refused := wantInUse(t, deleteProject(t, e, "shop", "{}"))
			if refused.InUse.words() != "1 unknown" || !strings.Contains(refused.InUse.Unknown[0], test.says) {
				t.Errorf("the refusal has %q and does not say %q: %q", refused.InUse.words(), test.says, refused.InUse.Unknown)
			}
			if want := "NightAgent cannot be sure that nothing uses this project, so it was not removed: " + refused.InUse.Unknown[0]; refused.Error != want {
				t.Errorf("the message is %q, want %q", refused.Error, want)
			}
		})
	}
}

// Schedules that could not start are not known.
func TestProjectUseSchedulesNotStarted(t *testing.T) {
	e, _, _ := choiceEngine(t)
	refused := wantInUse(t, send(e, "DELETE", "/api/projects/shop", "{}", ifMatch(projectTagOf(t, e, "shop"))))
	if want := "schedules could not start"; refused.InUse.words() != "1 unknown" || !strings.Contains(refused.Error, want) || usedNow(t, e).words() != "1 unknown" {
		t.Errorf("the refusal: %q", refused.Error)
	}
}

// A share that was away at the start: the schedules that were there at the stop are
// not. The records are kept, so every later start knows them too, until a start
// finds a schedule in the folder.
func TestProjectUseSchedulesAwayAtStart(t *testing.T) {
	e, _ := useEngine(t)
	scheduleByHand(t, e, "nightly", settingsJSON("Nightly", true, farInterval), inShop)
	s, root := e.s, e.recurring.root
	e.close()
	must(t, os.Rename(root, root+"-away"))
	e = idleEngine(t, s)
	must(t, e.startRecurring())
	scanned(e)
	if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); !strings.Contains(refused.Error, "none of the schedules that it knew") || usedNow(t, e).words() != "1 unknown" {
		t.Errorf("the refusal: %q", refused.Error)
	}
	// The scans do not retire the record, and the next start still knows.
	before := recordOf(t, e, "nightly")
	scanned(e)
	scanned(e)
	if got := recordOf(t, e, "nightly"); got != before || strings.Contains(got, `"retired"`) {
		t.Errorf("the scans changed the record:\n%s\nwas\n%s", got, before)
	}
	e = restarted(t, e, s)
	must(t, e.startRecurring())
	scanned(e)
	if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); !strings.Contains(refused.Error, "none of the schedules that it knew") {
		t.Errorf("after the next start: %q", refused.Error)
	}
	// The share is back at the third start, and the schedule itself counts again.
	e.close()
	must(t, os.RemoveAll(root))
	must(t, os.Rename(root+"-away", root))
	e = idleEngine(t, s)
	must(t, e.startRecurring())
	scanned(e)
	if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); strings.Contains(refused.Error, "none of the schedules") || !strings.Contains(refused.Error, "A schedule uses it") {
		t.Errorf("with the share: %q", refused.Error)
	}
	// Nothing is remembered any more: a start with the schedule gone for good, after
	// it was removed while NightAgent ran, knows that there is none.
	must(t, os.RemoveAll(filepath.Join(root, "nightly")))
	retired(t, e, "nightly")
	e = restarted(t, e, s)
	must(t, e.startRecurring())
	scanned(e)
	if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
		t.Errorf("without schedules: %d %s", response.Code, response.Body)
	}
}

// A share that goes away while the schedules are read.
func TestProjectUseSchedulesGoMeanwhile(t *testing.T) {
	e, _ := useEngine(t)
	hookOnce(t, &schedulesScanned, func() {
		must(t, os.Rename(e.recurring.root, e.recurring.root+"-away"))
		must(t, os.Mkdir(e.recurring.root, 0750))
	})
	if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); !strings.Contains(refused.Error, "not the one that NightAgent opened") {
		t.Errorf("the refusal: %q", refused.Error)
	}
}

// A folder of schedules that does not answer holds the request no longer than
// the limit, and nothing keeps the lock once it answers.
func TestProjectUseSchedulesNoAnswer(t *testing.T) {
	e, folder := useEngine(t)
	e.recurring.files.Lock()
	release := sync.OnceFunc(e.recurring.files.Unlock)
	defer release()
	limit := folderCheckTime
	shortProjectLook(t, 100*time.Millisecond)
	tag := projectTagOf(t, e, "shop")
	begun := time.Now()
	if refused := wantInUse(t, sendRemoval(t, e, "/api/projects/shop", "{}", ifMatch(tag))); !strings.Contains(refused.Error, "did not answer within") {
		t.Errorf("the message: %q", refused.Error)
	}
	if took := time.Since(begun); took > 5*time.Second {
		t.Errorf("the answer took %s", took)
	}
	// A new folder needs no look at the schedules.
	other := projectFolderIn(t, e.s, "other")
	if response := putProject(t, e, "shop", changeBody("Shop", other, nil)); response.Code != 200 {
		t.Errorf("a new path: %d %s", response.Code, response.Body)
	}
	if response := putProject(t, e, "shop", changeBody("Shop", folder, nil)); response.Code != 200 {
		t.Errorf("the old path again: %d %s", response.Code, response.Body)
	}
	folderCheckTime = limit
	release()
	if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
		t.Errorf("once the folder answers: %d %s", response.Code, response.Body)
	}
	scanned(e) // it hangs when a late look kept the lock
}

// The sentence is enough without the list, and the removal works with the same
// tag when the user is gone.
func TestProjectUseRemoval(t *testing.T) {
	e, _ := useEngine(t)
	tag := projectTagOf(t, e, "shop")
	var ids []string
	for n := range 5 {
		ids = append(ids, queuedOne(t, e, fmt.Sprintf("cart%d.md", n), inShop, `"new_chain":true`).ID)
	}
	scheduleByHand(t, e, "nightly", settingsJSON("Nightly", false, farInterval), inShop)
	r := waitingRun(t, e, inProject(e.s, "1a-one.md", "shop"), inProject(e.s, "1b-two.md", "shop"))
	refused := wantInUse(t, sendRemoval(t, e, "/api/projects/shop", "{}", ifMatch(tag)))
	if want := "run 1a-one.md, run 1b-two.md, queue cart0.md, queue cart1.md, queue cart2.md, queue cart3.md, queue cart4.md, schedule nightly Nightly false"; refused.InUse.words() != want {
		t.Errorf("in_use is %q, want %q", refused.InUse.words(), want)
	}
	want := "This project is in use, so it was not removed. An unfinished run uses it: " + r.ID + ". Wait until it ends, or cancel it. " +
		"Prompts of the chain use it: cart0.md, cart1.md, cart2.md and 2 more. Remove them or choose another project for them. " +
		"A schedule uses it: Nightly (off). Change its prompt."
	if refused.Error != want {
		t.Errorf("the message is\n%q, want\n%q", refused.Error, want)
	}
	wantProjectsCode(t, sendRemoval(t, e, "/api/projects/shop", "{}", ifMatch(`"old"`)), 412, "revision_changed")
	wantProjectsCode(t, sendRemoval(t, e, "/api/projects/shop", `{"files":"trash"}`, ifMatch(tag)), 409, "not_managed")

	for _, id := range ids {
		queueWant(t, queueCall(t, e, "DELETE", "/api/queue/"+id, "{}"), 200, "")
	}
	must(t, os.RemoveAll(filepath.Join(e.recurring.root, "nightly")))
	stepsOf(e, r, func(*step) { r.Finished = time.Now() })
	if response := sendRemoval(t, e, "/api/projects/shop", "{}", ifMatch(tag)); response.Code != 200 {
		t.Errorf("the removal without users: %d %s", response.Code, response.Body)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.projects.Projects[0].State != projectStateRemoved {
		t.Errorf("the list in memory: %+v", e.projects.Projects)
	}
}

// Only a run that has not ended keeps the folder of a project where it is.
func TestProjectUsePath(t *testing.T) {
	e, folder := useEngine(t)
	other := projectFolderIn(t, e.s, "other")
	queuedOne(t, e, "cart.md", inShop, `"new_chain":true`)
	must(t, os.RemoveAll(e.recurring.root))
	r := waitingRun(t, e, inProject(e.s, "1a-work.md", "shop"))

	before := projectsFile(t, e.s)
	refused := wantInUse(t, putProject(t, e, "shop", changeBody("Shop", other, nil)))
	want := "This project is in use, so its folder was not changed. An unfinished run uses it: " + r.ID + ". Wait until it ends, or cancel it."
	if refused.Error != want || refused.Fields["path"] != want || refused.InUse.words() != "run 1a-work.md" {
		t.Errorf("the refusal is %+v with %q, want %q", refused, refused.InUse.words(), want)
	}
	if projectsFile(t, e.s) != before {
		t.Error("a refused path changed the file")
	}
	if response := putProject(t, e, "shop", changeBody("Other name", folder, nil)); response.Code != 200 {
		t.Errorf("a new name while in use: %d %s", response.Code, response.Body)
	}
	stepsOf(e, r, func(*step) { r.Finished = time.Now() })
	e.mu.Lock()
	e.fault = errors.New("disk full")
	e.mu.Unlock()
	if refused = wantInUse(t, putProject(t, e, "shop", changeBody("Shop", other, nil))); !strings.HasPrefix(refused.Error, "NightAgent cannot be sure that no unfinished run uses this project, so its folder was not changed: ") {
		t.Errorf("an unknown state of a run: %q", refused.Error)
	}
	e.mu.Lock()
	e.fault = nil
	e.mu.Unlock()
	response := putProject(t, e, "shop", changeBody("Shop", other, nil))
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"in_use":{"runs":[],"queue":[{`) {
		t.Errorf("a new path with a prompt in the chain: %d %s", response.Code, response.Body)
	}
}

// An add leaves in_use out.
func TestProjectUseNotInAdds(t *testing.T) {
	e, _ := useEngine(t)
	body := projectBody("docs", "Docs", projectFolderIn(t, e.s, "docs"))
	if response := send(e, "POST", "/api/projects", body, nil); response.Code != 201 || strings.Contains(response.Body.String(), "in_use") {
		t.Errorf("an add: %d %s", response.Code, response.Body)
	}
}

// commitBesideRemoval are the requests that add a user of the project shop. do
// sends one, and committed says whether there is a user of it now.
type commitBesideRemoval struct {
	set       func(*testing.T, *engine) string // what do gets
	do        func(*testing.T, *engine, string) *httptest.ResponseRecorder
	committed func(*testing.T, *engine) bool
	hook      *func() // between the first look and the commit
}

func commitsBesideRemoval() map[string]commitBesideRemoval {
	nothing := func(*testing.T, *engine) string { return "" }
	inQueue := func(_ *testing.T, e *engine) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return slices.ContainsFunc(e.queue.Entries, func(entry queueEntry) bool { return entry.Project != nil || entry.Digest == digest([]byte(inShop)) })
	}
	waiting := func(t *testing.T, e *engine) string {
		write(t, filepath.Join(e.s.folder("inbox"), "1a-work.md"), inShop)
		return ""
	}
	return map[string]commitBesideRemoval{
		"add": {nothing, func(t *testing.T, e *engine, _ string) *httptest.ResponseRecorder {
			return queueCall(t, e, "POST", "/api/queue", queueUpload("cart.md", inShop, `"new_chain":true`))
		}, inQueue, &queueFilesStaged},
		"put": {func(t *testing.T, e *engine) string {
			return queuedOne(t, e, "cart.md", "Work", `"new_chain":true`).ID
		}, func(t *testing.T, e *engine, id string) *httptest.ResponseRecorder {
			return queueCall(t, e, "PUT", "/api/queue/"+id, `{"project":{"use":"project","id":"shop"}}`)
		}, inQueue, &queueFilesStaged},
		"import": {waiting, func(t *testing.T, e *engine, _ string) *httptest.ResponseRecorder {
			return queueCall(t, e, "POST", "/api/queue/import", "{}")
		}, inQueue, &queueFilesStaged},
		"run": {waiting, func(t *testing.T, e *engine, _ string) *httptest.ResponseRecorder {
			return queueCall(t, e, "POST", "/api/runs", `{"file":"1a-work.md"}`)
		}, func(t *testing.T, e *engine) bool {
			names, err := os.ReadDir(e.s.folder("archive"))
			must(t, err)
			e.mu.Lock()
			defer e.mu.Unlock()
			if len(names) != len(e.runs) {
				t.Errorf("the archive has %v for %d runs", names, len(e.runs))
			}
			return len(e.runs) != 0
		}, &queueFilesStaged},
		"schedule": {nothing, func(t *testing.T, e *engine, _ string) *httptest.ResponseRecorder {
			return queueCall(t, e, "POST", "/api/schedules", scheduleBody("nightly", settingsJSON("Nightly", true, farInterval), inShop))
		}, func(_ *testing.T, e *engine) bool {
			return exists(filepath.Join(e.recurring.root, "nightly"))
		}, &scheduleSaveLooked},
	}
}

// hookOnce runs do at the next call of the hook, and only then.
func hookOnce(t *testing.T, hook *func(), do func()) {
	t.Helper()
	before := *hook
	t.Cleanup(func() { *hook = before })
	*hook = func() {
		*hook = before
		do()
	}
}

// A project that goes between the first look of a request and its commit is
// refused there, and nothing is saved.
func TestProjectUseGoneMeanwhile(t *testing.T) {
	for name, commit := range commitsBesideRemoval() {
		t.Run(name, func(t *testing.T) {
			e, _ := useEngine(t)
			given := commit.set(t, e)
			hookOnce(t, commit.hook, func() {
				if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
					t.Errorf("the removal: %d %s", response.Code, response.Body)
				}
			})
			response := commit.do(t, e, given)
			if answer := queueWant(t, response, 409, "not_ready"); !strings.Contains(fmt.Sprint(answer["error"]), "project shop") || !strings.Contains(fmt.Sprint(answer["error"]), "it was removed") {
				t.Errorf("the message: %v", answer["error"])
			}
			if commit.committed(t, e) {
				t.Error("the refused request was committed")
			}
			staging, err := filepath.Glob(filepath.Join(queueDir(e.s), ".staging-*"))
			if must(t, err); len(staging) != 0 {
				t.Errorf("copies stayed behind: %v", staging)
			}
		})
	}
	t.Run("dry run", func(t *testing.T) {
		e, _ := useEngine(t)
		hookOnce(t, &queueFilesStaged, func() { deleteProject(t, e, "shop", "{}") })
		queueWant(t, queueCall(t, e, "POST", "/api/queue", queueUpload("cart.md", inShop, `"new_chain":true,"dry_run":true`)), 409, "not_ready")
	})
}

// A project that was gone before the first look is as before: the chain refuses
// it, and the others accept it, because their step fails with the reason.
func TestProjectUseGoneBefore(t *testing.T) {
	for name, commit := range commitsBesideRemoval() {
		t.Run(name, func(t *testing.T) {
			e, folder := useEngine(t)
			given := commit.set(t, e)
			listedAs(e, inState(folder, projectStateRemoved))
			response := commit.do(t, e, given)
			if name == "add" || name == "put" {
				queueWant(t, response, 422, "invalid_prompt")
			} else if response.Code != 200 && response.Code != 201 {
				t.Errorf("answered %d %s", response.Code, response.Body)
			}
		})
	}
}

// A text whose front matter cannot be read as a whole says nothing of its project.
// Any other mistake in it does not matter.
func TestProjectUseText(t *testing.T) {
	for text, want := range map[string]string{
		"Work":                                "none",
		"":                                    "none",
		"---\n---\nWork":                      "none",
		"---\n# nothing\n---\nWork":           "none",
		"---\nmodel: small\n---\nWork":        "none",
		"---\nproject: shop\n---\nWork":       "shop",
		"---\r\nproject: shop\r\n---\r\nWork": "shop",
		"---\nproject: shop\n---\n":           "shop",
		"---\nproject: shop\ntimeout: soon\n---\n": "shop",
		"---\nproject: shop\nworkdir: /srv\n---\n": "shop",
		"---\nproject: ''\n---\nWork":              "none",
		"---\nproject: Web Shop\n---\nWork":        "none",
		"---\nproject: shop\nWork":                 "unknown",
		"---\nproject: shop\nother: 1\n---\nWork":  "unknown",
		"---\nproject: shop\n: [\n---\nWork":       "unknown",
		"\n---\nproject: shop\n---\nWork":          "unknown",
		"\ufeff---\nproject: shop\n---\nWork":      "unknown",
		"---\n# x\n---\n---\nproject: shop\n---\n": "unknown",
	} {
		got, known := textProject([]byte(text))
		switch {
		case !known:
			if got != "" {
				t.Errorf("%q gave %q beside unknown", text, got)
			}
			got = "unknown"
		case got == "":
			got = "none"
		}
		if got != want {
			t.Errorf("%q: %s, want %s", text, got, want)
		}
	}
}

// A poll reads a text once, and what it said goes with the prompt. A text that
// could not be read is read again.
func TestProjectUseTextsKept(t *testing.T) {
	e, _ := useEngine(t)
	kept := func() int {
		e.mu.Lock()
		defer e.mu.Unlock()
		return len(e.projectTexts)
	}
	entry := queuedOne(t, e, "cart.md", inShop, `"new_chain":true`)
	path := filepath.Join(queueDir(e.s), entry.ID, "prompt.md")
	write(t, path, "changed by hand")
	if got := usedNow(t, e).words(); got != "1 unknown" || kept() != 0 {
		t.Errorf("a damaged copy: %q, and %d texts are kept", got, kept())
	}
	write(t, path, inShop)
	if got := usedNow(t, e).words(); got != "queue cart.md" || kept() != 1 {
		t.Errorf("the copy again: %q, and %d texts are kept", got, kept())
	}
	must(t, os.Rename(path, path+".away"))
	if got := usedNow(t, e).words(); got != "queue cart.md" {
		t.Errorf("the text was read again: %q", got)
	}
	queueWant(t, queueCall(t, e, "DELETE", "/api/queue/"+entry.ID, "{}"), 200, "")
	if got := usedNow(t, e).words(); got != "" || kept() != 0 {
		t.Errorf("without the prompt: %q, and %d texts are kept", got, kept())
	}
}

// Users and reasons for more are both in the sentence, and a long list is cut.
func TestProjectUseSentence(t *testing.T) {
	use := &projectUse{Queue: []projectQueueUse{{"1", "cart.md"}}, Unknown: []string{"One.", "Two.", "Three.", "Four.", "Five."}}
	want := "This project is in use, so it was not removed. A prompt of the chain uses it: cart.md. Remove it or choose another project for it. " +
		"NightAgent also cannot be sure that nothing else uses it: One. Two. Three. There are 2 more reasons."
	if got := projectInUse(use, false).Message; got != want {
		t.Errorf("the message is\n%q, want\n%q", got, want)
	}
}

// An editor empties a prompt.md, or takes it away, before it writes it again. The
// prompt of the last scan counts until the scans accept the change.
func TestProjectUseScheduleBeingSaved(t *testing.T) {
	for name, change := range map[string]func(*testing.T, string){
		"emptied":    func(t *testing.T, path string) { write(t, path, "") },
		"taken away": func(t *testing.T, path string) { must(t, os.Remove(path)) },
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := useEngine(t)
			scheduleByHand(t, e, "nightly", settingsJSON("Nightly", true, farInterval), inShop)
			change(t, filepath.Join(e.recurring.root, "nightly", schedulePromptFile))
			if got := wantInUse(t, deleteProject(t, e, "shop", "{}")).InUse.words(); got != "schedule nightly Nightly true, 1 unknown" {
				t.Errorf("while it is saved: %q", got)
			}
			scanned(e)
			if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
				t.Errorf("once the change stays: %d %s", response.Code, response.Body)
			}
		})
	}
}

// A prompt.md that cannot be read can name another project than the last scan saw.
func TestProjectUseScheduleNotReadable(t *testing.T) {
	e, _ := useEngine(t)
	scheduleByHand(t, e, "nightly", settingsJSON("Nightly", true, farInterval), promptWith("project: blog", "Work"))
	path := filepath.Join(e.recurring.root, "nightly", schedulePromptFile)
	must(t, os.Remove(path))
	must(t, os.Symlink("elsewhere", path))
	if got := wantInUse(t, deleteProject(t, e, "shop", "{}")).InUse.words(); got != "1 unknown" {
		t.Errorf("the refusal has %q", got)
	}
}

// A canceled step of a run that has ended has its own sentence.
func TestProjectUseStoppingSentence(t *testing.T) {
	use := &projectUse{Runs: []projectRunUse{{Run: "r1", Step: "1a.md", Stopping: true}, {Run: "r2", Step: "1a.md"}}}
	want := "This project is in use, so it was not removed. An unfinished run uses it: r2. Wait until it ends, or cancel it. " +
		"A canceled step still works in it: 1a.md of run r1. Wait until its harness has stopped. If it does not stop, restart NightAgent."
	if got := projectInUse(use, false).Message; got != want {
		t.Errorf("the message is %q, want %q", got, want)
	}
}

// A save that was cut short after the old folder went aside: that folder is the
// schedule.
func TestProjectUseFinishesSave(t *testing.T) {
	e, _ := useEngine(t)
	aside := filepath.Join(e.recurring.root, transactionsFolder)
	must(t, os.MkdirAll(aside, 0750))
	writeSchedule(t, aside, "nightly"+replacedSuffix, filesFor(settingsJSON("Nightly", true, farInterval), inShop))
	if got := wantInUse(t, deleteProject(t, e, "shop", "{}")).InUse.words(); got != "schedule nightly Nightly true" {
		t.Errorf("the refusal has %q", got)
	}
}

// A prompt that comes to the chain after the texts were read is read under the lock.
func TestProjectUseComesLate(t *testing.T) {
	e, _ := useEngine(t)
	hookOnce(t, &projectTextsRead, func() { queuedOne(t, e, "cart.md", inShop, `"new_chain":true`) })
	if got := wantInUse(t, deleteProject(t, e, "shop", "{}")).InUse.words(); got != "queue cart.md" {
		t.Errorf("the refusal has %q", got)
	}
}
