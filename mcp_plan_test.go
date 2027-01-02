package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// planned calls night_plan and returns its result, which must be a plan.
func planned(t *testing.T, e *engine, token string, args map[string]any) map[string]any {
	t.Helper()
	text, failed := callTool(t, e, token, "night_plan", args)
	plan := decodedObject(t, text)
	if id, _ := plan["plan"].(string); failed || !strings.HasPrefix(id, "plan-") {
		t.Fatalf("night_plan %v: %s", args, text)
	}
	return plan
}

func confirmed(t *testing.T, e *engine, token string, plan map[string]any) map[string]any {
	t.Helper()
	text, failed := callTool(t, e, token, "night_confirm", map[string]any{"plan": plan["plan"]})
	if failed {
		t.Fatalf("night_confirm of %v: %s", plan["would"], text)
	}
	return decodedObject(t, text)
}

// notConfirmed confirms a plan that must be refused with this code.
func notConfirmed(t *testing.T, e *engine, token string, plan map[string]any, code string) {
	t.Helper()
	if text, failed := callTool(t, e, token, "night_confirm", map[string]any{"plan": plan["plan"]}); !failed || !strings.Contains(text, `"code":"`+code+`"`) {
		t.Errorf("night_confirm of %v: %s, want %s", plan["would"], text, code)
	}
}

func queueNames(e *engine) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var names []string
	for _, entry := range e.queue.Entries {
		names = append(names, entry.Name)
	}
	return strings.Join(names, " ")
}

func TestPlanAddsAnUpload(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	got := captureEvents(t)
	plan := planned(t, e, write, map[string]any{"action": "add", "name": "fix-login", "content": "# Fix the login\n\nRead data/log.txt.\n",
		"files": []any{map[string]any{"path": "data/log.txt", "text": "a line"}, map[string]any{"path": "b.bin", "base64": base64.StdEncoding.EncodeToString([]byte{0, 1, 2})}}})
	if would := fmt.Sprint(plan["would"]); !strings.Contains(would, `"fix-login.md"`) || !strings.Contains(would, "2 files") || !strings.Contains(would, "to the chain") || !strings.Contains(fmt.Sprint(plan["warnings"]), "no weekday is chosen") {
		t.Errorf("plan: %v", plan)
	}
	if queueNames(e) != "" {
		t.Fatal("a plan changed the queue")
	}
	done := confirmed(t, e, write, plan)
	if queueNames(e) != "fix-login.md" || done["done"] != "add" || done["name"] != "fix-login.md" || done["cursor"] == nil || done["repeated"] != nil {
		t.Fatalf("done: %v, queue %s", done, queueNames(e))
	}
	again := confirmed(t, e, write, plan)
	if queueNames(e) != "fix-login.md" || again["entry"] != done["entry"] || again["repeated"] != true {
		t.Errorf("again: %v, queue %s", again, queueNames(e))
	}
	e.mu.Lock()
	entry := e.queue.Entries[0]
	e.mu.Unlock()
	if entry.Files == nil || entry.Files.Count != 2 || entry.Files.Bytes != 9 {
		t.Errorf("files: %+v", entry.Files)
	}
	records := got.named("mcp.confirmed")
	if len(records) != 1 || records[0].Data["entry"] != entry.ID || strings.Contains(fmt.Sprint(records), "Read data") {
		t.Errorf("records: %+v", records)
	}
	left, err := filepath.Glob(filepath.Join(os.TempDir(), "nightagent-mcp-files-*"))
	if must(t, err); len(left) != 0 {
		t.Errorf("files were left behind: %v", left)
	}
}

