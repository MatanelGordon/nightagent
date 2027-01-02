package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// filled makes a folder with one file in it.
func filled(t *testing.T, path string) string {
	t.Helper()
	must(t, os.MkdirAll(path, 0700))
	write(t, filepath.Join(path, "rules.md"), "rules")
	return path
}

// elsewhereFilled is a folder with one file in it, apart from everything else.
func elsewhereFilled(t *testing.T) string {
	t.Helper()
	return filled(t, filepath.Join(resolvedFolder(t.TempDir()), "docs"))
}

// boxOf gives p a box in the projects folder, as a project that NightAgent made.
func boxOf(t *testing.T, s *settings, p *project) string {
	t.Helper()
	box := filepath.Join(resolvedFolder(folderPath(s, "projects")), p.ID)
	p.Managed, p.Path = true, filepath.Join(box, "work")
	must(t, os.MkdirAll(p.Path, 0700))
	return box
}

// contextCase sets the context of the project p and returns the folder that is
// given, or "".
type contextCase struct {
	set  func(t *testing.T, s *settings, p *project) string
	why  string // "" when the folder is given
	says string
}

var usableContexts = map[string]contextCase{
	"none": {set: func(*testing.T, *settings, *project) string { return "" }},
	"a full path": {set: func(t *testing.T, _ *settings, p *project) string {
		p.Context = elsewhereFilled(t)
		return p.Context
	}},
	"a full path that is a link": {set: func(t *testing.T, _ *settings, p *project) string {
		real := elsewhereFilled(t)
		p.Context = filepath.Join(t.TempDir(), "link")
		linkOrSkip(t, real, p.Context)
		return real
	}},
	"in the project": {set: func(t *testing.T, _ *settings, p *project) string {
		p.Context = "docs/agents"
		return filled(t, filepath.Join(p.Path, "docs", "agents"))
	}},
	"a link that stays in the project": {set: func(t *testing.T, _ *settings, p *project) string {
		real := filled(t, filepath.Join(p.Path, "docs"))
		linkOrSkip(t, real, filepath.Join(p.Path, "link"))
		p.Context = "link"
		return real
	}},
	"of a project that NightAgent made": {set: func(t *testing.T, s *settings, p *project) string {
		box := boxOf(t, s, p)
		p.Context = "managed"
		return filled(t, filepath.Join(box, "context"))
	}},
	"in the work folder of a project that NightAgent made": {set: func(t *testing.T, s *settings, p *project) string {
		boxOf(t, s, p)
		p.Context = "docs"
		return filled(t, filepath.Join(p.Path, "docs"))
	}},
	"a full path in its own box": {set: func(t *testing.T, s *settings, p *project) string {
		p.Context = filled(t, filepath.Join(boxOf(t, s, p), "notes"))
		return p.Context
	}},
}

func TestProjectContextGiven(t *testing.T) {
	for name, test := range usableContexts {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, nil)
			p := shopAt(projectFolderIn(t, s, "shop"))
			want := test.set(t, s, &p)
			if got, problem := projectContext(t.Context(), s, p); got != want || problem != nil {
				t.Errorf("the folder is %q, %+v, want %q", got, problem, want)
			}
		})
	}
}

// fullPath is a case whose context is the full path that path returns.
func fullPath(why, says string, path func(t *testing.T, s *settings) string) contextCase {
	return contextCase{why: why, says: says, set: func(t *testing.T, s *settings, p *project) string {
		p.Context = path(t, s)
		return ""
	}}
}

// own is a case whose context is one of NightAgent's own folders, or near one.
func own(path func(t *testing.T, s *settings) string) contextCase {
	return fullPath("own_folder", "NightAgent uses", path)
}

// linkIn is a case whose context is a link in the project.
func linkIn(to func(t *testing.T, s *settings, p *project) string) contextCase {
	return contextCase{why: "outside", says: "leads out of the project, to ", set: func(t *testing.T, s *settings, p *project) string {
		linkOrSkip(t, to(t, s, p), filepath.Join(p.Path, "link"))
		p.Context = "link"
		return ""
	}}
}

