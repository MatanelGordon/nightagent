package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// oldOutputNote is the output note as it was before it had a file. The shipped
// text has to stay the same bytes.
const oldOutputNote = "This prompt has no project. Put new files in {output_dir}, and make that folder if it is missing.\n" +
	"This is not for files that this prompt gives another place, or that belong to the code or documents you are changing.\n" +
	"Name the full path of each new file in your summary."

var _ = registerEventLines("prompt.output_note_failed warn file")

func init() { newerThanNight["prompt.output_note_failed"] = true }

// noteFor is the old note with the folder put in.
func noteFor(dir string) string { return strings.ReplaceAll(oldOutputNote, "{output_dir}", dir) }

// noteSettings are settings with an output folder and the output note file at
// the default path of the configuration folder, as a program without the
// templates beside it has.
func noteSettings(t *testing.T, change func(config)) *settings {
	t.Helper()
	return quietSettings(t, func(c config) {
		c["harness"]["output_dir"], c["harness"]["output_note"] = "/tmp/night", "templates/output.txt"
		if change != nil {
			change(c)
		}
	})
}

// noteFile writes a note file at path inside the folder of the configuration.
func noteFile(t *testing.T, s *settings, name, text string) string {
	t.Helper()
	path := s.path(name)
	must(t, os.MkdirAll(filepath.Dir(path), 0o750))
	write(t, path, text)
	return path
}

var _ = addEventCases(eventCase{event: "prompt.output_note_failed", cause: func(t *testing.T, got *capturedEvents) {
	s := noteSettings(t, nil)
	must(t, os.MkdirAll(s.path("templates/output.txt"), 0o750))
	outputNote(s, where{Run: "r", Step: "s"}, prompt{Body: "Work"}, "")
	found := got.named("prompt.output_note_failed")
	if len(found) != 1 || found[0].Run != "r" || found[0].Step != "s" || found[0].Data["file"] != s.path("templates/output.txt") || found[0].Data["err"] == "" {
		t.Fatalf("events: %+v", got.all())
	}
}})

