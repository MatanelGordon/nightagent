package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// briefShop is an engine with the project shop, whose context is the folder
// docs in the folder of the project.
type briefShop struct {
	s               *settings
	e               *engine
	folder, context string
}

func newBriefShop(t *testing.T, change func(*settings, *project)) briefShop {
	t.Helper()
	s := quietSettings(t, nil)
	b := briefShop{s: s, folder: projectFolderIn(t, s, "shop")}
	b.context = filepath.Join(b.folder, "docs")
	must(t, os.MkdirAll(b.context, 0700))
	p := shopAt(b.folder)
	p.Context, p.Description = "docs", "Sells shoes."
	if change != nil {
		change(s, &p)
	}
	storedProjects(t, s, p)
	b.e = idleEngine(t, s)
	return b
}

// put writes a file in the folder of the project, and the folders above it.
func (b briefShop) put(t *testing.T, name, text string) {
	t.Helper()
	path := filepath.Join(b.folder, name)
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	write(t, path, text)
}

// read is the brief of shop, and the answer as it was sent.
func (b briefShop) read(t *testing.T) (projectBrief, string) {
	t.Helper()
	response := send(b.e, "GET", "/api/projects/shop/brief", "", nil)
	if response.Code != 200 {
		t.Fatalf("the brief answered %d %s", response.Code, response.Body)
	}
	var brief projectBrief
	must(t, json.Unmarshal(response.Body.Bytes(), &brief))
	return brief, response.Body.String()
}

func contextPaths(brief projectBrief) []string {
	paths := []string{}
	for _, file := range brief.Context.Files {
		paths = append(paths, file.Path)
	}
	return paths
}

// wantContext checks the paths of the context files and how many were left out.
func wantContext(t *testing.T, brief projectBrief, leftOut int, paths ...string) {
	t.Helper()
	if got := contextPaths(brief); !slices.Equal(got, paths) || brief.Context.LeftOut != leftOut || brief.Context.Problem != "" {
		t.Errorf("the context has %q, %d left out, problem %q, want %q and %d", got, brief.Context.LeftOut, brief.Context.Problem, paths, leftOut)
	}
}

func wantKeys(t *testing.T, what string, value any, keys ...string) {
	t.Helper()
	got := slices.Sorted(maps.Keys(value.(map[string]any)))
	slices.Sort(keys)
	if !slices.Equal(got, keys) {
		t.Errorf("%s has the keys %q, want %q", what, got, keys)
	}
}

