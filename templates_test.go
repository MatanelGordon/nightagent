package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// templateTestSettings are settings whose configuration folder has no
// templates folder, as the /config volume of the Docker image.
func templateTestSettings(t *testing.T, change func(config)) *settings {
	t.Helper()
	shipped := defaults()
	s := testSettings(t, func(c config) {
		for _, name := range templateSettings {
			section, key, _ := strings.Cut(name, ".")
			c[section][key] = shipped[section][key]
		}
		if change != nil {
			change(c)
		}
	})
	s.file = filepath.Join(t.TempDir(), "nightagent.yaml")
	return s
}

// writeTemplate writes a file and the templates folder around it.
func writeTemplate(t *testing.T, path, text string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0750))
	write(t, path, text)
}

// TestTemplatesFallBackToTheShippedText covers every setting that names a
// template, so that a new one is not left without its built-in text.
func TestTemplatesFallBackToTheShippedText(t *testing.T) {
	for section, keys := range defaults() {
		for key, value := range keys {
			if name, ok := value.(string); ok && strings.HasPrefix(name, "templates/") && !slices.Contains(templateSettings, section+"."+key) {
				t.Errorf("%s.%s names a template and is not in templateSettings", section, key)
			}
		}
	}
	for _, name := range templateSettings {
		t.Run(name, func(t *testing.T) {
			section, key, _ := strings.Cut(name, ".")
			s := templateTestSettings(t, nil)
			file := s.str(section, key)
			want, err := os.ReadFile(file)
			must(t, err)

			// The default file is missing: the built-in text, also for its full path.
			for _, setting := range []string{file, "./" + file, s.path(file)} {
				s.values[section][key] = setting
				path, text, err := s.readTemplate(section, key)
				if err != nil || string(text) != string(want) || path != s.path(file) {
					t.Errorf("%s: %s, %d bytes, %v", setting, path, len(text), err)
				}
			}

			// A file that is there wins, also an empty one.
			for _, own := range []string{"own text", ""} {
				writeTemplate(t, s.path(file), own)
				if _, text, err := s.readTemplate(section, key); err != nil || string(text) != own {
					t.Errorf("own file %q: %q, %v", own, text, err)
				}
			}

			// A mistyped path is an error, also one with the name of a shipped file.
			for _, setting := range []string{"templates/typo.txt", "template/" + filepath.Base(file), filepath.Join(t.TempDir(), filepath.Base(file))} {
				s.values[section][key] = setting
				if path, text, err := s.readTemplate(section, key); !os.IsNotExist(err) || text != nil || path != s.path(setting) {
					t.Errorf("%s: %s, %d bytes, %v", setting, path, len(text), err)
				}
			}
		})
	}
}

// TestTemplateThatIsNotReadable: only a missing file has the built-in text in
// its place. Something else at the default path is an error that says what to do.
func TestTemplateThatIsNotReadable(t *testing.T) {
	s := templateTestSettings(t, nil)
	must(t, os.MkdirAll(s.path(s.str("assistant", "template")), 0750))
	if _, err := assistTemplate(s); err == nil || !strings.Contains(err.Error(), "Repair the file, or remove it to use the built-in instructions") {
		t.Errorf("a folder in place of the file: %v", err)
	}
}

// TestCallersUseTheShippedTemplates goes through the code that uses each
// template. The report has its own test, TestReportStatusOverridesHarnessWarning.
func TestCallersUseTheShippedTemplates(t *testing.T) {
	s := templateTestSettings(t, nil)
	shipped := func(name string) string {
		text, err := os.ReadFile("templates/" + name)
		must(t, err)
		return strings.TrimSpace(string(text))
	}
	has := func(what, got, want string, err error) {
		t.Helper()
		if err != nil || !strings.Contains(got, want) {
			t.Errorf("%s: %q, %v", what, got, err)
		}
	}
	s.values["harness"]["command"] = []string{"claude", "{night_note}", "{prompt}"}
	s.values["harness"]["resume_command"] = []string{"claude", "{session_id}", "{prompt}"}
	args, err := commandArgs(s, prompt{Body: "Work."}, "")
	has("night note", strings.Join(args, "\n"), shipped("night-note.txt"), err)
	args, err = commandArgs(s, prompt{Body: "Work."}, "session-1")
	has("continue prompt", strings.Join(args, "\n"), shipped("continue.txt"), err)
	files, err := filesPreamble(s, prompt{Body: "Work.", FilesPath: "/f", ContextPath: "/c", Project: promptProject{ID: "shop", Name: "Shop", Context: "/p"}}, "")
	has("files note", files, strings.NewReplacer("{files}", "/f", "{context}", "/c", "{project}", "Shop", "{project_context}", "/p").Replace(shipped("files.txt")), err)
	join, err := joinNote(s, []stepRef{{"2026-12-24_1700", "1a-plan.md"}}, nil)
	first, _, _ := strings.Cut(strings.ReplaceAll(shipped("join.txt"), "{count}", "1"), "{answers}")
	has("join note", join, strings.TrimSpace(first), err)
	if wanted, err := loadWantedSettings(s); err != nil || len(wanted) == 0 {
		t.Errorf("wanted settings: %v, %v", wanted, err)
	}

	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	s.values["harness"]["files_note"] = ""
	s.values["logs"]["chat_template"] = "templates/typo.txt"
	output := captureOutput(t, func() { _ = doctor(context.Background(), s) })
	for _, name := range templateSettings {
		want := "OK " + name + "\n"
		switch name {
		case "harness.files_note":
			if strings.Contains(output, name) {
				t.Errorf("doctor checked an empty %s", name)
			}
			continue
		case "logs.chat_template":
			want = "FAIL " + name + ": open " + s.path("templates/typo.txt")
		}
		if !strings.Contains(output, want) {
			t.Errorf("doctor does not say %q:\n%s", want, output)
		}
	}
}