// TestPlanRemoveNamesSteps: a prompt that waited for the prompt to remove then
// waits for the steps of runs that it waited for, as the removal does, and the
// plan names them.
func TestPlanRemoveNamesSteps(t *testing.T) {
	for _, test := range []struct {
		name     string
		previous bool // the removed prompt also waits for a prompt
		want     string
	}{
		{"a step of a run", false, `"c.md" then waits for step a.md of run %s instead.`},
		{"a prompt and a step", true, `"c.md" then waits for %s and step a.md of run %s instead.`},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, _, write := mcpTestEngine(t, nil)
			e.mu.Lock()
			run := closedRun(t, e, []prompt{{Name: "a.md"}}, []string{"done"}).ID
			e.mu.Unlock()
			add := func(body map[string]any) string {
				raw, err := json.Marshal(body)
				must(t, err)
				answer := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", string(raw)), http.StatusCreated, "")
				return answer["entry"].(map[string]any)["id"].(string)
			}
			steps := []stepRef{{run, "a.md"}}
			var after []string
			body := map[string]any{"name": "b.md", "content": "Second", "after_steps": steps}
			if test.previous {
				after = []string{add(map[string]any{"name": "first.md", "content": "First", "new_chain": true})}
				body = map[string]any{"name": "b.md", "content": "Second", "after": after}
			}
			removed := add(body)
			if test.previous {
				// The API takes either kind of link, a chain that grew can hold both.
				e.mu.Lock()
				at := slices.IndexFunc(e.queue.Entries, func(entry queueEntry) bool { return entry.ID == removed })
				e.queue.Entries[at].AfterSteps = steps
				e.mu.Unlock()
			}
			add(map[string]any{"name": "c.md", "content": "Third", "after": []string{removed}})
			want := fmt.Sprintf(test.want, run)
			if test.previous {
				e.mu.Lock()
				label := queueLabels(e.queue)[after[0]]
				e.mu.Unlock()
				want = fmt.Sprintf(test.want, label, run)
			}
			plan := planned(t, e, write, map[string]any{"action": "remove", "entry": removed})
			if would := fmt.Sprint(plan["would"]); !strings.Contains(would, want) {
				t.Errorf("would %s, want %s", would, want)
			}
			confirmed(t, e, write, plan)
			e.mu.Lock()
			defer e.mu.Unlock()
			left := e.queue.Entries[len(e.queue.Entries)-1]
			if left.Name != "c.md" || !slices.Equal(left.AfterSteps, steps) {
				t.Errorf("after the removal: %+v", left)
			}
		})
	}
}

func TestPlanAddsAfterOthers(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	first := confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "add", "name": "a.md", "content": "one"}))
	plan := planned(t, e, write, map[string]any{"action": "add", "name": "b.md", "content": "two", "after": []any{first["label"]}})
	if would := fmt.Sprint(plan["would"]); !strings.Contains(would, "after "+fmt.Sprint(first["label"])) {
		t.Errorf("plan: %v", plan)
	}
	confirmed(t, e, write, plan)
	remove := planned(t, e, write, map[string]any{"action": "remove", "entry": first["label"]})
	if would := fmt.Sprint(remove["would"]); !strings.Contains(would, `"a.md"`) || !strings.Contains(would, `"b.md" then waits for nothing`) || !strings.Contains(fmt.Sprint(remove["warnings"]), "only copy") {
		t.Errorf("remove: %v", remove)
	}
	if queueNames(e) != "a.md b.md" {
		t.Errorf("queue: %s", queueNames(e))
	}
	confirmed(t, e, write, remove)
	if queueNames(e) != "b.md" {
		t.Errorf("queue: %s", queueNames(e))
	}
}

func TestPlanAddsFromElsewhere(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	prompts(t, e.s, map[string]string{"idea.md": "# Idea\n"})
	pastRun(t, e, "r1")
	source := planned(t, e, write, map[string]any{"action": "add", "file": "idea.md"})
	if would := fmt.Sprint(source["would"]); !strings.Contains(would, `source default, which stays there`) {
		t.Errorf("source: %v", source)
	}
	confirmed(t, e, write, source)
	past := planned(t, e, write, map[string]any{"action": "add", "run": "latest", "step": "1a-plan", "name": "again"})
	if would := fmt.Sprint(past["would"]); !strings.Contains(would, "step 1a-plan.md of run r1") {
		t.Errorf("history: %v", past)
	}
	confirmed(t, e, write, past)
	if queueNames(e) != "idea.md again.md" {
		t.Errorf("queue: %s", queueNames(e))
	}
}

