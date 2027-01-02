package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	badProject        = "project must be the ID of a project, such as web-shop, or empty"
	badProjectWorkdir = "workdir must be a folder inside the project"
)

// projectIDs are the values of project: and what each one means. bad stands
// for the issue.
func TestProjectFrontMatterValues(t *testing.T) {
	const bad = "\x00"
	for front, want := range map[string]string{
		"model: m":                           "",
		"project:":                           "",
		"project: null":                      "",
		"project: ~":                         "",
		`project: ""`:                        "",
		"model: &none\nproject: *none":       "",
		"project: shop":                      "shop",
		"project: web-shop-2":                "web-shop-2",
		`project: "null"`:                    "null",
		"project: !!str null":                "null",
		"project: !!null shop":               "shop",
		"project: true":                      "true",
		"model: &id shop\nproject: *id":      "shop",
		"project: 5":                         bad,
		"project: 2026-01-02":                bad,
		"project: none":                      bad,
		"project: new":                       bad,
		"project: con":                       bad,
		"project: Shop":                      bad,
		`project: " "`:                       bad,
		"project: ../shop":                   bad,
		"project: /srv/shop":                 bad,
		"project: [shop]":                    bad,
		"project: {id: shop}":                bad,
		"project: []":                        bad,
		"extra_args: &l [shop]\nproject: *l": bad,
		"project: abcdefghijklmnopqrstuvwxyz-123456": bad, // 33 characters
		"project: [shop]\noutput_dir: /srv/reports":  bad,
	} {
		_, options, issue := parseMarkdown([]byte(promptWith(front, "Work")))
		id, err := options.projectID()
		if want == bad {
			if issue != badProject || err == nil || id != "" {
				t.Errorf("%s: issue %q, ID %q, %v", front, issue, id, err)
			}
			continue
		}
		if issue != "" || err != nil || id != want {
			t.Errorf("%s: issue %q, ID %q, %v, want the ID %q", front, issue, id, err, want)
		}
	}
}

// Front matter that is not read would lose its project, so the prompt is
// refused. A text without a project stays a prompt, with the same words.
func TestProjectFrontMatterHidden(t *testing.T) {
	const block = "---\nproject: shop\n---\nFix the cart"
	for name, raw := range map[string]string{
		"a byte order mark":               "\ufeff" + block,
		"a byte order mark and CRLF":      "\ufeff" + strings.ReplaceAll(block, "\n", "\r\n"),
		"a space behind the dashes":       "--- " + block[3:],
		"a space before the dashes":       " " + block,
		"an empty line before the dashes": "\n" + block,
		"behind other front matter":       "---\ntimeout: 1h\n---\n\ufeff" + block,
		"a second block":                  "---\ntimeout: 1h\n---\n" + block,
		"an indented block":               "  ---\n  project: shop\n  ---\n  Fix the cart",
		"an indented key":                 "\ufeff---\n  project: shop\n---\nFix the cart",
		"behind a comment and a key":      "\n---\n# the shop\nmodel: m\n\nproject: shop\n---\nFix the cart",
		"a second document":               "---\ntimeout: 1h\n--- \nproject: shop\n---\nFix the cart",
		"a second document after dots":    "---\ntimeout: 1h\n...\nproject: shop\n---\nFix the cart",
		"a space behind the first end":    "---\ntimeout: 1h\n--- \n" + block,
		"no end":                          "\ufeff---\nproject: shop\nFix the cart",
		"behind another key":              "--- \nmodel: m\n\"project\" : shop\n---\nFix the cart",
	} {
		if _, _, issue := parseMarkdown([]byte(raw)); !strings.HasPrefix(issue, "project is not read: ") {
			t.Errorf("%s: issue %q", name, issue)
		}
	}
	read := "---\nproject: shop\n---\n" + block
	if _, options, issue := parseMarkdown([]byte(read)); issue != "" || !options.hasProject() {
		t.Errorf("a project that is read, before a text that looks like one: issue %q", issue)
	}
	for name, text := range map[string]string{
		"rules":  "---\nWrite a file with these lines:\n\nproject: demo\n\n---\nThen check it.",
		"a diff": "Apply this:\n--- a/file\n+++ b/file\nproject: demo",
	} {
		if body, _, issue := parseMarkdown([]byte(promptWith("timeout: 1h", text))); issue != "" || body != text {
			t.Errorf("%s behind front matter: issue %q, body %q", name, issue, body)
		}
	}
	for name, raw := range map[string]string{
		"a byte order mark without a project": "\ufeff---\nmodel: m\n---\nWork",
		"a rule in the text":                  "\n---\nWork on it\n---\nproject: the shop",
		"the word in the text":                "project: shop\nWork",
		"a rule without an end":               "\n---\nWrite a file with these lines:\n\nproject: demo\nregion: eu\n",
		"two rules":                           "\n---\nWrite a file with these lines:\n\nproject: demo\nregion: eu\n\n---\nThen check it.\n",
		"a key behind the block":              "\n---\nmodel: m\n---\nproject: the shop",
		"a longer rule":                       "\n-----\nproject: shop",
	} {
		if body, options, issue := parseMarkdown([]byte(raw)); issue != "" || body != raw || options.hasProject() {
			t.Errorf("%s: issue %q, body %q", name, issue, body)
		}
	}
}

