package main

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Folders that cannot be used, and what a brief still has then.

// fullBrief is a shop with something in each part of its brief.
func fullBrief(t *testing.T, change func(*settings, *project)) briefShop {
	t.Helper()
	b := newBriefShop(t, change)
	b.put(t, "docs/rules.md", "the-rules")
	b.put(t, "README.md", "the-readme")
	finishedHistoryRun(t, b.e, time.Now().Add(-time.Hour), "manual", inProject(b.s, "1a-a.md", "shop"))
	answersFileOf(t, b.s, "shop", answerLine("q")+"\n")
	return b
}

// wantRest checks the parts that need no folder.
func wantRest(t *testing.T, brief projectBrief) {
	t.Helper()
	if brief.Description != "Sells shoes." || len(brief.Recent) != 1 || brief.Recent[0].Title != "Text of 1a-a.md" || len(brief.Answers) != 1 {
		t.Errorf("the other parts are %+v", brief)
	}
}

func wantScope(t *testing.T, brief projectBrief) {
	t.Helper()
	if scope := brief.Scope; !scope.Readable || scope.Problem != "" || scope.Readme != "the-readme" || !slices.Equal(scope.Entries, []string{"README.md", "docs/"}) {
		t.Errorf("the scope is %+v", scope)
	}
}

func wantNoScope(t *testing.T, brief projectBrief, body, why string) {
	t.Helper()
	if scope := brief.Scope; scope.Readable || scope.Problem != why || scope.Readme != "" || !strings.Contains(body, `"entries":[]`) {
		t.Errorf("the scope is %+v, want the problem %q", scope, why)
	}
}

func wantNoContext(t *testing.T, brief projectBrief, body, why string) {
	t.Helper()
	if brief.Context.Problem != why || brief.Context.LeftOut != 0 || !strings.Contains(body, `"files":[]`) {
		t.Errorf("the context is %+v, want the problem %q", brief.Context, why)
	}
}

// quickRead is read, which must end within a few times the limit of a look.
func (b briefShop) quickRead(t *testing.T) (projectBrief, string) {
	t.Helper()
	started := time.Now()
	brief, body := b.read(t)
	if took := time.Since(started); took > 20*folderCheckTime {
		t.Errorf("the brief took %s", took)
	}
	return brief, body
}

// heldGate holds the reading of a checked folder until the test ends.
func heldGate(t *testing.T, key string) {
	t.Helper()
	release, blocked, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		_ = projectBriefLooks.answer(context.Background(), key, func() error { close(blocked); <-release; return nil })
	}()
	<-blocked
	t.Cleanup(func() { close(release); <-ended })
}

func TestProjectBriefSilent(t *testing.T) {
	const limit = 250 * time.Millisecond
	t.Run("the folder of the project", func(t *testing.T) {
		b := fullBrief(t, func(_ *settings, p *project) { p.Context = elsewhereFilled(t) })
		shortProjectLook(t, limit)
		blockedProjectLook(t)
		brief, body := b.quickRead(t)
		wantNoScope(t, brief, body, "no_answer")
		wantContext(t, brief, 0, "rules.md")
		wantRest(t, brief)
	})
	t.Run("the context folder", func(t *testing.T) {
		b := fullBrief(t, nil)
		shortProjectLook(t, limit)
		blockedContextLook(t)
		brief, body := b.quickRead(t)
		wantNoContext(t, brief, body, "no_answer")
		wantScope(t, brief)
		wantRest(t, brief)
	})
	t.Run("after the check", func(t *testing.T) {
		b := fullBrief(t, nil)
		shortProjectLook(t, limit)
		heldGate(t, "scope "+b.folder)
		brief, body := b.quickRead(t)
		wantNoScope(t, brief, body, "no_answer")
		wantContext(t, brief, 0, "rules.md")
		heldGate(t, "context "+b.context)
		brief, body = b.quickRead(t)
		wantNoContext(t, brief, body, "no_answer")
		wantRest(t, brief)
	})
	t.Run("the links of a context with a full path", func(t *testing.T) {
		context := elsewhereFilled(t)
		b := fullBrief(t, func(_ *settings, p *project) { p.Context = context })
		shortProjectLook(t, limit)
		heldGate(t, "home "+context)
		brief, body := b.quickRead(t)
		wantNoContext(t, brief, body, "no_answer")
		wantScope(t, brief)
		wantRest(t, brief)
	})
	t.Run("a client that went away gets no answer", func(t *testing.T) {
		b := fullBrief(t, nil)
		shortProjectLook(t, 30*time.Second)
		asked, _ := blockedProjectLook(t)
		ctx, cancel := context.WithCancel(t.Context())
		go func() { <-asked; cancel() }()
		response := send(b.e, "GET", "/api/projects/shop/brief", "", func(r *http.Request) { *r = *r.WithContext(ctx) })
		if response.Body.Len() != 0 {
			t.Errorf("the answer is %s", response.Body)
		}
	})
}