// What changed between the plan and the confirm refuses the plan, for good.
func TestPlanIsRefusedWhenThingsChanged(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	prompts(t, e.s, map[string]string{"idea.md": "# Idea\n"})
	add := planned(t, e, write, map[string]any{"action": "add", "name": "a.md", "content": "one"})
	file := planned(t, e, write, map[string]any{"action": "add", "file": "idea.md"})
	prompts(t, e.s, map[string]string{"idea.md": "# Something else\n"})
	notConfirmed(t, e, write, file, "plan_changed")
	notConfirmed(t, e, write, file, "plan_changed")
	if queueNames(e) != "" {
		t.Fatalf("queue: %s", queueNames(e))
	}
	other := planned(t, e, write, map[string]any{"action": "add", "name": "b.md", "content": "two"})
	confirmed(t, e, write, other)
	notConfirmed(t, e, write, add, "plan_changed")
	if queueNames(e) != "b.md" {
		t.Errorf("queue: %s", queueNames(e))
	}
}

func TestPlanStart(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	if text, failed := callTool(t, e, write, "night_plan", map[string]any{"action": "start"}); !failed || !strings.Contains(text, "nothing_scheduled") {
		t.Errorf("an empty start: %s", text)
	}
	prompts(t, e.s, map[string]string{"1a-named.md": "# Named\n", "notes.md": "# Not for a start\n"})
	confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "add", "name": "queued.md", "content": "text"}))
	old := planned(t, e, write, map[string]any{"action": "start"})
	if would := fmt.Sprint(old["would"]); !strings.Contains(would, "with 2 prompts") || !strings.Contains(would, "queued.md") || !strings.Contains(would, "default/1a-named.md") || strings.Contains(would, "notes.md") {
		t.Errorf("start: %v", old)
	}
	prompts(t, e.s, map[string]string{"1a-named.md": "# Another text\n"})
	notConfirmed(t, e, write, old, "plan_changed")
	done := confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "start"}))
	id, _ := done["run"].(string)
	if id == "" || len(done["steps"].([]any)) != 2 {
		t.Fatalf("done: %v", done)
	}
	if text, failed := callTool(t, e, write, "night_plan", map[string]any{"action": "start"}); !failed || !strings.Contains(text, "run_active") || !strings.Contains(text, id) {
		t.Errorf("a second start: %s", text)
	}
	// The cursor of a confirm is from before the change, so the start is in it.
	got := nightWait(t, e, write, map[string]any{"cursor": done["cursor"], "events": []string{"run_started"}, "seconds": 0})
	if !strings.Contains(fmt.Sprint(got["events"]), id) {
		t.Errorf("wait: %v", got)
	}
}

func TestPlanControls(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	r := openRun(t, e, "r1")
	must(t, os.MkdirAll(filepath.Join(e.s.folder("results"), "r1", ".state"), 0755))
	resume := planned(t, e, write, map[string]any{"action": "resume", "run": "r1"})
	stale := planned(t, e, write, map[string]any{"action": "resume", "run": "latest"})
	confirmed(t, e, write, resume)
	notConfirmed(t, e, write, stale, "plan_changed")
	if r.Paused {
		t.Fatal("still paused")
	}
	if text, failed := callTool(t, e, write, "night_plan", map[string]any{"action": "resume", "run": "r1"}); !failed || !strings.Contains(text, "nothing_to_do") {
		t.Errorf("resume again: %s", text)
	}
	confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "pause", "run": "r1"}))
	cancel := planned(t, e, write, map[string]any{"action": "cancel", "run": "r1", "step": "1a-plan"})
	if would := fmt.Sprint(cancel["would"]); !strings.Contains(would, "1a-plan.md") || !strings.Contains(would, "skipped: 1b-build.md") {
		t.Errorf("cancel: %v", cancel)
	}
	done := confirmed(t, e, write, cancel)
	if done["step"] != "1a-plan.md" || r.Steps[0].Status != "canceled" {
		t.Errorf("done: %v, %s", done, r.Steps[0].Status)
	}
	if text, failed := callTool(t, e, write, "night_plan", map[string]any{"action": "cancel", "run": "r1", "step": "1a-plan"}); !failed || !strings.Contains(text, "finished") {
		t.Errorf("cancel again: %s", text)
	}
}

func TestPlanRerun(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	pastRun(t, e, "r1")
	all := planned(t, e, write, map[string]any{"action": "rerun", "run": "r1"})
	if would := fmt.Sprint(all["would"]); !strings.Contains(would, "2 prompts of run r1") {
		t.Errorf("plan: %v", all)
	}
	write2 := filepath.Join(e.s.folder("archive"), "r1", "1b-build.md")
	must(t, os.WriteFile(write2, []byte("# Another\n"), 0600))
	notConfirmed(t, e, write, all, "plan_changed")
	done := confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "rerun", "run": "r1", "step": "1a-plan"}))
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(done["run"].(string))
	if r == nil || len(r.Steps) != 1 || r.Steps[0].RerunOf == nil || r.Steps[0].RerunOf.Run != "r1" {
		t.Fatalf("done: %v, run %+v", done, r)
	}
}