func TestProjectFrontMatterWorkdir(t *testing.T) {
	for workdir, allowed := range map[string]bool{
		"packages/cart": true, ".": true, "packages/../docs": true, "..cache": true,
		"/srv/shop/packages": false, "..": false, "../other": false, "packages/../../other": false,
	} {
		_, _, issue := parseMarkdown([]byte(promptWith("project: shop\nworkdir: "+workdir, "Work")))
		if allowed && issue != "" || !allowed && issue != badProjectWorkdir {
			t.Errorf("workdir %s in a project: issue %q", workdir, issue)
		}
		for _, front := range []string{"", "project:\n"} {
			if _, _, issue = parseMarkdown([]byte(promptWith(front+"workdir: "+workdir, "Work"))); issue != "" {
				t.Errorf("workdir %s without a project: issue %q", workdir, issue)
			}
		}
	}
}

// Every row of the front matter, through an attempt whose harness says where
// it was started.
func TestProjectFrontMatter(t *testing.T) {
	p := newPlaceRun(t, "Work", nil)
	home, other := resolvedFolder(filepath.Dir(p.s.file)), resolvedFolder(t.TempDir())
	cart := filepath.Join(p.folder, "packages", "cart")
	must(t, os.MkdirAll(cart, 0700))
	must(t, os.MkdirAll(filepath.Join(home, "relative"), 0700))
	linkOrSkip(t, cart, filepath.Join(p.folder, "stays"))
	linkOrSkip(t, other, filepath.Join(p.folder, "leaves"))
	for name, test := range map[string]struct{ front, want string }{
		"neither key":                      {"", home},
		"an absolute workdir only":         {"workdir: " + other, other},
		"a relative workdir only":          {"workdir: relative", filepath.Join(home, "relative")},
		"a project only":                   {"project: shop", p.folder},
		"an alias":                         {"model: &id shop\nproject: *id", p.folder},
		"a project and a workdir":          {"project: shop\nworkdir: packages/cart", cart},
		"a workdir that is a link inside":  {"project: shop\nworkdir: stays", cart},
		"the folder itself as the workdir": {"project: shop\nworkdir: .", p.folder},
		"an empty project":                 {"project:", home},
		"null":                             {"project: null", home},
		"a tilde":                          {"project: ~", home},
		"an empty text":                    {`project: ""`, home},
		"an empty project and a workdir":   {"project:\nworkdir: " + other, other},
		"repo is ignored":                  {"repo: " + other, home},
		"repo beside a project":            {"repo: " + other + "\nproject: shop", p.folder},
		"output_dir beside a project":      {"project: shop\noutput_dir: " + other, p.folder},
	} {
		t.Run(name, func(t *testing.T) {
			p.prompt(t, promptWith(test.front, "Work"))
			before := len(workedIn(t))
			if given := harnessGiven(t, p.attempt(t.Context())); given != "Work" {
				t.Errorf("the harness was given %q", given)
			}
			if got := workedIn(t)[before:]; !reflect.DeepEqual(got, []string{test.want}) {
				t.Errorf("the harness worked in %v, want %s", got, test.want)
			}
		})
	}
	for name, test := range map[string]struct{ front, want string }{
		"a list":                    {"project: [shop]", badProject},
		"a map":                     {"project: {id: shop}", badProject},
		"a bad ID":                  {"project: Web shop", badProject},
		"none":                      {"project: none", badProject},
		"an absolute workdir":       {"project: shop\nworkdir: " + cart, badProjectWorkdir},
		"a workdir with dots":       {"project: shop\nworkdir: ../other", badProjectWorkdir},
		"a workdir that leaves":     {"project: shop\nworkdir: leaves", "its workdir " + filepath.Join(p.folder, "leaves") + " leads out of the project"},
		"a quoted null is an ID":    {`project: "null"`, "its project null cannot be used: there is no project with this ID"},
		"a key that is not known":   {"project: shop\nprojects: shop", "not found"},
		"a project that is not one": {"project: other", "its project other cannot be used"},
	} {
		t.Run(name, func(t *testing.T) {
			p.prompt(t, promptWith(test.front, "Work"))
			before := len(workedIn(t))
			o := p.attempt(t.Context())
			if o.err == nil || !o.final || o.started || !strings.Contains(o.err.Error(), test.want) {
				t.Errorf("the attempt: final %t, started %t, %v, want %q", o.final, o.started, o.err, test.want)
			}
			if got := workedIn(t)[before:]; len(got) != 0 {
				t.Errorf("the harness worked in %v", got)
			}
		})
	}
}

// The options of a step come from run.json, which has no project there, so that
// an old queue and an old run keep their bytes. The archived prompt says which
// project it is, and not the pin of the step.
func TestProjectFrontMatterAfterRestart(t *testing.T) {
	p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
	if state := savedStep(t, p.s, p.j); !strings.Contains(state, `"options": {},`) {
		t.Errorf("the options in run.json name the project: %s", state)
	}
	locked(p.e, p.j.run, func(r *run) { r.Steps[0].Project = &stepProject{ID: "other"} })
	p.in.options = overrides{}
	harnessGiven(t, p.attempt(t.Context()))
	if got := workedIn(t); !reflect.DeepEqual(got, []string{p.folder}) {
		t.Errorf("the harness worked in %v, want %s", got, p.folder)
	}
}

// repo is still only warned about, and the advice names the key that took its place.
func TestProjectRepoAdvice(t *testing.T) {
	_, options, issue := parseMarkdown([]byte(promptWith("repo: /srv/shop", "Work")))
	found := removedInPrompt(prompt{Name: "1a-work.md", Options: options})
	if issue != "" || len(found) != 1 {
		t.Fatalf("issue %q, removed %+v", issue, found)
	}
	if got, want := removedAdvice(found[0]), "remove it from the front matter of 1a-work.md, and use project to choose a folder"; got != want {
		t.Errorf("advice %q, want %q", got, want)
	}
}