func TestOutputNote(t *testing.T) {
	s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = "/tmp/night" })
	at := where{Run: "r", Step: "s"}
	note := noteFor("/tmp/night")

	t.Run("built-in text is the old text", func(t *testing.T) {
		if got := builtinOutputNote(); got != oldOutputNote {
			t.Fatalf("built-in text: %q", got)
		}
		file, err := os.ReadFile("templates/output.txt")
		must(t, err)
		if string(file) != oldOutputNote+"\n" {
			t.Fatalf("templates/output.txt: %q", file)
		}
	})
	t.Run("note before the join note", func(t *testing.T) {
		if got := outputNote(s, at, prompt{Body: "Do work"}, "Join parents"); got != note+"\n\nJoin parents" {
			t.Fatalf("output note: %q", got)
		}
		if got := outputNote(s, at, prompt{Body: "Do work"}, ""); got != note {
			t.Fatalf("output note alone: %q", got)
		}
	})
	t.Run("files note first", func(t *testing.T) {
		p := prompt{Body: "Do work", FilesPath: "/archive/files"}
		got, err := filesPreamble(s, p, outputNote(s, at, p, "Join parents"))
		must(t, err)
		files, output, join := strings.Index(got, "/archive/files"), strings.Index(got, note), strings.Index(got, "Join parents")
		if files < 0 || output < files || join < output {
			t.Fatalf("order of the notes: %q", got)
		}
	})
	t.Run("own workdir", func(t *testing.T) {
		p := prompt{Body: "Do work in {output_dir}", Options: overrides{Workdir: "/srv/code"}, WorkFolder: "/srv/code"}
		if got := outputNote(s, at, p, "after"); got != "after" {
			t.Fatalf("a prompt with a workdir got a note: %q", got)
		}
		if got := withOutputDir(s, p).Body; got != "Do work in /srv/code" {
			t.Fatalf("the placeholder of a prompt with a workdir: %q", got)
		}
	})
	t.Run("placeholder in the prompt", func(t *testing.T) {
		p := prompt{Body: "Write to {output_dir}/a.txt"}
		if got := outputNote(s, at, p, ""); got != "" {
			t.Fatalf("a prompt that names the folder got a note: %q", got)
		}
		if got := withOutputDir(s, p).Body; got != "Write to /tmp/night/a.txt" {
			t.Fatalf("placeholder: %q", got)
		}
	})
	t.Run("unset", func(t *testing.T) {
		off := quietSettings(t, nil)
		p := prompt{Body: "Write to {output_dir}"}
		if got := outputNote(off, at, prompt{Body: "Do work"}, "after"); got != "after" {
			t.Fatalf("no setting, but a note: %q", got)
		}
		if got := withOutputDir(off, p).Body; got != p.Body {
			t.Fatalf("no setting, but the body changed: %q", got)
		}
	})
	t.Run("only a new session gets a note", func(t *testing.T) {
		got := captureEvents(t)
		bad := noteSettings(t, nil)
		must(t, os.MkdirAll(bad.path("templates/output.txt"), 0o750))
		given, _ := outputAttempt(t, bad, "gone") // the session is lost: a new one gets the note
		if !strings.HasPrefix(given, note) || len(got.named("prompt.output_note_failed")) != 1 {
			t.Fatalf("the fresh session was given %q, events %+v", given, got.all())
		}
		bad = noteSettings(t, nil)
		must(t, os.MkdirAll(bad.path("templates/output.txt"), 0o750))
		e, j := noteRun(t, bad, "Work")
		first := noteAttempt(t, e, bad, j, attemptInput{})
		before := len(got.named("prompt.output_note_failed"))
		resumed := noteAttempt(t, e, bad, j, attemptInput{session: first.session, told: &toldOutput{Dir: "/tmp/night"}})
		if resumed.err != nil || len(got.named("prompt.output_note_failed")) != before {
			t.Fatalf("the resumed session read the note file: %v, events %+v", resumed.err, got.all())
		}
	})
	t.Run("own file", func(t *testing.T) {
		own := noteSettings(t, nil)
		noteFile(t, own, "templates/output.txt", "\n  Files of this night: {output_dir}. Tell me where.  \n\n")
		if got := outputNote(own, at, prompt{Body: "Work"}, "after"); got != "Files of this night: /tmp/night. Tell me where.\n\nafter" {
			t.Fatalf("own file: %q", got)
		}
	})
	t.Run("custom path", func(t *testing.T) {
		own := noteSettings(t, func(c config) { c["harness"]["output_note"] = "notes/mine.txt" })
		noteFile(t, own, "notes/mine.txt", "Mine: {output_dir} {output_dir}")
		noteFile(t, own, "templates/output.txt", "Not this: {output_dir}")
		if got := outputNote(own, at, prompt{Body: "Work"}, ""); got != "Mine: /tmp/night /tmp/night" {
			t.Fatalf("custom path: %q", got)
		}
	})
	t.Run("a missing file is no problem", func(t *testing.T) {
		got := captureEvents(t)
		for _, setting := range []string{"templates/output.txt", "notes/typo.txt", "/nonexistent/folder/note.txt"} {
			missing := noteSettings(t, func(c config) { c["harness"]["output_note"] = setting })
			if text := outputNote(missing, at, prompt{Body: "Work"}, ""); text != note {
				t.Errorf("%s: %q", setting, text)
			}
		}
		if len(got.all()) != 0 {
			t.Fatalf("events: %+v", got.all())
		}
	})
	t.Run("empty setting", func(t *testing.T) {
		got := captureEvents(t)
		empty := noteSettings(t, func(c config) { c["harness"]["output_note"] = "" })
		noteFile(t, empty, "templates/output.txt", "Not this: {output_dir}")
		if text := outputNote(empty, at, prompt{Body: "Work"}, ""); text != note || len(got.all()) != 0 {
			t.Fatalf("empty setting: %q, events %+v", text, got.all())
		}
	})
	t.Run("a file that cannot be used", func(t *testing.T) {
		pipe := func(t *testing.T, path string) {
			must(t, os.MkdirAll(filepath.Dir(path), 0o750))
			must(t, syscall.Mkfifo(path, 0o600))
		}
		cases := map[string]func(t *testing.T, path string){
			"a folder": func(t *testing.T, path string) { must(t, os.MkdirAll(path, 0o750)) },
			"a pipe":   pipe,
			"too long": func(t *testing.T, path string) {
				noteFileAt(t, path, "{output_dir} "+strings.Repeat("x", outputNoteBytes))
			},
			"a NUL byte":     func(t *testing.T, path string) { noteFileAt(t, path, "{output_dir} \x00") },
			"not UTF-8":      func(t *testing.T, path string) { noteFileAt(t, path, "{output_dir} \xff\xfe") },
			"no placeholder": func(t *testing.T, path string) { noteFileAt(t, path, "Put files somewhere.") },
			"empty":          func(t *testing.T, path string) { noteFileAt(t, path, "") },
			"blank":          func(t *testing.T, path string) { noteFileAt(t, path, " \n\n") },
			"no access": func(t *testing.T, path string) {
				if os.Geteuid() == 0 {
					t.Skip("root can read a file with mode 000")
				}
				noteFileAt(t, path, "{output_dir}")
				must(t, os.Chmod(path, 0))
			},
		}
		for name, prepare := range cases {
			t.Run(name, func(t *testing.T) {
				got := captureEvents(t)
				bad := noteSettings(t, nil)
				prepare(t, bad.path("templates/output.txt"))
				text := outputNote(bad, at, prompt{Body: "Work"}, "after")
				found := got.named("prompt.output_note_failed")
				if text != note+"\n\nafter" || len(found) != 1 || len(got.all()) != 1 {
					t.Fatalf("note %q, events %+v", text, got.all())
				}
				if r := found[0]; r.Level != "warn" || r.Run != "r" || r.Step != "s" || r.Data["file"] != bad.path("templates/output.txt") || fieldText(r.Data["err"]) == "" {
					t.Fatalf("event: %+v", r)
				}
			})
		}
	})
	t.Run("the rules of the text", func(t *testing.T) {
		for text, ok := range map[string]bool{"Put files in {output_dir}.": true, "": false, "Nothing here": false, "{output_dir}\xff": false, "{output_dir}\x00": false, strings.Repeat("x", outputNoteBytes) + "{output_dir}": false} {
			if err := checkOutputNote(text); (err == nil) != ok {
				t.Errorf("%.30q: %v", text, err)
			}
		}
	})
	t.Run("unset gives the same bytes", func(t *testing.T) {
		for _, dir := range []string{"/tmp/night", ""} {
			plain := noteSettings(t, func(c config) { c["harness"]["output_dir"] = dir })
			given, _ := outputAttempt(t, plain, "")
			want := "Left"
			if dir != "" {
				want = noteFor(dir) + "\n\nLeft"
			}
			if strings.TrimRight(given, "\n") != want {
				t.Fatalf("output_dir %q: the harness was given %q, want %q", dir, given, want)
			}
		}
	})
}

// noteFileAt writes a file and its folder.
func noteFileAt(t *testing.T, path, text string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o750))
	write(t, path, text)
}