// The files that travel with a kept prompt count like its text.
func TestPlanRerunComparesFiles(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	done := confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "add", "name": "with.md", "content": "text", "files": []map[string]any{{"path": "a.txt", "text": "one"}}}))
	if done["entry"] == nil {
		t.Fatalf("add: %v", done)
	}
	run, _ := confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "start"}))["run"].(string)
	plan := planned(t, e, write, map[string]any{"action": "rerun", "run": run})
	var file string
	must(t, filepath.WalkDir(filepath.Join(e.s.folder("archive"), run), func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Name() == "a.txt" {
			file = path
		}
		return err
	}))
	must(t, os.Chmod(file, 0600))
	must(t, os.WriteFile(file, []byte("two"), 0600))
	notConfirmed(t, e, write, plan, "plan_changed")
}

// What was collected is compared, not what a listing said a moment before.
func TestPlanStartComparesWhatIsCollected(t *testing.T) {
	for name, change := range map[string]func(e *engine){
		"another file": func(e *engine) { prompts(t, e.s, map[string]string{"1b-late.md": "# Late\n"}) },
		"another text": func(e *engine) { prompts(t, e.s, map[string]string{"1a-named.md": "# Another\n"}) },
		"its files": func(e *engine) {
			folder := filepath.Join(e.s.folder("inbox"), "1a-named.files")
			must(t, os.MkdirAll(folder, 0755))
			must(t, os.WriteFile(filepath.Join(folder, "a.txt"), []byte("one"), 0600))
		},
		"gone": func(e *engine) { must(t, os.Remove(filepath.Join(e.s.folder("inbox"), "1a-named.md"))) },
	} {
		t.Run(name, func(t *testing.T) {
			e, _, write := mcpTestEngine(t, nil)
			prompts(t, e.s, map[string]string{"1a-named.md": "# Named\n"})
			confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "add", "name": "queued.md", "content": "text"}))
			plan := planned(t, e, write, map[string]any{"action": "start"})
			got := captureEvents(t)
			change(e)
			notConfirmed(t, e, write, plan, "plan_changed")
			if len(e.runs) != 0 || queueNames(e) != "queued.md" || len(got.named("run.not_started")) != 0 {
				t.Errorf("runs %d, queue %q, records %v", len(e.runs), queueNames(e), got.named("run.not_started"))
			}
			confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "start"}))
		})
	}
}

// A cancel is for the attempt that the plan showed.
func TestPlanCancelOfAStepThatWentOn(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	r := openRun(t, e, "r1")
	queued := planned(t, e, write, map[string]any{"action": "cancel", "run": "r1", "step": "1b-build"})
	e.mu.Lock()
	r.Steps[1].Status = "running"
	e.mu.Unlock()
	notConfirmed(t, e, write, queued, "plan_changed")
	if r.Steps[1].Status != "running" {
		t.Errorf("the step is %s", r.Steps[1].Status)
	}
}

// The result of a confirm is there for as long as the plan would have been,
// however many plans come after it.
func TestPlanResultOutlivesLaterPlans(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	plan := planned(t, e, write, map[string]any{"action": "add", "name": "first.md", "content": "text"})
	entry := confirmed(t, e, write, plan)["entry"]
	for i := range plansOfToken + 2 {
		planned(t, e, write, map[string]any{"action": "add", "name": fmt.Sprintf("n%d.md", i), "content": "text"})
	}
	if again := confirmed(t, e, write, plan); again["entry"] != entry || again["repeated"] != true {
		t.Errorf("again: %v", again)
	}
}