// swappedFor moves the folder away and puts a link to another one in its place.
func swappedFor(t *testing.T, folder, target string) {
	t.Helper()
	must(t, os.Rename(folder, folder+"-away"))
	linkOrSkip(t, target, folder)
}

func TestProjectBriefSwapped(t *testing.T) {
	t.Run("the folder of the project", func(t *testing.T) {
		b := fullBrief(t, func(_ *settings, p *project) { p.Context = elsewhereFilled(t) })
		target, before := elsewhereFilled(t), projectLook
		t.Cleanup(func() { projectLook = before })
		projectLook = func(s *settings, p project, workdir string) (projectPlace, *projectProblem) {
			place, problem := before(s, p, workdir)
			swappedFor(t, b.folder, target)
			return place, problem
		}
		brief, body := b.read(t)
		wantNoScope(t, brief, body, "moved")
		wantContext(t, brief, 0, "rules.md")
	})
	t.Run("the context folder", func(t *testing.T) {
		b := fullBrief(t, nil)
		target, before := elsewhereFilled(t), projectContextLook
		t.Cleanup(func() { projectContextLook = before })
		projectContextLook = func(s *settings, p project) (string, *projectProblem) {
			folder, problem := before(s, p)
			swappedFor(t, b.context, target)
			return folder, problem
		}
		brief, body := b.read(t)
		wantNoContext(t, brief, body, "moved")
	})
}