var refusedContexts = map[string]contextCase{
	"missing": fullPath("missing", " is missing", func(t *testing.T, _ *settings) string { return filepath.Join(t.TempDir(), "gone") }),
	"missing in the project": {why: "missing", says: "its context folder ", set: func(_ *testing.T, _ *settings, p *project) string {
		p.Context = "docs"
		return ""
	}},
	"missing in the box": {why: "missing", says: " is missing", set: func(t *testing.T, s *settings, p *project) string {
		boxOf(t, s, p)
		p.Context = "managed"
		return ""
	}},
	"managed, of a folder that NightAgent did not make": {why: "missing", says: "NightAgent did not make", set: func(t *testing.T, _ *settings, p *project) string {
		filled(t, filepath.Join(filepath.Dir(p.Path), "context"))
		p.Context = "managed"
		return ""
	}},
	"empty": fullPath("empty", " is empty", func(t *testing.T, _ *settings) string { return t.TempDir() }),
	"only hidden files": fullPath("empty", "begin with a dot", func(t *testing.T, _ *settings) string {
		folder := t.TempDir()
		write(t, filepath.Join(folder, ".hidden"), "hidden")
		return folder
	}),
	"a file": fullPath("not_folder", " is a file, not a folder", func(t *testing.T, _ *settings) string {
		return filepath.Join(elsewhereFilled(t), "rules.md")
	}),
	"closed": fullPath("denied", "may not open its context folder", func(t *testing.T, _ *settings) string {
		if os.Geteuid() == 0 {
			t.Skip("root opens every folder")
		}
		folder := elsewhereFilled(t)
		must(t, os.Chmod(folder, 0))
		t.Cleanup(func() { _ = os.Chmod(folder, 0700) })
		return folder
	}),
	"a brace in the path": fullPath("bad_path", "{prompt}", func(t *testing.T, _ *settings) string {
		return filled(t, filepath.Join(t.TempDir(), "{prompt}"))
	}),
	"a line break behind a link": fullPath("bad_path", `a\nb`, func(t *testing.T, _ *settings) string {
		link := filepath.Join(t.TempDir(), "link")
		linkOrSkip(t, filled(t, filepath.Join(t.TempDir(), "a\nb")), link)
		return link
	}),
	"the configuration folder":    own(func(_ *testing.T, s *settings) string { return configFolder(s) }),
	"in the configuration folder": own(func(t *testing.T, s *settings) string { return filled(t, filepath.Join(configFolder(s), "docs")) }),
	"around the configuration":    own(func(_ *testing.T, s *settings) string { return filepath.Dir(configFolder(s)) }),
	"the results": own(func(t *testing.T, s *settings) string {
		return filled(t, filepath.Join(folderPath(s, "results"), "a-run"))
	}),
	"the inbox":          own(func(t *testing.T, s *settings) string { return filled(t, folderPath(s, "inbox")) }),
	"the shared context": own(func(t *testing.T, s *settings) string { return filled(t, folderPath(s, "context")) }),
	"the folder of a key": own(func(t *testing.T, _ *settings) string {
		keys := elsewhereFilled(t)
		t.Setenv("NIGHTAGENT_SSH_IDENTITY", filepath.Join(keys, "key"))
		return keys
	}),
	"a link to the configuration": own(func(t *testing.T, s *settings) string {
		link := filepath.Join(t.TempDir(), "link")
		linkOrSkip(t, configFolder(s), link)
		return link
	}),
	"a link above, into the results": own(func(t *testing.T, s *settings) string {
		filled(t, filepath.Join(folderPath(s, "results"), "a-run"))
		link := filepath.Join(t.TempDir(), "link")
		linkOrSkip(t, folderPath(s, "results"), link)
		return filepath.Join(link, "a-run")
	}),
	"a box, of a project that NightAgent did not make": own(func(t *testing.T, s *settings) string {
		return filled(t, filepath.Join(folderPath(s, "projects"), "shop", "context"))
	}),
	"in a project around the results": {why: "own_folder", says: "NightAgent uses", set: func(t *testing.T, s *settings, p *project) string {
		p.Path, p.Context = resolvedFolder(configFolder(s)), "share/results"
		filled(t, filepath.Join(p.Path, p.Context))
		return ""
	}},
	"the box of another project": {why: "own_folder", says: "NightAgent uses", set: func(t *testing.T, s *settings, p *project) string {
		box := boxOf(t, s, p)
		p.Context = filled(t, filepath.Join(filepath.Dir(box), "other", "context"))
		return ""
	}},
	"its box, where the results are too": {why: "own_folder", says: "NightAgent uses", set: func(t *testing.T, s *settings, p *project) string {
		p.Context = filled(t, filepath.Join(boxOf(t, s, p), "context"))
		s.values["folders"]["results"] = s.values["folders"]["projects"]
		return ""
	}},
	"its box, a link to the configuration": {why: "own_folder", says: "NightAgent uses", set: func(t *testing.T, s *settings, p *project) string {
		p.Context = filepath.Join(boxOf(t, s, p), "link")
		linkOrSkip(t, configFolder(s), p.Context)
		return ""
	}},
	"its whole box": {why: "own_folder", says: "NightAgent uses", set: func(t *testing.T, s *settings, p *project) string {
		p.Context = boxOf(t, s, p)
		return ""
	}},
	"a box that is the whole projects folder": {why: "own_folder", says: "NightAgent uses", set: func(t *testing.T, s *settings, p *project) string {
		root := filepath.Dir(boxOf(t, s, p))
		p.Path, p.Context = filepath.Join(root, "shop"), filled(t, filepath.Join(root, "other", "context"))
		return ""
	}},
	"managed, a link out of the box": {why: "outside", says: "leads out of ", set: func(t *testing.T, s *settings, p *project) string {
		linkOrSkip(t, elsewhereFilled(t), filepath.Join(boxOf(t, s, p), "context"))
		p.Context = "managed"
		return ""
	}},
	"a link out of the project": linkIn(func(t *testing.T, _ *settings, _ *project) string { return elsewhereFilled(t) }),
	"a link to a folder with the same beginning": linkIn(func(t *testing.T, _ *settings, p *project) string {
		return filled(t, p.Path+"-2")
	}),
	"a link in the project to the configuration": linkIn(func(_ *testing.T, s *settings, _ *project) string { return configFolder(s) }),
	"dots out of the project": {why: "outside", says: "leads out of the project, to ", set: func(t *testing.T, _ *settings, p *project) string {
		filled(t, filepath.Join(filepath.Dir(p.Path), "docs"))
		p.Context = "../docs"
		return ""
	}},
	"dots to a folder that is not there": {why: "outside", says: "leads out of the project, to ", set: func(_ *testing.T, _ *settings, p *project) string {
		p.Context = "docs/../../gone"
		return ""
	}},
	"a project without a full path": {why: "moved", says: "no full path", set: func(_ *testing.T, _ *settings, p *project) string {
		p.Path, p.Context = "docs", "."
		return ""
	}},
}

