package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// noteRun is an engine with one run of one prompt with this text.
func noteRun(t *testing.T, s *settings, raw string) (*engine, job) {
	t.Helper()
	_, options, issue := parseMarkdown([]byte(raw))
	if issue != "" {
		t.Fatalf("the prompt has an issue: %s", issue)
	}
	e := idleEngine(t, s)
	r, err := e.createRun(time.Now(), []prompt{{Name: "1a-work.md", Chain: "a", Raw: []byte(raw), Options: options}}, nil, nil, "manual")
	must(t, err)
	return e, job{r.ID, r.Steps[0].Name}
}

// noteAttempt runs one attempt of the step.
func noteAttempt(t *testing.T, e *engine, s *settings, j job, in attemptInput) outcome {
	t.Helper()
	in.at, in.cancel = time.Now(), func(error) {}
	o, _ := e.attempt(context.Background(), j, s, in)
	return o
}

// optionsOf are the options that the front matter of raw gives.
func optionsOf(t *testing.T, raw string) overrides {
	t.Helper()
	_, options, _ := parseMarkdown([]byte(raw))
	return options
}

// promptWith is a prompt text with this front matter, or none.
func promptWith(front, body string) string {
	if front == "" {
		return body
	}
	return "---\n" + front + "\n---\n" + body
}

// givenFirst is what the harness is given in the new session of a prompt.
func givenFirst(t *testing.T, setting, front, body string) string {
	t.Helper()
	s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = setting })
	raw := promptWith(front, body)
	e, j := noteRun(t, s, raw)
	return harnessGiven(t, noteAttempt(t, e, s, j, attemptInput{options: optionsOf(t, raw)}))
}

// savedStep is run.json of the run of the job.
func savedStep(t *testing.T, s *settings, j job) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.folder("results"), j.run, ".state", "run.json"))
	must(t, err)
	return string(b)
}