func TestPlanBelongsToItsToken(t *testing.T) {
	e, read, write := mcpTestEngine(t, nil)
	plan := planned(t, e, write, map[string]any{"action": "add", "name": "a.md", "content": "one"})
	for _, tool := range []string{"night_plan", "night_confirm"} {
		if text, failed := callTool(t, e, read, tool, map[string]any{"action": "start", "plan": plan["plan"]}); !failed || !strings.Contains(text, "read_only") {
			t.Errorf("%s with a read token: %s", tool, text)
		}
	}
	another, digest, err := newMCPToken("write")
	must(t, err)
	swapSettings(t, e, func(c config) { c["mcp"]["write_token_sha256"] = digest })
	notConfirmed(t, e, another, plan, "no_plan")
	if queueNames(e) != "" {
		t.Error("the plan of another token was done")
	}
}

func TestPlanIsDoneOnce(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	plan := planned(t, e, write, map[string]any{"action": "add", "name": "a.md", "content": "one"})
	var group sync.WaitGroup
	entries := make([]any, 6)
	for i := range entries {
		group.Go(func() {
			text, _ := callTool(t, e, write, "night_confirm", map[string]any{"plan": plan["plan"]})
			entries[i] = decodedObject(t, text)["entry"]
		})
	}
	group.Wait()
	for _, entry := range entries {
		if entry == nil || entry != entries[0] {
			t.Errorf("entries: %v", entries)
		}
	}
	if queueNames(e) != "a.md" {
		t.Errorf("queue: %s", queueNames(e))
	}
}

func TestPlanStore(t *testing.T) {
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	store := newPlanStore()
	store.now = func() time.Time { return now }
	calls := 0
	keep := func(digest string, bytes int, result error) *plannedChange {
		t.Helper()
		change := &plannedChange{digest: digest, bytes: bytes, do: func(context.Context) (map[string]any, error) { calls++; return map[string]any{}, result }}
		must(t, store.keep(change))
		return change
	}
	held := func(change *plannedChange) bool {
		_, _, err := store.claim(change.id, change.digest)
		return err == nil
	}

	// The oldest of the same token make room, those of others stay.
	other := keep("b", 0, nil)
	var own []*plannedChange
	for range plansOfToken + 2 {
		now = now.Add(time.Second)
		own = append(own, keep("a", 0, nil))
	}
	if held(own[0]) || held(own[1]) || !held(own[2]) || !held(other) {
		t.Error("the wrong plans made room")
	}
	if err := store.keep(&plannedChange{digest: "c", bytes: plansBytes + 1}); err == nil {
		t.Error("a plan over the limit was kept")
	}

	// A plan ends after its time.
	short := keep("d", 0, nil)
	now = now.Add(planLasts)
	if held(short) {
		t.Error("an old plan was claimed")
	}

	// A refusal for a moment leaves the plan open, any other ends it.
	busy := newScheduleError(http.StatusConflict, "start_busy", "busy")
	busy.Retryable = true
	for _, test := range []struct {
		err  error
		open bool
	}{{busy, true}, {errors.New("broken"), false}, {nil, false}} {
		change := keep("e", 0, test.err)
		_, done, err := store.claim(change.id, "e")
		if must(t, err); done != nil {
			t.Fatal("a new plan is not free")
		}
		store.settle(change, nil, test.err)
		_, done, err = store.claim(change.id, "e")
		if must(t, err); (done == nil) != test.open {
			t.Errorf("after %v the plan is open: %v", test.err, done == nil)
		}
	}
}