// A context that has its place by the folder of the project is not read when that
// is another folder now, although it leads to a good folder there.
func TestProjectBriefOtherFolder(t *testing.T) {
	t.Run("a link before the request", func(t *testing.T) {
		b := fullBrief(t, nil)
		target := resolvedFolder(t.TempDir())
		write(t, filepath.Join(filled(t, filepath.Join(target, "docs")), "rules.md"), "never-this-text")
		swappedFor(t, b.folder, target)
		brief, body := b.read(t)
		wantNoScope(t, brief, body, "moved")
		wantNoContext(t, brief, body, "moved")
		wantOut(t, body, "never-this-text")
	})
	t.Run("a link after the check of the project", func(t *testing.T) {
		b := fullBrief(t, nil)
		target, before := resolvedFolder(t.TempDir()), projectLook
		write(t, filepath.Join(filled(t, filepath.Join(target, "docs")), "rules.md"), "never-this-text")
		t.Cleanup(func() { projectLook = before })
		projectLook = func(s *settings, p project, workdir string) (projectPlace, *projectProblem) {
			place, problem := before(s, p, workdir)
			swappedFor(t, b.folder, target)
			return place, problem
		}
		brief, body := b.read(t)
		wantNoContext(t, brief, body, "moved")
		wantOut(t, body, "never-this-text")
	})
	t.Run("a full path, and a link before the request", func(t *testing.T) {
		b := fullBrief(t, func(_ *settings, p *project) { p.Context = filepath.Join(p.Path, "docs") })
		brief, _ := b.read(t)
		wantContext(t, brief, 0, "rules.md")
		target := resolvedFolder(t.TempDir())
		write(t, filepath.Join(filled(t, filepath.Join(target, "docs")), "rules.md"), "never-this-text")
		swappedFor(t, b.folder, target)
		brief, body := b.read(t)
		wantNoContext(t, brief, body, "moved")
		wantOut(t, body, "never-this-text")
	})
	for name, alias := range map[string]bool{"a full path that leads out": false, "a full path through a link above that leads out": true} {
		t.Run(name, func(t *testing.T) {
			b := fullBrief(t, func(_ *settings, p *project) {
				above := p.Path
				if alias {
					above = filepath.Join(t.TempDir(), "alias")
					linkOrSkip(t, p.Path, above)
				}
				p.Context = filepath.Join(above, "docs")
			})
			brief, _ := b.read(t)
			wantContext(t, brief, 0, "rules.md")
			target := elsewhereFilled(t)
			write(t, filepath.Join(target, "rules.md"), "never-this-text")
			swappedFor(t, b.context, target)
			brief, body := b.read(t)
			wantNoContext(t, brief, body, "moved")
			wantOut(t, body, "never-this-text")
		})
	}
	for name, links := range map[string]int{"one link above": 1, "two links above": 2} {
		t.Run("a full path through "+name+", and the project is a link", func(t *testing.T) {
			b := fullBrief(t, func(_ *settings, p *project) {
				above := p.Path
				for range links {
					link := filepath.Join(t.TempDir(), "alias")
					linkOrSkip(t, above, link)
					above = link
				}
				p.Context = filepath.Join(above, "docs")
			})
			target := resolvedFolder(t.TempDir())
			write(t, filepath.Join(filled(t, filepath.Join(target, "docs")), "rules.md"), "never-this-text")
			swappedFor(t, b.folder, target)
			brief, body := b.read(t)
			wantNoContext(t, brief, body, "moved")
			wantOut(t, body, "never-this-text")
		})
	}
	t.Run("a box that NightAgent did not make", func(t *testing.T) {
		b := fullBrief(t, func(s *settings, p *project) {
			p.Context = managedContext
			write(t, filepath.Join(filled(t, filepath.Join(boxOf(t, s, p), "context")), "rules.md"), "never-this-text")
		})
		brief, body := b.read(t)
		wantNoScope(t, brief, body, "replaced")
		wantNoContext(t, brief, body, "replaced")
		wantOut(t, body, "never-this-text")
	})
	t.Run("a project that NightAgent made", func(t *testing.T) {
		s := quietSettings(t, nil)
		b := briefShop{s: s, e: idleEngine(t, s)}
		addEmptyProject(t, b.e, "shop")
		p := savedProject(t, s, "shop")
		write(t, filepath.Join(filepath.Dir(p.Path), "context", "rules.md"), "the-rules")
		p.Context = managedContext
		b.e.mu.Lock()
		b.e.projects.Projects = []project{p}
		b.e.mu.Unlock()
		brief, _ := b.read(t)
		wantContext(t, brief, 0, "rules.md")
		context := filepath.Join(filepath.Dir(p.Path), "context")
		must(t, os.Rename(context, context+"-away"))
		brief, body := b.read(t)
		wantNoContext(t, brief, body, "missing")
		linkOrSkip(t, elsewhereFilled(t), context)
		brief, body = b.read(t)
		wantNoContext(t, brief, body, "outside")
		must(t, os.Remove(context))
		linkOrSkip(t, folderPath(s, "results"), context)
		p.Context = context // a full path into the box
		b.e.mu.Lock()
		b.e.projects.Projects = []project{p}
		b.e.mu.Unlock()
		brief, body = b.read(t)
		wantNoContext(t, brief, body, "own_folder")
	})
}

// A folder above the checked one can become a link too, and then the path leads
// to another folder that is no link itself.
func TestProjectBriefSwappedAbove(t *testing.T) {
	above := filepath.Join(resolvedFolder(t.TempDir()), "above")
	b := fullBrief(t, func(_ *settings, p *project) { p.Context = filled(t, filepath.Join(above, "docs")) })
	target := resolvedFolder(t.TempDir())
	write(t, filepath.Join(filled(t, filepath.Join(target, "docs")), "rules.md"), "never-this-text")
	before := projectContextLook
	t.Cleanup(func() { projectContextLook = before })
	projectContextLook = func(s *settings, p project) (string, *projectProblem) {
		folder, problem := before(s, p)
		swappedFor(t, above, target)
		return folder, problem
	}
	brief, body := b.read(t)
	wantNoContext(t, brief, body, "moved")
	wantOut(t, body, "never-this-text")
}