func TestProjectContextRefused(t *testing.T) {
	for name, test := range refusedContexts {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, nil)
			p := shopAt(projectFolderIn(t, s, "shop"))
			test.set(t, s, &p)
			got, problem := projectContext(t.Context(), s, p)
			if got != "" || problem == nil {
				t.Fatalf("the folder %q is given, %+v", got, problem)
			}
			if problem.why != test.why || !strings.Contains(problem.text, test.says) || problem.path == "" {
				t.Errorf("the problem is %+v, want %s with %q", problem, test.why, test.says)
			}
		})
	}
}

// blockedContextLook holds every look at the context folder of a project until
// the test ends or answers it, as blockedProjectLook does.
func blockedContextLook(t *testing.T) (asked <-chan struct{}, answers func()) {
	t.Helper()
	begun, release := make(chan struct{}, 64), make(chan struct{})
	before, open := projectContextLook, true
	answers = func() {
		if open {
			open = false
			close(release)
		}
	}
	projectContextLook = func(s *settings, p project) (string, *projectProblem) {
		begun <- struct{}{}
		<-release
		return checkedProjectContext(s, p)
	}
	t.Cleanup(func() { answers(); projectContextLook = before })
	return begun, answers
}

// A share that does not answer is waited for once, and is used again when it
// answers.
func TestProjectContextSilent(t *testing.T) {
	s := quietSettings(t, nil)
	p := shopAt(projectFolderIn(t, s, "shop"))
	p.Context = elsewhereFilled(t)
	shortProjectLook(t, 20*time.Millisecond)
	asked, answers := blockedContextLook(t)
	for range 3 {
		got, problem := projectContext(t.Context(), s, p)
		if got != "" || problem == nil || problem.why != "no_answer" || problem.path != p.Context || !strings.Contains(problem.text, "did not answer within 40ms") {
			t.Fatalf("a folder that does not answer: %q, %+v", got, problem)
		}
	}
	if len(asked) != 1 {
		t.Errorf("%d looks at a folder that does not answer, want 1", len(asked))
	}
	answers()
	shortProjectLook(t, 30*time.Second)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		got, problem := projectContext(t.Context(), s, p)
		if got == p.Context && problem == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the folder after it answered: %q, %+v", got, problem)
		}
	}
}

// A canceled attempt does not wait for the folder, starts no harness and says
// nothing about the project.
func TestProjectContextCanceled(t *testing.T) {
	p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
	shop := shopAt(p.folder)
	shop.Context = elsewhereFilled(t)
	p.setProjects(shop)
	shortProjectLook(t, 30*time.Second)
	asked, _ := blockedContextLook(t)
	got := captureEvents(t)
	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-asked; cancel() }()
	o := inTime(t, func() outcome { return p.attempt(ctx) })
	if o.err != context.Canceled || o.final || o.started || len(workedIn(t)) != 0 {
		t.Errorf("the attempt: final %t, started %t, %v, worked in %v", o.final, o.started, o.err, workedIn(t))
	}
	if found := got.named("prompt.context_unavailable"); len(found) != 0 || len(contextLines(t, p)) != 0 {
		t.Errorf("events %+v, lines %q", found, contextLines(t, p))
	}
}

func TestProjectContextOfMadeFolder(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	made := addedProject(t, send(e, "POST", "/api/projects", emptyBody("shop", "Shop", map[string]any{"context": "managed"}), nil), 201)
	p := savedProject(t, s, made.ID)
	if got, problem := projectContext(t.Context(), s, p); got != "" || problem == nil || problem.why != "empty" {
		t.Errorf("a new box gives %q, %+v, want nothing because it is empty", got, problem)
	}
	want := filled(t, filepath.Join(filepath.Dir(p.Path), "context"))
	if got, problem := projectContext(t.Context(), s, p); got != want || problem != nil {
		t.Errorf("the folder is %q, %+v, want %q", got, problem, want)
	}
}
