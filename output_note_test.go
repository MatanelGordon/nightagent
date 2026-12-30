package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOutputNote(t *testing.T) {
	s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = "/tmp/night" })
	note := strings.ReplaceAll(outputNoteText, "{output_dir}", "/tmp/night")

	t.Run("note before the join note", func(t *testing.T) {
		if got := outputNote(s, prompt{Body: "Do work"}, "Join parents"); got != note+"\n\nJoin parents" {
			t.Fatalf("output note: %q", got)
		}
		if got := outputNote(s, prompt{Body: "Do work"}, ""); got != note {
			t.Fatalf("output note alone: %q", got)
		}
	})
	t.Run("files note first", func(t *testing.T) {
		p := prompt{Body: "Do work", FilesPath: "/archive/files"}
		got, err := filesPreamble(s, p, outputNote(s, p, "Join parents"))
		must(t, err)
		files, output, join := strings.Index(got, "/archive/files"), strings.Index(got, note), strings.Index(got, "Join parents")
		if files < 0 || output < files || join < output {
			t.Fatalf("order of the notes: %q", got)
		}
	})
	t.Run("own workdir", func(t *testing.T) {
		p := prompt{Body: "Do work in {output_dir}", Options: overrides{Workdir: "/srv/code"}}
		if got := outputNote(s, p, "after"); got != "after" {
			t.Fatalf("a prompt with a workdir got a note: %q", got)
		}
		if got := withOutputDir(s, p).Body; got != p.Body {
			t.Fatalf("a prompt with a workdir was changed: %q", got)
		}
	})
	t.Run("placeholder", func(t *testing.T) {
		p := prompt{Body: "Write to {output_dir}/a.txt"}
		if got := outputNote(s, p, ""); got != "" {
			t.Fatalf("a prompt that names the folder got a note: %q", got)
		}
		if got := withOutputDir(s, p).Body; got != "Write to /tmp/night/a.txt" {
			t.Fatalf("placeholder: %q", got)
		}
	})
	t.Run("unset", func(t *testing.T) {
		off := quietSettings(t, nil)
		p := prompt{Body: "Write to {output_dir}"}
		if got := outputNote(off, prompt{Body: "Do work"}, "after"); got != "after" {
			t.Fatalf("no setting, but a note: %q", got)
		}
		if got := withOutputDir(off, p).Body; got != p.Body {
			t.Fatalf("no setting, but the body changed: %q", got)
		}
	})
}

// outputAttempt runs the first step of a new run once and returns what the fake
// harness was given, the step as run.json has it, and the report facts.
func outputAttempt(t *testing.T, s *settings, session string) (string, string) {
	t.Helper()
	e := idleEngine(t, s)
	r := persistedGraphRun(t, e, s)
	first := r.Steps[0]
	o, _ := e.attempt(context.Background(), job{r.ID, first.Name}, s, attemptInput{session: session, at: time.Now(), cancel: func(error) {}})
	if o.err != nil || o.session == "" {
		t.Fatalf("attempt: session %q, %v", o.session, o.err)
	}
	given, err := os.ReadFile(filepath.Join(os.Getenv("FAKE_CLAUDE_STATE"), o.session))
	must(t, err)
	state, err := os.ReadFile(filepath.Join(s.folder("results"), r.ID, ".state", "run.json"))
	must(t, err)
	return string(given), string(state)
}

func TestOutputDirAttempt(t *testing.T) {
	t.Run("unset", func(t *testing.T) {
		given, state := outputAttempt(t, quietSettings(t, nil), "")
		if strings.TrimRight(given, "\n") != "Left" {
			t.Fatalf("without the setting the harness was given %q", given)
		}
		if strings.Contains(state, "output_dir") {
			t.Fatalf("without the setting run.json names output_dir: %s", state)
		}
	})
	t.Run("set", func(t *testing.T) {
		given, state := outputAttempt(t, quietSettings(t, func(c config) { c["harness"]["output_dir"] = "/tmp/night" }), "")
		if want := strings.ReplaceAll(outputNoteText, "{output_dir}", "/tmp/night") + "\n\nLeft"; strings.TrimRight(given, "\n") != want {
			t.Fatalf("the harness was given %q, want %q", given, want)
		}
		if !strings.Contains(state, `"output_dir": "/tmp/night"`) && !strings.Contains(state, `"output_dir":"/tmp/night"`) {
			t.Fatalf("run.json does not name the folder: %s", state)
		}
	})
}

func TestOutputDirValidation(t *testing.T) {
	with := func(value string) error {
		s := quietSettings(t, nil)
		s.values["harness"]["output_dir"] = strings.ReplaceAll(value, "{config}", filepath.Dir(s.file))
		return validateOutputDir(s)
	}
	for _, value := range []string{"", "/tmp", "/tmp/night", "out", "{config}"} {
		if err := with(value); err != nil {
			t.Errorf("%q was refused: %v", value, err)
		}
	}
	for name, value := range map[string]string{
		"parent":        "../out",
		"parent inside": "/tmp/a/../b",
		"newline":       "/tmp/a\nb",
		"control":       "/tmp/a\x07",
		"long":          "/" + strings.Repeat("a", 1024),
		"inbox":         "share/inbox",
		"inside inbox":  "share/inbox/new",
		"results":       "{config}/share/results/x",
		"share":         "share",
	} {
		err := with(value)
		if err == nil || !strings.HasPrefix(err.Error(), "harness.output_dir") {
			t.Errorf("%s: %q gave %v", name, value, err)
		}
	}
}

func TestOutputDirReport(t *testing.T) {
	template, err := os.ReadFile(filepath.Join("templates", "report.html"))
	must(t, err)
	if !strings.Contains(string(template), `{{if .Step.OutputDir}}<dt>New files</dt><dd class="mono">{{.Step.OutputDir}}</dd>{{end}}`) {
		t.Fatal("the report does not name the folder for new files only when a step has one")
	}
}