func TestOutputFolder(t *testing.T) {
	const setting = "/tmp/night"
	quote := strconv.Quote
	dir := func(t *testing.T) string { return t.TempDir() }

	t.Run("no key and no workdir: the setting", func(t *testing.T) {
		if got := givenFirst(t, setting, "", "Work"); got != noteFor(setting)+"\n\nWork" {
			t.Fatalf("given %q", got)
		}
	})
	t.Run("no key and no workdir: the empty setting means no note", func(t *testing.T) {
		if got := givenFirst(t, "", "", "Work"); got != "Work" {
			t.Fatalf("given %q", got)
		}
	})
	t.Run("no key and a workdir: no note", func(t *testing.T) {
		if got := givenFirst(t, setting, "workdir: "+quote(dir(t)), "Work"); got != "Work" {
			t.Fatalf("given %q", got)
		}
	})
	t.Run("a path: exactly that folder", func(t *testing.T) {
		own := dir(t)
		if got := givenFirst(t, setting, "output_dir: "+quote(own+"/"), "Work"); got != noteFor(own)+"\n\nWork" {
			t.Fatalf("given %q", got)
		}
	})
	t.Run("a path beside a workdir", func(t *testing.T) {
		own := dir(t)
		if got := givenFirst(t, setting, "output_dir: "+quote(own)+"\nworkdir: "+quote(dir(t)), "Work"); got != noteFor(own)+"\n\nWork" {
			t.Fatalf("given %q", got)
		}
	})
	t.Run("a path and an empty setting", func(t *testing.T) {
		own := dir(t)
		if got := givenFirst(t, "", "output_dir: "+quote(own), "Work"); got != noteFor(own)+"\n\nWork" {
			t.Fatalf("given %q", got)
		}
	})
	t.Run("an empty value: no note, also with a setting", func(t *testing.T) {
		for _, front := range []string{"output_dir:", "output_dir: null", "output_dir: ~", `output_dir: ""`} {
			if got := givenFirst(t, setting, front, "Work"); got != "Work" {
				t.Errorf("%s: given %q", front, got)
			}
		}
	})
	t.Run("an alias", func(t *testing.T) {
		work := dir(t)
		if got := givenFirst(t, setting, "workdir: &w "+quote(work)+"\noutput_dir: *w", "Work"); got != noteFor(work)+"\n\nWork" {
			t.Errorf("an alias to a path: given %q", got)
		}
		if got := givenFirst(t, setting, "model: &none\noutput_dir: *none", "Work"); got != "Work" {
			t.Errorf("an alias to nothing: given %q", got)
		}
	})
	t.Run("the placeholder", func(t *testing.T) {
		own := dir(t)
		if got := givenFirst(t, setting, "output_dir: "+quote(own), "Write to {output_dir}/a.txt"); got != "Write to "+own+"/a.txt" {
			t.Errorf("a path: given %q", got)
		}
		for name, test := range map[string]struct{ setting, front string }{
			"no folder":      {"", ""},
			"a workdir":      {setting, "workdir: " + quote(dir(t))},
			"an empty value": {setting, "output_dir: null"},
		} {
			if got := givenFirst(t, test.setting, test.front, "Write to {output_dir}/a.txt"); got != "Write to {output_dir}/a.txt" {
				t.Errorf("%s: given %q", name, got)
			}
		}
	})
	t.Run("the step keeps the folder of the note", func(t *testing.T) {
		own := dir(t)
		s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = setting })
		raw := promptWith("output_dir: "+quote(own), "Work")
		e, j := noteRun(t, s, raw)
		harnessGiven(t, noteAttempt(t, e, s, j, attemptInput{options: optionsOf(t, raw)}))
		if state := savedStep(t, s, j); !strings.Contains(state, `"output_dir":`) || !strings.Contains(state, own) || strings.Contains(state, setting) {
			t.Fatalf("run.json: %s", state)
		}
	})

	t.Run("a refused value", func(t *testing.T) {
		for name, test := range map[string]struct{ front, issue string }{
			"relative": {"output_dir: out/x", "output_dir must be an absolute path"},
			"dots":     {"output_dir: /a/../b", `output_dir must not contain ".."`},
			"brace":    {`output_dir: "/a/{b}"`, "output_dir must not contain control characters"},
			"control":  {`output_dir: "/a\tb"`, "output_dir must not contain control characters"},
			"too long": {"output_dir: /" + strings.Repeat("a", outputDirBytes), "output_dir is longer than"},
			"list":     {"output_dir: [/a]", "output_dir must be one path"},
			"alias":    {"extra_args: &l [/a]\noutput_dir: *l", "output_dir must be one path"},
			"map":      {"output_dir: {a: b}", "output_dir must be one path"},
			"number":   {"output_dir: 5", "output_dir must be one path"},
			"boolean":  {"output_dir: true", "output_dir must be one path"},
		} {
			if _, _, issue := parseMarkdown([]byte(promptWith(test.front, "Work"))); !strings.HasPrefix(issue, test.issue) {
				t.Errorf("%s: issue %q, want %q", name, issue, test.issue)
			}
		}
		for _, front := range []string{"output_dir: /a/b", "output_dir:", "output_dir: ~", `output_dir: ""`} {
			if _, _, issue := parseMarkdown([]byte(promptWith(front, "Work"))); issue != "" {
				t.Errorf("%s: issue %q", front, issue)
			}
		}
	})
	t.Run("a folder inside folders.inbox", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = setting })
		raw := promptWith("output_dir: "+quote(filepath.Join(folderPath(s, "inbox"), "x")), "Work")
		e, j := noteRun(t, s, raw)
		o := noteAttempt(t, e, s, j, attemptInput{options: optionsOf(t, raw)})
		if o.err == nil || !strings.HasPrefix(o.err.Error(), "the prompt was not started, because its output folder is not allowed: output_dir of the prompt must not be ") || strings.Contains(o.err.Error(), "harness.output_dir") || !o.final || o.session != "" {
			t.Fatalf("outcome %+v", o)
		}
	})
	t.Run("a setting that is refused does not refuse a folder of the prompt", func(t *testing.T) {
		s := quietSettings(t, nil)
		s.values["harness"]["output_dir"] = filepath.Join(folderPath(s, "inbox"), "x")
		own := dir(t)
		raw := promptWith("output_dir: "+quote(own), "Work")
		e, j := noteRun(t, s, raw)
		if got := harnessGiven(t, noteAttempt(t, e, s, j, attemptInput{options: optionsOf(t, raw)})); got != noteFor(own)+"\n\nWork" {
			t.Fatalf("given %q", got)
		}
	})
	t.Run("a resumed session with the setting changed", func(t *testing.T) {
		own := dir(t)
		s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = setting })
		raw := promptWith("output_dir: "+quote(own), "Work")
		options := optionsOf(t, raw)
		e, j := noteRun(t, s, raw)
		first := noteAttempt(t, e, s, j, attemptInput{options: options})
		harnessGiven(t, first)
		s.values["harness"]["output_dir"] = filepath.Join(folderPath(s, "inbox"), "x") // refused, and another folder
		resumed := noteAttempt(t, e, s, j, attemptInput{options: options, session: first.session, told: &toldOutput{Dir: own}})
		if resumed.err != nil || resumed.session != first.session {
			t.Fatalf("the session that goes on with its own folder: %q, %v", resumed.session, resumed.err)
		}
	})
	t.Run("a resumed session whose folder is refused names the prompt", func(t *testing.T) {
		own := filepath.Join(dir(t), "out")
		s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = setting })
		raw := promptWith("output_dir: "+quote(own), "Work")
		options := optionsOf(t, raw)
		e, j := noteRun(t, s, raw)
		first := noteAttempt(t, e, s, j, attemptInput{options: options})
		harnessGiven(t, first)
		linkOrSkip(t, folderPath(s, "inbox"), own)
		s.values["harness"]["output_dir"] = "/tmp/other"
		o := noteAttempt(t, e, s, j, attemptInput{options: options, session: first.session, told: &toldOutput{Dir: own}})
		if o.err == nil || !strings.HasPrefix(o.err.Error(), "the session was not continued, because its output folder is no longer allowed: output_dir of the prompt must not be ") || !strings.Contains(o.err.Error(), "(output_dir of the prompt is "+own) {
			t.Fatalf("error %v", o.err)
		}
		if strings.Contains(o.err.Error(), "harness.output_dir") || strings.Contains(o.err.Error(), "earlier") {
			t.Fatalf("the error names the setting: %v", o.err)
		}
	})
	t.Run("a restart: the options went through JSON", func(t *testing.T) {
		own := dir(t)
		s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = setting })
		raw := promptWith("output_dir: "+quote(own), "Work")
		e, j := noteRun(t, s, raw)
		b, err := json.Marshal(optionsOf(t, raw))
		must(t, err)
		var saved overrides
		must(t, json.Unmarshal(b, &saved))
		if got := harnessGiven(t, noteAttempt(t, e, s, j, attemptInput{options: saved})); got != noteFor(own)+"\n\nWork" {
			t.Fatalf("given %q", got)
		}
		empty := promptWith("output_dir:", "Work")
		s = quietSettings(t, func(c config) { c["harness"]["output_dir"] = setting })
		e, j = noteRun(t, s, empty)
		b, err = json.Marshal(optionsOf(t, empty))
		must(t, err)
		saved = overrides{}
		must(t, json.Unmarshal(b, &saved))
		if got := harnessGiven(t, noteAttempt(t, e, s, j, attemptInput{options: saved})); got != "Work" {
			t.Fatalf("an empty value after a restart: given %q", got)
		}
	})
	t.Run("a lost session that starts anew is told the folder again", func(t *testing.T) {
		own := dir(t)
		s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = setting })
		raw := promptWith("output_dir: "+quote(own), "Work")
		e, j := noteRun(t, s, raw)
		o := noteAttempt(t, e, s, j, attemptInput{options: optionsOf(t, raw), session: "gone", told: &toldOutput{Dir: own}})
		if got := harnessGiven(t, o); got != noteFor(own)+"\n\nWork" {
			t.Fatalf("given %q", got)
		}
		if state := savedStep(t, s, j); !strings.Contains(state, own) {
			t.Fatalf("run.json: %s", state)
		}
	})
	t.Run("a resumed session whose own folder does not answer waits", func(t *testing.T) {
		own := dir(t)
		first := promptWith("output_dir: "+quote(own), "[BUDGET:1] Work")
		n := startSilentNightOf(t, time.Minute, first, nil, own).waits(t)
		n.answers()
		r := finish(t, n.e, n.id, ended)
		if p := r.getStep(waitingStep); p.Status != "done" || p.Attempts != 2 || p.OutputDir != own {
			t.Errorf("the step is %s after %d attempts, folder %q", p.Status, p.Attempts, p.OutputDir)
		}
		if waiting := oneAbout(t, n.got, "step.folder_waiting", waitingStep); !strings.Contains(waiting.Message, "the folder "+own+",") {
			t.Errorf("message %q", waiting.Message)
		}
	})
	t.Run("the wait for its own folder ends with its name", func(t *testing.T) {
		own := dir(t)
		first := promptWith("output_dir: "+quote(own), "[BUDGET:1] Work")
		n := startSilentNightOf(t, 300*time.Millisecond, first, nil, own)
		r := finish(t, n.e, n.id, ended)
		p := r.getStep(waitingStep)
		note := p.Events[len(p.Events)-1].Note
		if want := "the session was not continued, because its output folder (output_dir of the prompt) did not answer for 300ms"; p.Status != "failed" || !strings.HasPrefix(note, want) {
			t.Errorf("the step is %s: %s", p.Status, note)
		}
	})
}
