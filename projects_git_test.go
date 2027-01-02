package main

import (
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A project needs no git program, whatever its folder holds: it is made over
// the API, run, resumed after a usage limit, run again from History and
// reported on a machine that has none.
func TestProjectWithoutGit(t *testing.T) {
	s := placeSettings(t, func(c config) { c["report"]["url"] = "http://fake.internal" })
	t.Setenv("PATH", t.TempDir())
	if _, err := exec.LookPath("git"); err == nil {
		t.Fatal("there is a git program")
	}
	e := engineFor(t, s)
	t.Cleanup(e.close)
	folder := projectFolderIn(t, s, "shop")
	addTestProject(t, e, "shop", "Web shop", folder)
	prompts(t, s, map[string]string{"1a-work.md": promptWith("project: shop", "[BUDGET:1] Work")})
	id := startTest(t, e)
	first := finish(t, e, id, reported("1a-work.md"))
	if p := first.Steps[0]; p.Status != "done" || p.Attempts != 2 || p.Waits != 1 || p.Report != "ready" {
		t.Fatalf("the step: %+v", p)
	}
	if response, detail := historyCall(t, e, "GET", "/api/history/"+id+"/1a-work.md", ""); response.Code != 200 || !strings.Contains(fmt.Sprint(detail), "project: shop") {
		t.Errorf("History: %d %s", response.Code, response.Body)
	}
	response, body := queuePost(t, e, fmt.Sprintf(`{"history":{"run":%q,"step":"1a-work.md"},"new_chain":true}`, id))
	queuePostedID(t, response, body)
	again := rerunStarted(t, e, id)
	if p := finish(t, e, again, ended).Steps[0]; p.Status != "done" || p.RerunOf == nil || p.RerunOf.Run != id {
		t.Errorf("the step that runs again: %+v", p)
	}
	if got := workedIn(t); len(got) < 3 || !reflect.DeepEqual(got, repeated(folder, len(got))) {
		t.Errorf("the harness worked in %v, want only %s", got, folder)
	}
	if left, err := os.ReadDir(folder); err != nil || len(left) != 0 {
		t.Errorf("NightAgent left %v in the folder, %v", left, err)
	}
}

func repeated(text string, n int) []string {
	list := make([]string, n)
	for i := range list {
		list[i] = text
	}
	return list
}

// reported is true when the run ended and the report of the step is written.
func reported(name string) func(*run) bool {
	return func(r *run) bool { return ended(r) && r.getStep(name).Report == "ready" }
}

// rerunStarted starts the chain, unless the engine did already, and returns
// its run.
func rerunStarted(t *testing.T, e *engine, before string) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if id := newestRun(e); id != before {
			return id
		}
		_, _ = triggered(e, "manual")
	}
	t.Fatal("the prompt from History did not start")
	return ""
}
