package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// swapFolder is an engine on a folder with two prompts. Each has a file that
// says to which text it belongs.
func swapFolder(t *testing.T, byName bool, first, second string) (*engine, *folderSource) {
	t.Helper()
	root := t.TempDir()
	inbox := filepath.Join(root, "inbox")
	for name, text := range map[string]string{first: "One", second: "Two"} {
		must(t, os.MkdirAll(filepath.Join(inbox, filesFolder(name)), 0750))
		write(t, filepath.Join(inbox, name), text)
		write(t, filepath.Join(inbox, filesFolder(name), "of.txt"), text)
	}
	s := quietSettings(t, nil)
	config := sourceConfig{ID: "team", Kind: "folder", Name: "Team", Enabled: true, ScheduleByName: byName, Snapshot: "move",
		Timeout: 30 * time.Second, Fields: map[string]any{"path": root, "inbox": "inbox", "outputs": ""}}
	opened, err := openFolderSource(config, sourceEnv{Settings: s, StateDir: t.TempDir()})
	must(t, err)
	src := opened.(*folderSource)
	return withSources(t, s, src), src
}

// waitingIn gives the prompts of an inbox as "name=text", as anyone sees them. A
// prompt without its own files is an error at any moment.
func waitingIn(t *testing.T, inbox string) []string {
	t.Helper()
	entries, err := os.ReadDir(inbox)
	must(t, err)
	var found []string
	for _, entry := range entries {
		if entry.IsDir() || !safeName(entry.Name()) {
			continue
		}
		text := fileText(t, filepath.Join(inbox, entry.Name()))
		if files := fileText(t, filepath.Join(inbox, filesFolder(entry.Name()), "of.txt")); files != text {
			t.Errorf("%s says %q and has the files of %q", entry.Name(), text, files)
		}
		found = append(found, entry.Name()+"="+text)
	}
	return found
}

func hiddenIn(t *testing.T, inbox string) []string {
	t.Helper()
	entries, err := os.ReadDir(inbox)
	must(t, err)
	var found []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			found = append(found, entry.Name())
		}
	}
	return found
}

func swapRequest(e *engine, first, second string) (int, string) {
	response := send(e, http.MethodPost, "/api/sources/team/prompts/reorder", fmt.Sprintf(`{"first":%q,"second":%q}`, first, second), nil)
	return response.Code, response.Body.String()
}

var swapCases = []struct {
	first, second string
	before, after []string
}{
	{"1a-one.md", "2a-two.md", []string{"1a-one.md=One", "2a-two.md=Two"}, []string{"1a-two.md=Two", "2a-one.md=One"}},
	{"1a-same.md", "2a-same.md", []string{"1a-same.md=One", "2a-same.md=Two"}, []string{"1a-same.md=Two", "2a-same.md=One"}},
}

func TestSourcePromptSwapRefused(t *testing.T) {
	refused := func(t *testing.T, e *engine, src *folderSource, code string) {
		t.Helper()
		status, body := swapRequest(e, "1a-one.md", "2a-two.md")
		if status != http.StatusConflict || !strings.Contains(body, `"`+code+`"`) {
			t.Errorf("reorder answered %d: %s", status, body)
		}
		if got := waitingIn(t, src.inbox); !slices.Equal(got, swapCases[0].before) {
			t.Errorf("inbox = %q", got)
		}
	}
	t.Run("a start has the inbox", func(t *testing.T) {
		e, src := swapFolder(t, true, "1a-one.md", "2a-two.md")
		lease, err := src.Begin(t.Context(), sourceStart{Token: "one", Instance: "another"})
		must(t, err)
		refused(t, e, src, "prompt_held")
		src.abandon(lease)
	})
	for _, name := range []string{"1a-one.md", "2a-two.md"} {
		t.Run(name+" is claimed", func(t *testing.T) {
			e, src := swapFolder(t, true, "1a-one.md", "2a-two.md")
			lease, err := src.Begin(t.Context(), sourceStart{Token: "one", Instance: "another"})
			must(t, err)
			_, entry, err := src.Read(t.Context(), sourceEntry{Name: name})
			must(t, err)
			_, err = src.claimCollected(t.Context(), lease, []sourceEntry{entry})
			must(t, err)
			src.abandon(lease)
			refused(t, e, src, "prompt_held")
		})
	}
}