func TestPlanRefuses(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	pastRun(t, e, "r1")
	text := "x"
	for _, test := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{}, "action is missing"},
		{map[string]any{"action": "delete"}, "action must be one of"},
		{map[string]any{"action": "start", "run": "r1"}, "action=start takes no run"},
		{map[string]any{"action": "add"}, "one origin"},
		{map[string]any{"action": "add", "content": text}, "needs a name"},
		{map[string]any{"action": "add", "content": text, "name": "a", "file": "b.md"}, "one origin"},
		{map[string]any{"action": "add", "content": text, "name": "../a.md"}, "file name"},
		{map[string]any{"action": "add", "content": "", "name": "a.md"}, "invalid_prompt"},
		{map[string]any{"action": "add", "content": "---\ntimeout: abc\n---\nWork", "name": "a.md"}, "invalid_prompt"},
		{map[string]any{"action": "add", "content": "---\nmax_retries: -5\n---\nWork", "name": "a.md"}, "invalid_prompt"},
		{map[string]any{"action": "add", "content": text, "name": "a.md", "after": []any{"9z"}}, "unknown_step"},
		{map[string]any{"action": "add", "content": text, "name": "a.md", "files": []any{map[string]any{"path": "../b", "text": "x"}}}, "files[0].path"},
		{map[string]any{"action": "add", "content": text, "name": "a.md", "files": []any{map[string]any{"path": "/etc/b", "text": "x"}}}, "files[0].path"},
		{map[string]any{"action": "add", "content": text, "name": "a.md", "files": []any{map[string]any{"path": "b"}}}, "either text or base64"},
		{map[string]any{"action": "add", "content": text, "name": "a.md", "files": []any{map[string]any{"path": "b", "base64": "%"}}}, "not base64"},
		{map[string]any{"action": "add", "content": text, "name": "a.md", "files": []any{map[string]any{"path": "b", "text": "x"}, map[string]any{"path": "b/c", "text": "x"}}}, "cannot be written"},
		{map[string]any{"action": "add", "content": text, "name": "a.md", "files": []any{map[string]any{"path": "b", "text": "x", "mode": "755"}}}, "no argument files[0].mode"},
		{map[string]any{"action": "add", "file": "nothing.md"}, "not_found"},
		{map[string]any{"action": "add", "file": "a.md", "files": []any{}, "source": "nowhere"}, "source"},
		{map[string]any{"action": "remove"}, "needs entry"},
		{map[string]any{"action": "remove", "entry": "1a"}, "not_found"},
		{map[string]any{"action": "pause", "run": "r1"}, "finished"},
		{map[string]any{"action": "cancel", "run": "r1", "step": "1a-plan"}, "finished"},
		{map[string]any{"action": "rerun", "run": "r2"}, "not_found"},
	} {
		if answer, failed := callTool(t, e, write, "night_plan", test.args); !failed || !strings.Contains(answer, test.want) {
			t.Errorf("%v: %s, want %q", test.args, answer, test.want)
		}
	}
}

var _ = registerEventLines("mcp.confirmed info action entry?")

var _ = addEventCases(eventCase{event: "mcp.confirmed", cause: func(t *testing.T, _ *capturedEvents) {
	e, _, write := mcpTestEngine(t, nil)
	confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "add", "name": "a.md", "content": "one"}))
}})

// The plan says whether the prompt runs after a failure, also when the call or
// the helper model of night_ask left that to the prompt: who confirms a plan
// agrees to it.
func TestPlanSaysRequiresSuccess(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	first := confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "add", "name": "a.md", "content": "one"}))["label"]
	second := confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "add", "name": "b.md", "content": "two"}))["label"]
	const only, also = "It runs only if ", "It also runs if "
	for _, test := range []struct {
		name string
		args map[string]any
		want string // "" when the plan says nothing about it
	}{
		{"true", map[string]any{"after": []any{first}, "requires_success": true}, only + "the prompt it waits for succeeds."},
		{"false", map[string]any{"after": []any{first}, "requires_success": false}, also + "the prompt it waits for fails."},
		{"left out", map[string]any{"after": []any{first}}, also + "the prompt it waits for fails."},
		{"two, true", map[string]any{"after": []any{first, second}, "requires_success": true}, only + "all the prompts it waits for succeed."},
		{"two, left out", map[string]any{"after": []any{first, second}}, also + "a prompt it waits for fails."},
		{"waits for none", map[string]any{"after": []any{}, "requires_success": true}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := map[string]any{"action": "add", "name": "c.md", "content": "three"}
			for name, value := range test.args {
				args[name] = value
			}
			text := fmt.Sprint(planned(t, e, write, args)["would"])
			if test.want == "" && (strings.Contains(text, only) || strings.Contains(text, also)) || !strings.Contains(text, test.want) {
				t.Errorf("the plan says %s, want %q", text, test.want)
			}
		})
	}
}

func TestPlanAddsRequiresSuccess(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	first := confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "add", "name": "a.md", "content": "one"}))
	confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "add", "name": "b.md", "content": "two", "after": []any{first["label"]}, "requires_success": true}))
	e.mu.Lock()
	defer e.mu.Unlock()
	if entries := e.queue.Entries; len(entries) != 2 || entries[0].RequiresSuccess || !entries[1].RequiresSuccess {
		t.Fatalf("requires_success of the added prompts: %+v", entries)
	}
}
