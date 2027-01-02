package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// The drafts are the original texts, so the answer says which choice is gone.
func TestProjectChoiceDrafts(t *testing.T) {
	e, _, _ := choiceEngine(t)
	queuedOne(t, e, "cart.md", "Work", choose(`{"use":"project","id":"shop"}`))
	queuedOne(t, e, "none.md", "Work", choose(`{"use":"none"}`))
	queuedOne(t, e, "plain.md", "Work", `"new_chain":true`)
	got := fmt.Sprint(moveToDrafts(t, e, 200, "")["warnings"])
	for _, want := range []string{"The prompt cart.md was set to work in the project shop, as chosen beside its text.", "The prompt none.md was set to work in no project, whatever its text says.", "The draft cart.md does not have that choice"} {
		if !strings.Contains(got, want) {
			t.Errorf("the answer does not say %q: %s", want, got)
		}
	}
	if strings.Contains(got, "plain.md") {
		t.Errorf("the prompt without a choice is named: %s", got)
	}
	queuedOne(t, e, "again.md", "Work", `"new_chain":true`)
	if answer := moveToDrafts(t, e, 200, ""); answer["warnings"] != nil {
		t.Errorf("warnings without a choice: %v", answer["warnings"])
	}
}

// A plan of an MCP client says where the prompt works when its text does not,
// and what is wrong with its project now.
func TestProjectChoicePlans(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	folder := projectFolderIn(t, e.s, "shop")
	listedAs(e, shopAt(folder))
	queuedOne(t, e, "cart.md", "Work", choose(`{"use":"project","id":"shop"}`))
	id := startQueuedNight(t, e).ID
	must(t, os.Remove(folder))

	plan := planned(t, e, write, map[string]any{"action": "add", "run": id, "step": "cart.md"})
	if !strings.Contains(fmt.Sprint(plan["would"]), "It works in the project shop, as chosen beside its text.") || !strings.Contains(fmt.Sprint(plan["warnings"]), folder+" is missing") {
		t.Errorf("the plan: %v, %v", plan["would"], plan["warnings"])
	}
	again := planned(t, e, write, map[string]any{"action": "rerun", "run": id, "step": "cart.md"})
	if !strings.Contains(fmt.Sprint(again["would"]), "cart.md works in the project shop, as chosen beside its text.") || !strings.Contains(fmt.Sprint(again["warnings"]), folder+" is missing") {
		t.Errorf("the plan of a rerun: %v, %v", again["would"], again["warnings"])
	}
	entry := entryNow(t, e, fmt.Sprint(confirmed(t, e, write, plan)["entry"]))
	wantChoice(t, "the entry", entry.Project, projectUseID, "shop")

	plan = planned(t, e, write, map[string]any{"action": "add", "name": "plain", "content": "Work"})
	if all := fmt.Sprint(plan["would"], plan["warnings"]); strings.Contains(all, "project") {
		t.Errorf("a prompt without a project: %s", all)
	}
	text, failed := callTool(t, e, write, "night_plan", map[string]any{"action": "add", "name": "gone", "content": promptWith("project: gone", "Work")})
	if !failed || !strings.Contains(text, "there is no project with this ID") {
		t.Errorf("an unknown project: %s", text)
	}
}

// The defaults are those of the chosen project, and a prompt that was taken out
// of its project has none.
func TestProjectChoiceDefaults(t *testing.T) {
	for _, test := range []struct {
		front  string
		choice *projectChoice
		want   bool
	}{{"model: small", &projectChoice{Use: projectUseID, ID: "shop"}, true}, {"project: shop", &projectChoice{Use: projectUseNone}, false}} {
		p := newPlaceRun(t, promptWith(test.front, "Work"), nil)
		shop := shopAt(p.folder)
		shop.Defaults.MaxRetries = retriesOf(5)
		p.setProjects(shop)
		p.in.choice = test.choice
		o, end := p.e.attempt(t.Context(), p.j, p.s, p.in)
		harnessGiven(t, o)
		if got := end.defaults.MaxRetries; (got != nil && *got == 5) != test.want {
			t.Errorf("%+v: the retries of the project are %v", test.choice, got)
		}
	}
}