func TestSourcePromptSwap(t *testing.T) {
	for _, test := range swapCases {
		t.Run(test.first, func(t *testing.T) {
			e, src := swapFolder(t, true, test.first, test.second)
			// Whoever looks, at any step, sees each prompt once at most, under one of
			// its own names, with its own files.
			steps, own := 0, append(slices.Clone(test.before), test.after...)
			swapStep = func(at string) {
				steps++
				for _, prompt := range waitingIn(t, src.inbox) {
					if !slices.Contains(own, prompt) {
						t.Errorf("%s: %q waits", at, prompt)
					}
				}
			}
			t.Cleanup(func() { swapStep = func(string) {} })
			if status, body := swapRequest(e, test.first, test.second); status != http.StatusOK || steps < 10 {
				t.Fatalf("reorder answered %d after %d steps: %s", status, steps, body)
			}
			if got, hidden := waitingIn(t, src.inbox), hiddenIn(t, src.inbox); !slices.Equal(got, test.after) || len(hidden) > 0 {
				t.Fatalf("inbox = %q, hidden %q", got, hidden)
			}
		})
	}
	t.Run("same number", func(t *testing.T) {
		e, src := swapFolder(t, true, "1a-one.md", "1b-two.md")
		if status, body := swapRequest(e, "1a-one.md", "1b-two.md"); status != http.StatusOK {
			t.Fatalf("reorder answered %d: %s", status, body)
		}
		if got := waitingIn(t, src.inbox); !slices.Equal(got, []string{"1a-one.md=One", "1b-two.md=Two"}) {
			t.Fatalf("inbox = %q", got)
		}
	})
}

type swapCrash struct{}

// crashAt runs do and stops the process after so many steps of a swap. crashed
// is false when it has fewer.
func crashAt(t *testing.T, step int, do func()) (crashed bool) {
	t.Helper()
	steps := 0
	saved := swapStep
	swapStep = func(string) {
		if steps++; steps == step {
			panic(swapCrash{})
		}
	}
	defer func() {
		swapStep = saved
		if stopped := recover(); stopped != nil {
			if _, crashed = stopped.(swapCrash); !crashed {
				panic(stopped)
			}
		}
	}()
	do()
	return false
}

// NightAgent goes away at any step of a swap, and again at any step of settling
// it. The next listing, or the next start, has both prompts with their files,
// both in the old order or both in the new one.
func TestSourcePromptSwapCrash(t *testing.T) {
	swap := func(t *testing.T, e *engine, src *folderSource, first, second string) {
		listed, err := src.List(t.Context())
		must(t, err)
		instance, err := sourceInstance(e.s)
		must(t, err)
		newFirst, newSecond := swapCases[0].after[1], swapCases[0].after[0]
		if first == swapCases[1].first {
			newFirst, newSecond = second+"=", first+"="
		}
		newFirst, _, _ = strings.Cut(newFirst, "=")
		newSecond, _, _ = strings.Cut(newSecond, "=")
		must(t, src.swapListed(t.Context(), instance, listed[0], listed[1], newFirst, newSecond))
	}
	for _, test := range swapCases {
		for _, byStart := range []bool{false, true} {
			crashes, orders := 0, map[string]bool{}
			for again := 0; again < 8; again++ { // 0: the settling is not cut off.
				for step := 1; ; step++ {
					e, src := swapFolder(t, byStart, test.first, test.second)
					if !crashAt(t, step, func() { swap(t, e, src, test.first, test.second) }) {
						break
					}
					crashes++
					instance, err := sourceInstance(e.s)
					must(t, err)
					waitingIn(t, src.inbox) // No prompt has the files of the other.
					// A start of another NightAgent does not touch it.
					hidden := hiddenIn(t, src.inbox)
					lease, err := src.Begin(t.Context(), sourceStart{Token: "theirs", Instance: "another"})
					must(t, err)
					if left := hiddenIn(t, src.inbox); byStart && !slices.Equal(hidden, slices.DeleteFunc(left, func(name string) bool { return name == ".nightagent-claim.lock" })) {
						t.Fatalf("step %d: another instance changed %q to %q", step, hidden, left)
					}
					src.abandon(lease)
					if again > 0 {
						crashAt(t, again, func() { must(t, src.settleSwaps(t.Context(), instance)) })
						waitingIn(t, src.inbox)
					}
					if byStart {
						lease, err = src.Begin(t.Context(), sourceStart{Token: "ours", Instance: instance})
						must(t, err)
						src.abandon(lease)
					}
					listed, err := src.List(t.Context())
					must(t, err)
					got, hidden := waitingIn(t, src.inbox), hiddenIn(t, src.inbox)
					if len(listed) != 2 || len(hidden) > 0 || !slices.Equal(got, test.before) && !slices.Equal(got, test.after) {
						t.Fatalf("%s, start %t, step %d, settling %d: inbox = %q, hidden %q", test.first, byStart, step, again, got, hidden)
					}
					orders[got[0]] = true
				}
			}
			if crashes < 80 || len(orders) != 2 {
				t.Errorf("%d crashes left the orders %v", crashes, orders)
			}
		}
	}
}