func TestProjectBriefUnusable(t *testing.T) {
	throughWrapper := func(s *settings, _ *project) {
		s.values["harness"]["command"] = []string{"nightagent-ssh", "-p", "{prompt}"}
	}
	for why, change := range map[string]func(*settings, *project){
		"removed":   func(_ *settings, p *project) { p.State = projectStateRemoved },
		"trashed":   func(_ *settings, p *project) { p.State = projectStateTrashed },
		"not_ready": func(_ *settings, p *project) { p.State = projectFailed },
		"machine":   func(_ *settings, p *project) { p.Machine = "big-box" },
		"ssh":       throughWrapper,
	} {
		t.Run(why, func(t *testing.T) {
			b := fullBrief(t, change)
			looked := false
			place, context := projectLook, projectContextLook
			t.Cleanup(func() { projectLook, projectContextLook = place, context })
			projectLook = func(s *settings, p project, workdir string) (projectPlace, *projectProblem) {
				looked = true
				return place(s, p, workdir)
			}
			projectContextLook = func(s *settings, p project) (string, *projectProblem) { looked = true; return context(s, p) }
			brief, body := b.read(t)
			wantNoScope(t, brief, body, why)
			wantNoContext(t, brief, body, why)
			wantRest(t, brief)
			wantOut(t, body, "the-rules", "the-readme", b.folder)
			if looked {
				t.Error("a folder was looked at")
			}
		})
	}
	t.Run("removed, without a context", func(t *testing.T) {
		b := fullBrief(t, func(_ *settings, p *project) { p.State, p.Context = projectStateRemoved, "" })
		brief, body := b.read(t)
		wantNoScope(t, brief, body, "removed")
		wantNoContext(t, brief, body, "")
	})
	t.Run("a folder that is missing", func(t *testing.T) {
		b := fullBrief(t, nil)
		must(t, os.RemoveAll(b.folder))
		brief, body := b.read(t)
		wantNoScope(t, brief, body, "missing")
		wantNoContext(t, brief, body, "missing")
		wantRest(t, brief)
		wantOut(t, body, b.folder)
	})
	t.Run("removed over the API", func(t *testing.T) {
		b := fullBrief(t, nil)
		if response := deleteProject(t, b.e, "shop", "{}"); response.Code != 200 {
			t.Fatalf("remove: %d %s", response.Code, response.Body)
		}
		brief, body := b.read(t)
		wantNoScope(t, brief, body, "removed")
		wantRest(t, brief)
	})
}

// treeOf lists every name below the folder with its mode, size and time.
func treeOf(t *testing.T, folder string) []string {
	t.Helper()
	var tree []string
	must(t, filepath.Walk(folder, func(path string, info os.FileInfo, err error) error {
		if err == nil {
			tree = append(tree, path+" "+info.Mode().String()+" "+info.ModTime().String())
		}
		return err
	}))
	return tree
}

// A brief needs no git program, reads nothing of .git and changes nothing.
func TestProjectBriefWithoutGit(t *testing.T) {
	b := fullBrief(t, nil)
	b.put(t, ".git/HEAD", "ref: refs/heads/never-this-branch")
	b.put(t, "docs/.git/HEAD", "ref: refs/heads/never-this-branch")
	t.Setenv("PATH", t.TempDir())
	if _, err := exec.LookPath("git"); err == nil {
		t.Fatal("there is a git program")
	}
	before := treeOf(t, b.folder)
	brief, body := b.read(t)
	wantScope(t, brief)
	wantContext(t, brief, 0, "rules.md")
	wantOut(t, body, ".git", "never-this-branch")
	if after := treeOf(t, b.folder); !slices.Equal(before, after) {
		t.Errorf("the folder was %q and is %q", before, after)
	}
}