func TestSettingsAssistWithoutItsFile(t *testing.T) {
	shipped, err := os.ReadFile("templates/settings_assistant.txt")
	must(t, err)
	status := func(t *testing.T, change func(config), files map[string]string) (assistInfo, *engine, *assistStandIn) {
		stand := assistAnswers(t, `{"changes":[],"note":"Nothing to change."}`)
		s := templateTestSettings(t, func(c config) {
			c["report"]["url"], c["report"]["model"] = stand.server.URL, "qwen3"
			c["report"]["context_window"] = 64000
			if change != nil {
				change(c)
			}
		})
		for name, text := range files {
			writeTemplate(t, s.path(name), text)
		}
		e := idleEngine(t, s)
		response := send(e, http.MethodGet, "/api/settings/assist", "", nil)
		var info assistInfo
		must(t, json.Unmarshal(response.Body.Bytes(), &info))
		return info, e, stand
	}
	// asked is the instructions that the model got.
	asked := func(t *testing.T, e *engine, stand *assistStandIn) string {
		response := send(e, http.MethodPost, "/api/settings/assist", `{"request":"Retry twice","section":"budget"}`, nil)
		if response.Code != http.StatusOK || len(stand.calls()) != 1 {
			t.Fatalf("answer %d %s, %d calls", response.Code, response.Body, len(stand.calls()))
		}
		return stand.calls()[0].Body["messages"].([]any)[0].(map[string]any)["content"].(string)
	}
	const file = "templates/settings_assistant.txt"

	t.Run("the default file is missing", func(t *testing.T) {
		info, e, stand := status(t, nil, nil)
		if !info.Ready || info.Reason != "" || info.DefaultPrompt != string(shipped) {
			t.Fatalf("state %+v", info)
		}
		if got := asked(t, e, stand); got != string(shipped) {
			t.Errorf("the model got %q", got)
		}
	})
	t.Run("a file that is there wins", func(t *testing.T) {
		info, e, stand := status(t, nil, map[string]string{file: "Own file."})
		if !info.Ready || info.DefaultPrompt != "Own file." {
			t.Fatalf("state %+v", info)
		}
		if got := asked(t, e, stand); got != "Own file." {
			t.Errorf("the model got %q", got)
		}
	})
	t.Run("the prompt wins", func(t *testing.T) {
		info, e, stand := status(t, func(c config) { c["assistant"]["prompt"] = "Own prompt." }, map[string]string{file: "Own file."})
		if !info.Ready || info.DefaultPrompt != "Own file." {
			t.Fatalf("state %+v", info)
		}
		if got := asked(t, e, stand); got != "Own prompt." {
			t.Errorf("the model got %q", got)
		}
	})
	t.Run("a custom path that is missing", func(t *testing.T) {
		info, e, stand := status(t, func(c config) { c["assistant"]["template"] = "templates/typo.txt" }, nil)
		want := "The assistant's instructions " + e.s.path("templates/typo.txt") + " cannot be read: no such file or directory. Correct assistant.template, or set it to " + file + " for the built-in instructions. You can also write instructions on the Settings assistant tab."
		if info.Ready || info.Code != "no_prompt" || info.Reason != want || info.DefaultPrompt != "" {
			t.Fatalf("state %+v", info)
		}
		response := send(e, http.MethodPost, "/api/settings/assist", `{"request":"Retry twice","section":"budget"}`, nil)
		if response.Code != http.StatusServiceUnavailable || len(stand.calls()) != 0 {
			t.Errorf("answer %d %s, %d calls", response.Code, response.Body, len(stand.calls()))
		}
	})
}

func TestLogChatWithoutItsFile(t *testing.T) {
	shipped, err := os.ReadFile("templates/logs-chat.txt")
	must(t, err)
	s := templateTestSettings(t, nil)
	if problem := logChatProblem(s, true, logChatSmallest); problem != "" {
		t.Errorf("the chat is off: %s", problem)
	}
	built, err := logChatPrompt(s, logChatAsk{Kind: "action", Question: "Why?"})
	must(t, err)
	writeTemplate(t, s.path("templates/logs-chat.txt"), string(shipped))
	if fromFile, err := logChatPrompt(s, logChatAsk{Kind: "action", Question: "Why?"}); err != nil || fromFile != built {
		t.Errorf("the built-in prompt differs from the one of the file: %v", err)
	}
}

// A note file that cannot be used is a warning of doctor, not a failure: the
// built-in text is used. A missing file is fine.
func TestDoctorOutputNote(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	s := templateTestSettings(t, nil)
	run := func() (string, error) {
		var err error
		output := captureOutput(t, func() { err = doctor(context.Background(), s) })
		return output, err
	}
	if output, _ := run(); !strings.Contains(output, "OK harness.output_note\n") {
		t.Errorf("a missing file:\n%s", output)
	}
	must(t, os.MkdirAll(s.path("templates/output.txt"), 0750))
	output, err := run()
	if want := "WARN harness.output_note: " + s.path("templates/output.txt") + " cannot be used: it is not a regular file. The built-in text is used.\n"; !strings.Contains(output, want) {
		t.Errorf("a folder in place of the file:\n%s", output)
	}
	if err != nil && strings.Contains(err.Error(), "output_note") {
		t.Errorf("doctor fails for it: %v", err)
	}
}
