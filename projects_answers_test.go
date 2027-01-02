package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// answerLine is one good line of the file, without the newline.
func answerLine(question string) string {
	return fmt.Sprintf(`{"question":%q,"answer":"yes","by":"you","run":"r1","at":"2027-01-02T03:04:05Z"}`, question)
}

// answersFileOf writes the file of the past answers of a project.
func answersFileOf(t *testing.T, s *settings, id, content string) string {
	t.Helper()
	path := projectAnswersPath(s, id)
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	write(t, path, content)
	return path
}

// questionsOf is the questions of the answers, in their order.
func questionsOf(answers []projectPastAnswer) string {
	var names []string
	for _, a := range answers {
		names = append(names, a.Question)
	}
	return strings.Join(names, ",")
}

// wantAnswers reads the file and checks the questions and the skipped count.
func wantAnswers(t *testing.T, s *settings, most int, questions string, skipped int) {
	t.Helper()
	got, n, err := readProjectAnswers(s, "shop", most)
	if err != nil {
		t.Fatal(err)
	}
	if questionsOf(got) != questions || n != skipped {
		t.Fatalf("got %q with %d skipped, want %q with %d skipped", questionsOf(got), n, questions, skipped)
	}
}

func TestProjectAnswers(t *testing.T) {
	t.Run("newest first, at most most, as in the file", func(t *testing.T) {
		s := quietSettings(t, nil)
		answersFileOf(t, s, "shop", answerLine("a")+"\n"+answerLine("b")+"\n"+answerLine("c")+"\n")
		wantAnswers(t, s, 2, "c,b", 0)
		wantAnswers(t, s, 50, "c,b,a", 0)
		wantAnswers(t, s, 0, "", 0)
		got, _, _ := readProjectAnswers(s, "shop", 1)
		if got[0].Answer != "yes" || got[0].By != "you" || got[0].Run != "r1" || got[0].At.Year() != 2027 {
			t.Fatalf("the fields are %+v", got[0])
		}
	})

	t.Run("each kind of bad line is skipped and counted", func(t *testing.T) {
		long := fmt.Sprintf(`{"question":"q","answer":"%s","by":"you","at":"2027-01-02T03:04:05Z"}`, strings.Repeat("x", 64<<10))
		bad := map[string]string{
			"not json":           `hello`,
			"an array":           `[1]`,
			"a string":           `"x"`,
			"two values":         answerLine("x") + ` ` + answerLine("y"),
			"a wrong type":       `{"question":5,"answer":"a","by":"you","at":"2027-01-02T03:04:05Z"}`,
			"no question":        `{"answer":"a","by":"you","at":"2027-01-02T03:04:05Z"}`,
			"a blank question":   `{"question":" \t","answer":"a","by":"you","at":"2027-01-02T03:04:05Z"}`,
			"no answer":          `{"question":"q","by":"you","at":"2027-01-02T03:04:05Z"}`,
			"a blank answer":     `{"question":"q","answer":"  ","by":"you","at":"2027-01-02T03:04:05Z"}`,
			"an unknown by":      `{"question":"q","answer":"a","by":"me","at":"2027-01-02T03:04:05Z"}`,
			"no by":              `{"question":"q","answer":"a","at":"2027-01-02T03:04:05Z"}`,
			"no at":              `{"question":"q","answer":"a","by":"you"}`,
			"a zero at":          `{"question":"q","answer":"a","by":"you","at":"0001-01-01T00:00:00Z"}`,
			"a bad at":           `{"question":"q","answer":"a","by":"you","at":"soon"}`,
			"null":               `null`,
			"not UTF-8":          "{\"question\":\"q\xff\",\"answer\":\"a\",\"by\":\"you\",\"at\":\"2027-01-02T03:04:05Z\"}",
			"longer than 64 KiB": long,
		}
		for name, line := range bad {
			t.Run(name, func(t *testing.T) {
				s := quietSettings(t, nil)
				answersFileOf(t, s, "shop", answerLine("a")+"\n"+line+"\n"+answerLine("b")+"\n")
				wantAnswers(t, s, 50, "b,a", 1)
			})
		}
	})

	t.Run("a line of exactly 64 KiB counts", func(t *testing.T) {
		s := quietSettings(t, nil)
		head := `{"question":"q","answer":"`
		tail := `","by":"you","at":"2027-01-02T03:04:05Z"}`
		line := head + strings.Repeat("x", 64<<10-len(head)-len(tail)) + tail
		answersFileOf(t, s, "shop", line+"\n")
		wantAnswers(t, s, 50, "q", 0)
	})

	t.Run("an unknown key is ignored", func(t *testing.T) {
		s := quietSettings(t, nil)
		answersFileOf(t, s, "shop", `{"question":"q","answer":"a","by":"default","at":"2027-01-02T03:04:05Z","later":{"x":1}}`+"\n")
		wantAnswers(t, s, 50, "q", 0)
	})

	t.Run("empty lines are passed over and not counted", func(t *testing.T) {
		s := quietSettings(t, nil)
		answersFileOf(t, s, "shop", "\n"+answerLine("a")+"\n\n  \n"+answerLine("b")+"\n\n")
		wantAnswers(t, s, 50, "b,a", 0)
	})

	t.Run("line ends of CRLF", func(t *testing.T) {
		s := quietSettings(t, nil)
		answersFileOf(t, s, "shop", answerLine("a")+"\r\n"+answerLine("b")+"\r\n")
		wantAnswers(t, s, 50, "b,a", 0)
	})

	t.Run("the last line without a newline", func(t *testing.T) {
		s := quietSettings(t, nil)
		answersFileOf(t, s, "shop", answerLine("a")+"\n"+answerLine("b"))
		wantAnswers(t, s, 50, "b,a", 0)
		cut := answerLine("b")
		answersFileOf(t, s, "shop", answerLine("a")+"\n"+cut[:len(cut)-9])
		wantAnswers(t, s, 50, "a", 1)
	})

	t.Run("a file over 1 MiB is read from its last MiB", func(t *testing.T) {
		filler := `{"question":"` + strings.Repeat("f", 1000) + `","answer":"a","by":"you","at":"2027-01-02T03:04:05Z"}` + "\n"
		old := answerLine("old") + "\n"
		tail := strings.Repeat(filler, (1<<20)/len(filler)-1) + answerLine("new") + "\n"
		pad := strings.Repeat("\n", 1<<20-len(tail)) // the tail is exactly 1 MiB with it

		t.Run("the cut is inside a line", func(t *testing.T) {
			s := quietSettings(t, nil)
			answersFileOf(t, s, "shop", old+pad[:len(pad)-5]+tail+strings.Repeat("\n", 0))
			got, skipped, err := readProjectAnswers(s, "shop", 1000)
			if err != nil || skipped != 0 || got[0].Question != "new" || strings.Contains(questionsOf(got), "old") {
				t.Fatalf("got %d answers, %d skipped, %v", len(got), skipped, err)
			}
		})
		t.Run("the cut is exactly between two lines", func(t *testing.T) {
			s := quietSettings(t, nil)
			whole := answerLine("first") + "\n"
			rest := strings.Repeat("\n", 1<<20-len(whole)-len(answerLine("last"))-1) + answerLine("last") + "\n"
			answersFileOf(t, s, "shop", old+whole+rest)
			got, skipped, err := readProjectAnswers(s, "shop", 10)
			if err != nil || skipped != 0 || questionsOf(got) != "last,first" {
				t.Fatalf("got %q, %d skipped, %v", questionsOf(got), skipped, err)
			}
		})
		t.Run("a cut line of garbage is not counted", func(t *testing.T) {
			s := quietSettings(t, nil)
			answersFileOf(t, s, "shop", strings.Repeat("x", 10)+"\n"+strings.Repeat("\n", 1<<20-len(answerLine("z"))-1)+answerLine("z")+"\n")
			wantAnswers(t, s, 10, "z", 0)
		})
	})

	t.Run("a missing file or folder is no answers and makes nothing", func(t *testing.T) {
		s := quietSettings(t, nil)
		wantAnswers(t, s, 50, "", 0)
		if _, err := os.Stat(filepath.Dir(projectsPath(s))); !os.IsNotExist(err) {
			t.Fatalf("the read made the folder: %v", err)
		}
		must(t, os.MkdirAll(filepath.Dir(projectsPath(s)), 0700))
		wantAnswers(t, s, 50, "", 0)
		if _, err := os.Stat(filepath.Dir(projectAnswersPath(s, "shop"))); !os.IsNotExist(err) {
			t.Fatalf("the read made the answers folder: %v", err)
		}
	})

	t.Run("a link and a folder in its place are errors", func(t *testing.T) {
		s := quietSettings(t, nil)
		target := filepath.Join(t.TempDir(), "other.jsonl")
		write(t, target, answerLine("a")+"\n")
		path := answersFileOf(t, s, "shop", "")
		must(t, os.Remove(path))
		must(t, os.Symlink(target, path))
		if _, _, err := readProjectAnswers(s, "shop", 5); err == nil {
			t.Error("a link was read")
		}
		must(t, os.Remove(path))
		must(t, os.Mkdir(path, 0700))
		if _, _, err := readProjectAnswers(s, "shop", 5); err == nil {
			t.Error("a folder was read")
		}
	})

	t.Run("a file that cannot be read is an error", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads every file")
		}
		s := quietSettings(t, nil)
		must(t, os.Chmod(answersFileOf(t, s, "shop", answerLine("a")+"\n"), 0))
		if _, _, err := readProjectAnswers(s, "shop", 5); err == nil {
			t.Error("a file without permission was read")
		}
	})

	t.Run("an ID that is not one is refused", func(t *testing.T) {
		s := quietSettings(t, nil)
		for _, id := range []string{"../x", "", "A", "a/b", "a.b"} {
			if _, _, err := readProjectAnswers(s, id, 5); err == nil {
				t.Errorf("the ID %q was accepted", id)
			}
		}
	})

	t.Run("the file stays when the project is removed", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		addTestProject(t, e, "shop", "Shop", projectFolderIn(t, s, "shop"))
		path := answersFileOf(t, s, "shop", answerLine("a")+"\n")
		if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
			t.Fatalf("DELETE: %d %s", response.Code, response.Body)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("the file is gone: %v", err)
		}
		wantAnswers(t, s, 5, "a", 0)
	})
}