// A program that does not know the lock writes at any step. What it wrote is
// kept, and so are both prompts.
func TestSourcePromptSwapKeepsOthers(t *testing.T) {
	aside := 0
	for _, test := range swapCases {
		names := []string{test.first, test.second}
		for _, prompt := range test.after {
			if name, _, _ := strings.Cut(prompt, "="); !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		for _, name := range names {
			for step := 1; ; step++ {
				t.Run(fmt.Sprintf("%s, step %d", name, step), func(t *testing.T) {
					if !swapWithOther(t, test.first, test.second, names, name, step, &aside) {
						step = -1
					}
				})
				if step < 0 {
					break
				}
			}
		}
	}
	if aside == 0 {
		t.Error("no prompt ever had to wait for its name")
	}
}

// swapWithOther puts a new prompt under name after some step of a swap. It is
// false when the swap has fewer steps.
func swapWithOther(t *testing.T, first, second string, names []string, name string, step int, aside *int) bool {
	t.Helper()
	const theirs = "Theirs, a new text"
	e, src := swapFolder(t, false, first, second)
	steps, path, replaced := 0, filepath.Join(src.inbox, name), ""
	swapStep = func(string) {
		if steps++; steps != step {
			return
		}
		if exists(path) {
			replaced = fileText(t, path)
		}
		must(t, os.WriteFile(filepath.Join(src.inbox, ".theirs"), []byte(theirs), 0600))
		must(t, os.Rename(filepath.Join(src.inbox, ".theirs"), path))
	}
	defer func() { swapStep = func(string) {} }()
	status, body := swapRequest(e, first, second)
	if steps < step {
		return false
	}
	if status != http.StatusOK && status != http.StatusConflict {
		t.Errorf("reorder answered %d: %s", status, body)
	}
	if len(hiddenIn(t, src.inbox)) > 0 {
		*aside++
	}
	texts := map[string]bool{}
	look := func() {
		_, err := src.List(t.Context())
		must(t, err)
		for _, prompt := range names {
			if at := filepath.Join(src.inbox, prompt); exists(at) {
				texts[fileText(t, at)] = true
				if fileText(t, at) == theirs {
					must(t, os.Remove(at))
				}
			}
		}
	}
	look()
	if !texts[theirs] {
		t.Error("the new prompt is lost")
	}
	look() // Whatever waits aside comes back now that the name is free.
	for _, text := range []string{"One", "Two"} {
		if !texts[text] && text != replaced {
			t.Errorf("%q is lost, answer %d: %s", text, status, body)
		}
	}
	if hidden := hiddenIn(t, src.inbox); len(hidden) > 0 {
		t.Errorf("hidden %q", hidden)
	}
	return true
}

func TestSourcePromptSwapReplaced(t *testing.T) {
	e, src := swapFolder(t, false, "1a-one.md", "2a-two.md")
	done := false
	swapStep = func(at string) {
		if at == "plan" && !done {
			done = true
			write(t, filepath.Join(src.inbox, "2a-two.md"), "Another text")
		}
	}
	defer func() { swapStep = func(string) {} }()
	status, body := swapRequest(e, "1a-one.md", "2a-two.md")
	if status != http.StatusConflict || !strings.Contains(body, `"prompt_changed"`) {
		t.Fatalf("reorder answered %d: %s", status, body)
	}
	if fileText(t, filepath.Join(src.inbox, "1a-one.md")) != "One" || fileText(t, filepath.Join(src.inbox, "2a-two.md")) != "Another text" || len(hiddenIn(t, src.inbox)) > 0 {
		t.Fatal("the refused swap changed the inbox")
	}
}