func TestProjectBrief(t *testing.T) {
	t.Run("the whole shape", func(t *testing.T) {
		b := newBriefShop(t, func(_ *settings, p *project) { p.Decisions = "strict" })
		b.put(t, "docs/rules.md", "Be kind.\n")
		b.put(t, "README.md", "# Shop\n")
		must(t, os.MkdirAll(filepath.Join(b.folder, "cart"), 0700))
		at := time.Date(2026, 12, 18, 5, 0, 0, 0, time.UTC)
		id := finishedHistoryRun(t, b.e, at, "manual", inProject(b.s, "1a-a.md", "shop"))
		answersFileOf(t, b.s, "shop", answerLine("Which cart?")+"\n")
		response, body := historyCall(t, b.e, "GET", "/api/projects/shop/brief", "")
		if response.Code != 200 {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		wantKeys(t, "the brief", body, "project", "description", "context", "scope", "recent", "answers")
		want := map[string]any{
			"project":     map[string]any{"id": "shop", "name": "Web shop", "decisions": "strict", "machine": ""},
			"description": "Sells shoes.",
			"context":     map[string]any{"files": []any{map[string]any{"path": "rules.md", "bytes": 9, "text": "Be kind.\n"}}, "left_out": 0},
			"scope":       map[string]any{"entries": []any{"README.md", "cart/", "docs/"}, "more": 0, "readme": "# Shop\n", "readable": true},
			"recent":      []any{map[string]any{"run": id, "step": "1a-a.md", "title": "Text of 1a-a.md", "status": "done", "at": "2026-12-18T05:00:00Z"}},
			"answers":     []any{map[string]any{"question": "Which cart?", "answer": "yes", "by": "you", "at": "2027-01-02T03:04:05Z"}},
		}
		for key, value := range want {
			wanted, err := json.Marshal(value)
			must(t, err)
			if got, err := json.Marshal(body[key]); err != nil || string(got) != string(wanted) {
				t.Errorf("%s is %s, want %s (%v)", key, got, wanted, err)
			}
		}
	})
	t.Run("an empty project", func(t *testing.T) {
		for name, context := range map[string]string{"no context": "", "an empty context": "docs"} {
			b := newBriefShop(t, func(_ *settings, p *project) { p.Context = context })
			must(t, os.Remove(b.context))
			if context != "" {
				must(t, os.Mkdir(b.context, 0700))
			}
			_, body := b.read(t)
			for _, part := range []string{`"context":{"files":[],"left_out":0}`, `"more":0,"readme":"","readable":true}`, `"recent":[]`, `"answers":[]`} {
				if !strings.Contains(body, part) {
					t.Errorf("%s: no %s in %s", name, part, body)
				}
			}
			if strings.Contains(body, "null") || strings.Contains(body, "problem") || strings.Contains(body, "answers_skipped") {
				t.Errorf("%s: %s", name, body)
			}
		}
	})
	t.Run("requests", func(t *testing.T) {
		b := newBriefShop(t, nil)
		for target, status := range map[string]int{"/api/projects/nothing/brief": 404, "/api/projects/Bad%20Id/brief": 400} {
			if response := send(b.e, "GET", target, "", nil); response.Code != status {
				t.Errorf("GET %s answered %d %s, want %d", target, response.Code, response.Body, status)
			}
		}
		if response := send(b.e, "POST", "/api/projects/shop/brief", "{}", nil); response.Code != 404 {
			t.Errorf("POST answered %d", response.Code)
		}
		b.e.failProjects(b.s, errors.New("broken"), "read")
		response, answer := historyCall(t, b.e, "GET", "/api/projects/shop/brief", "")
		if response.Code != 503 || answer["code"] != "projects_unavailable" {
			t.Errorf("with a fault of the list: %d %v", response.Code, answer)
		}
	})
}

func TestProjectBriefContextLimits(t *testing.T) {
	t.Run("64 KiB are given", func(t *testing.T) {
		b := newBriefShop(t, nil)
		b.put(t, "docs/a.md", strings.Repeat("a", briefContextBytes-10-len("a.mdb.md")))
		b.put(t, "docs/b.md", strings.Repeat("b", 10))
		brief, _ := b.read(t)
		wantContext(t, brief, 0, "a.md", "b.md")
	})
	t.Run("one byte more is left out", func(t *testing.T) {
		b := newBriefShop(t, nil)
		b.put(t, "docs/a.md", strings.Repeat("a", briefContextBytes-10-len("a.mdb.md")))
		b.put(t, "docs/b.md", strings.Repeat("b", 11))
		brief, _ := b.read(t)
		wantContext(t, brief, 1, "a.md")
	})
	t.Run("a smaller later file still comes", func(t *testing.T) {
		b := newBriefShop(t, nil)
		b.put(t, "docs/a.md", strings.Repeat("a", briefContextBytes+1))
		b.put(t, "docs/b.md", "small")
		brief, _ := b.read(t)
		wantContext(t, brief, 1, "b.md")
		if file := brief.Context.Files[0]; file.Bytes != 5 || file.Text != "small" {
			t.Errorf("the file is %+v", file)
		}
	})
	t.Run("the limit counts the scrubbed text", func(t *testing.T) {
		b := newBriefShop(t, nil)
		t.Setenv("BRIEF_TEST_TOKEN", "hush-4711")
		shrinks := strings.Repeat("hush-4711\n", 100) // each [hidden] is one byte shorter
		b.put(t, "docs/a.md", shrinks)
		b.put(t, "docs/b.md", strings.Repeat("b", briefContextBytes-len(shrinks)+100-len("a.mdb.md")))
		brief, _ := b.read(t)
		wantContext(t, brief, 0, "a.md", "b.md")
		if got := brief.Context.Files[0].Bytes; got != len(shrinks) {
			t.Errorf("bytes is %d, want the size of the file, %d", got, len(shrinks))
		}
	})
	t.Run("long paths of empty files count", func(t *testing.T) {
		b := newBriefShop(t, nil)
		deep := strings.Repeat(strings.Repeat("n", 200)+"/", 10)
		for i := range 50 {
			b.put(t, fmt.Sprintf("docs/%s%d.md", deep, i), "")
		}
		brief, _ := b.read(t)
		size := 0
		for _, path := range contextPaths(brief) {
			size += len(path)
		}
		if given := len(brief.Context.Files); size > briefContextBytes || given < 30 || given+brief.Context.LeftOut != 50 {
			t.Errorf("%d files with %d bytes of paths, %d left out", given, size, brief.Context.LeftOut)
		}
	})
	t.Run("top files before deep ones", func(t *testing.T) {
		b := newBriefShop(t, nil)
		for _, name := range []string{"a/a/a.md", "a/z.md", "a-b/x.md", "z.md", "b.md"} {
			b.put(t, "docs/"+name, name)
		}
		brief, _ := b.read(t)
		wantContext(t, brief, 0, "b.md", "z.md", "a-b/x.md", "a/z.md", "a/a/a.md")
	})
	t.Run("200 files", func(t *testing.T) {
		b := newBriefShop(t, nil)
		for i := range briefContextFiles {
			b.put(t, fmt.Sprintf("docs/%03d.md", i), "x")
		}
		brief, _ := b.read(t)
		if len(brief.Context.Files) != 200 || brief.Context.LeftOut != 0 {
			t.Errorf("%d files, %d left out", len(brief.Context.Files), brief.Context.LeftOut)
		}
		b.put(t, "docs/more/a.md", "x")
		if brief, _ = b.read(t); len(brief.Context.Files) != 200 || brief.Context.LeftOut != 1 {
			t.Errorf("of 201: %d files, %d left out", len(brief.Context.Files), brief.Context.LeftOut)
		}
	})
	t.Run("only text", func(t *testing.T) {
		b := newBriefShop(t, nil)
		for name, text := range map[string]string{"empty.md": "", "nul.bin": "a\x00b", "latin.txt": "caf\xe9", "ok.md": "café"} {
			b.put(t, "docs/"+name, text)
		}
		brief, _ := b.read(t)
		wantContext(t, brief, 2, "empty.md", "ok.md")
	})
	t.Run("too many names", func(t *testing.T) {
		b := newBriefShop(t, nil)
		b.put(t, "docs/top.md", "top")
		for i := range browseRead {
			must(t, os.MkdirAll(filepath.Join(b.context, "a"), 0700))
			must(t, os.WriteFile(filepath.Join(b.context, "a", fmt.Sprintf(".%d", i)), nil, 0600))
		}
		brief, _ := b.read(t)
		// The two names of the top folder use up a part, so the folder a is not read to its end.
		wantContext(t, brief, 1, "top.md")
	})
}

func TestProjectBriefScopeLimits(t *testing.T) {
	t.Run("200 names", func(t *testing.T) {
		b := newBriefShop(t, nil) // it has the folder docs
		for i := range briefEntries - 1 {
			b.put(t, fmt.Sprintf("%03d.md", i), "x")
		}
		brief, _ := b.read(t)
		if scope := brief.Scope; len(scope.Entries) != 200 || scope.More != 0 || scope.Entries[0] != "000.md" || scope.Entries[199] != "docs/" {
			t.Errorf("%d names, %d more: %q", len(scope.Entries), scope.More, scope.Entries)
		}
		b.put(t, "000-first.md", "x")
		b.put(t, ".hidden", "x")
		if brief, _ = b.read(t); len(brief.Scope.Entries) != 200 || brief.Scope.More != 1 || slices.Contains(brief.Scope.Entries, "docs/") {
			t.Errorf("of 201: %d names, %d more", len(brief.Scope.Entries), brief.Scope.More)
		}
	})
	for name, test := range map[string]struct{ text, want string }{
		"4 KiB":               {strings.Repeat("a", 4096), strings.Repeat("a", 4096)},
		"one byte more":       {strings.Repeat("a", 4097), strings.Repeat("a", 4093) + "…"},
		"a rune at the cut":   {strings.Repeat("a", 4092) + "éééé", strings.Repeat("a", 4092) + "…"},
		"more than is read":   {strings.Repeat("a", 80<<10), strings.Repeat("a", 4093) + "…"},
		"a rune at the read":  {strings.Repeat("a", briefReadBytes-1) + "é", strings.Repeat("a", 4093) + "…"},
		"no text":             {"a\x00", ""},
		"not UTF-8":           {"caf\xe9", ""},
		"a shorter last line": {"# Shop\nx", "# Shop\nx"},
	} {
		t.Run("a README, "+name, func(t *testing.T) {
			b := newBriefShop(t, nil)
			b.put(t, "ReadMe.md", test.text)
			brief, _ := b.read(t)
			if brief.Scope.Readme != test.want {
				t.Errorf("%d bytes that end in %q, want %d", len(brief.Scope.Readme), brief.Scope.Readme[max(0, len(brief.Scope.Readme)-8):], len(test.want))
			}
		})
	}
	t.Run("which README", func(t *testing.T) {
		b := newBriefShop(t, nil)
		must(t, os.Mkdir(filepath.Join(b.folder, "README.md"), 0700))
		b.put(t, "readme", "last")
		b.put(t, "README.TXT", "third")
		if brief, _ := b.read(t); brief.Scope.Readme != "third" {
			t.Errorf("the README is %q", brief.Scope.Readme)
		}
	})
}

func TestProjectBriefRecent(t *testing.T) {
	t.Run("20 steps, newest first", func(t *testing.T) {
		b := newBriefShop(t, nil)
		at := time.Date(2026, 12, 1, 5, 0, 0, 0, time.UTC)
		var ids []string
		for i := range briefSteps + 1 {
			ids = append(ids, finishedHistoryRun(t, b.e, at.Add(time.Duration(i)*time.Hour), "manual", inProject(b.s, "1a-a.md", "shop"), inProject(b.s, "1b-b.md", "")))
		}
		slices.Reverse(ids)
		brief, _ := b.read(t)
		var got []string
		for _, step := range brief.Recent {
			if got = append(got, step.Run); step.Step != "1a-a.md" {
				t.Errorf("a step of no project: %+v", step)
			}
		}
		if !slices.Equal(got, ids[:briefSteps]) {
			t.Errorf("the runs are %q, want %q", got, ids[:briefSteps])
		}
	})
	t.Run("the last steps of a long run", func(t *testing.T) {
		b := newBriefShop(t, nil)
		at := time.Date(2026, 12, 1, 5, 0, 0, 0, time.UTC)
		old := finishedHistoryRun(t, b.e, at, "manual", inProject(b.s, "1a-old.md", "shop"))
		var items []prompt
		for i := range briefSteps + 5 {
			items = append(items, inProject(b.s, fmt.Sprintf("%da-p.md", i+1), "shop"))
		}
		long := finishedHistoryRun(t, b.e, at.Add(9*time.Hour), "manual", items...)
		locked(b.e, long, func(r *run) {
			for i, st := range r.Steps {
				if st.Finished = at.Add(time.Duration(i+1) * time.Minute); i >= briefSteps {
					st.Status, st.Started, st.Finished = "queued", time.Time{}, time.Time{}
				}
			}
			r.Steps[briefSteps].Status, r.Steps[briefSteps].Started = "running", at.Add(time.Hour)
		})
		brief, _ := b.read(t)
		if first, last := brief.Recent[0], brief.Recent[briefSteps-1]; first.Status != "running" || !first.At.Equal(at.Add(time.Hour)) || last.Status != "done" || !last.At.Equal(at.Add(2*time.Minute)) {
			t.Errorf("the first is %+v, the last %+v", first, last)
		}
		for _, step := range brief.Recent {
			if step.Run == old || step.At == nil {
				t.Errorf("%+v is not one of the newest", step)
			}
		}
	})
	t.Run("copies that are gone, and a step that waits", func(t *testing.T) {
		b := newBriefShop(t, nil)
		at := time.Date(2026, 12, 1, 5, 0, 0, 0, time.UTC)
		removed := finishedHistoryRun(t, b.e, at, "manual", inProject(b.s, "1a-a.md", "shop"))
		locked(b.e, removed, func(r *run) { r.Archive = &outputState{State: "removed", At: time.Now(), KeepDays: 7} })
		lost := finishedHistoryRun(t, b.e, at.Add(2*time.Hour), "manual", inProject(b.s, "1a-a.md", "shop"))
		must(t, os.Remove(archivedPath(b.s, lost, "1a-a.md")))
		b.e.mu.Lock()
		r, err := b.e.createRun(time.Now(), []prompt{inProject(b.s, "1a-wait.md", "shop")}, nil, nil, "manual")
		b.e.mu.Unlock()
		must(t, err)
		opens := countArchiveOpens(t)
		brief, _ := b.read(t)
		if len(brief.Recent) != 3 || opens.Load() != 2 {
			t.Fatalf("%d copies opened for %+v", opens.Load(), brief.Recent)
		}
		waits := brief.Recent[2]
		if waits.Run != r.ID || waits.At != nil || waits.Status != "queued" || waits.Title != "Text of 1a-wait.md" {
			t.Errorf("the step that waits: %+v", waits)
		}
		if brief.Recent[0].Title != "" || brief.Recent[1].Title != "" || brief.Recent[1].Run != removed || brief.Recent[1].At == nil {
			t.Errorf("steps without a copy: %+v", brief.Recent[:2])
		}
	})
}

func TestProjectBriefAnswers(t *testing.T) {
	b := newBriefShop(t, nil)
	var lines strings.Builder
	for i := range briefAnswers + 1 {
		lines.WriteString(answerLine(fmt.Sprintf("q%d", i)) + "\n")
	}
	path := answersFileOf(t, b.s, "shop", lines.String()+"no answer\n")
	brief, _ := b.read(t)
	if len(brief.Answers) != 50 || brief.Answers[0].Question != "q50" || brief.Answers[49].Question != "q1" || brief.Skipped != 1 {
		t.Errorf("%d answers, %d skipped: %+v", len(brief.Answers), brief.Skipped, brief.Answers)
	}
	long := fmt.Sprintf(`{"question":%q,"answer":%q,"by":"decided","at":"2027-01-02T03:04:05Z"}`, strings.Repeat("é", briefQuestionChars+1), strings.Repeat("é", briefAnswerChars+1))
	write(t, path, long+"\n")
	brief, _ = b.read(t)
	if got := brief.Answers[0]; got.Question != strings.Repeat("é", briefQuestionChars-1)+"…" || got.Answer != strings.Repeat("é", briefAnswerChars-1)+"…" || got.By != "decided" {
		t.Errorf("a long answer: %d and %d characters, by %q", len([]rune(got.Question)), len([]rune(got.Answer)), got.By)
	}
	must(t, os.Remove(path))
	must(t, os.Mkdir(path, 0700))
	if response := send(b.e, "GET", "/api/projects/shop/brief", "", nil); response.Code != 500 || strings.Contains(response.Body.String(), path) {
		t.Errorf("answers that cannot be read: %d %s", response.Code, response.Body)
	}
}
