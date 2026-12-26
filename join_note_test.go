package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// inRun names steps of one run.
func inRun(run string, names ...string) []stepRef {
	refs := make([]stepRef, 0, len(names))
	for _, name := range names {
		refs = append(refs, stepRef{run, name})
	}
	return refs
}

func TestJoinNote(t *testing.T) {
	const runID = "2026-12-23_1700"
	setup := func(t *testing.T, template string) (*settings, string) {
		t.Helper()
		s := testSettings(t, nil)
		path := s.path("join.txt")
		write(t, path, template)
		s.values["harness"]["join_note"] = "join.txt"
		root := filepath.Join(s.folder("results"), runID)
		must(t, os.MkdirAll(root, 0750))
		return s, root
	}

	t.Run("answers", func(t *testing.T) {
		s, root := setup(t, "JOIN {count}\n{answers}\nCOUNT {count}\n")
		write(t, filepath.Join(root, "1a-plan.md"), "first {branch}")
		note, err := joinNote(s, inRun(runID, "1a-plan.md", "1b-review.md"), map[string]string{"1a-plan.md": "a", "1b-review.md": "b"})
		must(t, err)
		want := "JOIN 2\n## Chain a — 1a-plan.md\n\nfirst {branch}\n\n## Chain b — 1b-review.md\n\n(no answer was saved)\nCOUNT 2"
		if note != want {
			t.Fatalf("join note:\n%q\nwant:\n%q", note, want)
		}
	})

	t.Run("answers of steps of two runs", func(t *testing.T) {
		s, root := setup(t, "JOIN {count}\n{answers}")
		write(t, filepath.Join(root, "plan.md"), "first")
		must(t, os.MkdirAll(filepath.Join(s.folder("results"), "2026-12-24_1700"), 0750))
		write(t, filepath.Join(s.folder("results"), "2026-12-24_1700", "review.md"), "second")
		note, err := joinNote(s, []stepRef{{runID, "plan.md"}, {"2026-12-24_1700", "review.md"}}, map[string]string{"plan.md": "a", "review.md": "b"})
		must(t, err)
		if want := "JOIN 2\n## Chain a — plan.md\n\nfirst\n\n## Chain b — review.md\n\nsecond"; note != want {
			t.Fatalf("join note:\n%q\nwant:\n%q", note, want)
		}
	})

	t.Run("answer limit and utf8", func(t *testing.T) {
		s, root := setup(t, "{answers}")
		answer := []byte(strings.Repeat("é", (16<<10)/2-1))
		answer = append(answer, 0xff)
		answer = append(answer, []byte(strings.Repeat("z", 1<<20))...)
		must(t, os.WriteFile(filepath.Join(root, "1a-long.md"), answer, 0600))
		note, err := joinNote(s, inRun(runID, "1a-long.md"), map[string]string{"1a-long.md": "a"})
		must(t, err)
		path := filepath.Join(root, "1a-long.md")
		cut := "[cut: the whole answer is in " + path + "]"
		if !utf8.ValidString(note) || !strings.Contains(note, cut) {
			t.Fatalf("cut answer is not valid UTF-8 or lacks its path: %q", note[len(note)-min(len(note), 300):])
		}
		if strings.Count(note, "é")*len("é") > 16<<10 {
			t.Fatalf("answer exceeded 16 KiB: %d bytes", strings.Count(note, "é")*len("é"))
		}
	})

	t.Run("note limit with 26 parents", func(t *testing.T) {
		s, root := setup(t, "Parents: {count}\n\n{answers}")
		parents := make([]string, 26)
		lanes := make(map[string]string, len(parents))
		for i := range parents {
			parents[i] = fmt.Sprintf("1%c-answer.md", 'a'+i)
			lanes[parents[i]] = string(rune('a' + i))
			write(t, filepath.Join(root, outputName(parents[i], ".md")), strings.Repeat(string(rune('A'+i)), 1<<20))
		}
		note, err := joinNote(s, inRun(runID, parents...), lanes)
		must(t, err)
		if len(note) > 64<<10 {
			t.Fatalf("join note is %d bytes, want at most 64 KiB", len(note))
		}
		for _, parent := range parents {
			if !strings.Contains(note, parent) {
				t.Fatalf("join note omitted %s", parent)
			}
		}
		if !strings.Contains(note, "Parents: 26") {
			t.Fatalf("count was not substituted: %q", note[:min(len(note), 100)])
		}
	})

	t.Run("template", func(t *testing.T) {
		t.Run("empty setting", func(t *testing.T) {
			s := testSettings(t, nil)
			s.values["harness"]["join_note"] = ""
			note, err := joinNote(s, inRun(runID, "missing.md"), nil)
			if err != nil || note != "" {
				t.Fatalf("empty setting returned %q, %v", note, err)
			}
		})

		t.Run("missing", func(t *testing.T) {
			s := testSettings(t, nil)
			s.values["harness"]["join_note"] = "missing-join.txt"
			_, err := joinNote(s, inRun(runID, "1a.md"), map[string]string{"1a.md": "a"})
			if err == nil || !strings.Contains(err.Error(), "missing-join.txt") {
				t.Fatalf("missing template error: %v", err)
			}
		})

		t.Run("answer read failure", func(t *testing.T) {
			s, root := setup(t, "{answers}")
			must(t, os.Mkdir(filepath.Join(root, "1a-folder.md"), 0750))
			_, err := joinNote(s, inRun(runID, "1a-folder.md"), map[string]string{"1a-folder.md": "a"})
			if err == nil || errors.Is(err, os.ErrNotExist) {
				t.Fatalf("answer read failure: %v", err)
			}
		})
	})
}
