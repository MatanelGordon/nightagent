package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// What may not get into a brief, because a model reads it.

const briefTestSecret = "brief-env-secret-4711"

// briefTestToken has the form of a GitHub token. It is put together here, so
// that no file has one.
var briefTestToken = "ghp_" + strings.Repeat("Brief0Test", 3)

// briefKeyBlock is a made-up private key with this line in it.
func briefKeyBlock(line string) string {
	marker := func(word string) string { return "-----" + word + " OPENSSH PRIVATE" + " KEY-----\n" }
	return marker("BEGIN") + line + "\n" + marker("END")
}

// wantOut fails when the answer has one of the texts.
func wantOut(t *testing.T, body string, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if strings.Contains(body, text) {
			t.Errorf("%q is in the brief: %.2000s", text, body)
		}
	}
}

func TestProjectBriefSecrets(t *testing.T) {
	t.Run("everywhere at once", func(t *testing.T) {
		t.Setenv("BRIEF_TEST_TOKEN", briefTestSecret)
		both := briefTestSecret + " " + briefTestToken
		b := newBriefShop(t, func(_ *settings, p *project) { p.Name, p.Description = "Shop "+both, "Sells "+both })
		b.put(t, "docs/rules "+both+".md", "Use "+both)
		b.put(t, "docs/"+both+"/deep.md", "deep")
		b.put(t, "top "+both, "x")
		must(t, os.Mkdir(filepath.Join(b.folder, "folder "+both), 0700))
		b.put(t, "README.md", "Read "+both)
		at := time.Date(2026, 12, 18, 5, 0, 0, 0, time.UTC)
		finishedHistoryRun(t, b.e, at, "manual", historyInboxPrompt(b.s, "1a-"+briefTestSecret+".md", promptWith("project: shop", "# Title "+both)))
		answersFileOf(t, b.s, "shop", strings.ReplaceAll(answerLine("Is it "+both), "yes", "It is "+both)+"\n")
		brief, body := b.read(t)
		wantOut(t, body, briefTestSecret, briefTestToken)
		// Each part is there, with only its secret hidden.
		const both2 = hidden + " " + hidden
		for what, got := range map[string][2]string{
			"name":        {brief.Project.Name, "Shop " + both2},
			"description": {brief.Description, "Sells " + both2},
			"path":        {brief.Context.Files[0].Path, "rules " + both2 + ".md"},
			"text":        {brief.Context.Files[0].Text, "Use " + both2},
			"deep path":   {brief.Context.Files[1].Path, both2 + "/deep.md"},
			"folder":      {brief.Scope.Entries[2], "folder " + both2 + "/"},
			"entry":       {brief.Scope.Entries[3], "top " + both2},
			"README":      {brief.Scope.Readme, "Read " + both2},
			"title":       {brief.Recent[0].Title, "Title " + both2},
			"step":        {brief.Recent[0].Step, "1a-" + hidden + ".md"},
			"question":    {brief.Answers[0].Question, "Is it " + both2},
			"answer":      {brief.Answers[0].Answer, "It is " + both2},
		} {
			if got[0] != got[1] {
				t.Errorf("%s is %q, want %q", what, got[0], got[1])
			}
		}
	})
	t.Run("across each cut", func(t *testing.T) {
		b := newBriefShop(t, nil)
		half := briefTestToken[:20]
		b.put(t, "README.md", strings.Repeat("a", briefReadmeBytes-25)+" "+briefTestToken+" "+strings.Repeat("b", 100))
		finishedHistoryRun(t, b.e, time.Now().Add(-time.Hour), "manual", historyInboxPrompt(b.s, "1a-a.md", promptWith("project: shop", strings.Repeat("t", historyTitleChars-25)+" "+briefTestToken+" "+strings.Repeat("u", 100))))
		question := strings.Repeat("q", briefQuestionChars-25) + " " + briefTestToken + " " + strings.Repeat("r", 100)
		answersFileOf(t, b.s, "shop", strings.ReplaceAll(answerLine(question), "yes", strings.Repeat("y", briefAnswerChars-25)+" "+briefTestToken+" "+strings.Repeat("z", 100))+"\n")
		brief, body := b.read(t)
		wantOut(t, body, half)
		for what, text := range map[string]string{"README": brief.Scope.Readme, "title": brief.Recent[0].Title, "question": brief.Answers[0].Question, "answer": brief.Answers[0].Answer} {
			if !strings.Contains(text, hidden) || !strings.HasSuffix(text, "…") {
				t.Errorf("%s ends in %q", what, text[max(0, len(text)-60):])
			}
		}
	})
	t.Run("across the end of what is read", func(t *testing.T) {
		b := newBriefShop(t, nil)
		// A key hides most of the text, so that its end would be shown.
		line := strings.Repeat("QUJD", 16)
		long := briefKeyBlock(strings.TrimSuffix(strings.Repeat(line+"\n", 1000), "\n"))
		tail := strings.Repeat("x", briefReadBytes-len(long)-20) + " " + briefTestToken + "\nmore\n"
		b.put(t, "README.md", long+tail)
		finishedHistoryRun(t, b.e, time.Now().Add(-time.Hour), "manual", historyInboxPrompt(b.s, "1a-a.md", promptWith("project: shop", strings.Repeat("\n", briefReadBytes-40)+briefTestToken)))
		_, body := b.read(t)
		wantOut(t, body, briefTestToken[:10], "QUJD")
	})
	t.Run("a private key in a context file", func(t *testing.T) {
		b := newBriefShop(t, nil)
		b.put(t, "docs/rules.md", "before\n"+briefKeyBlock("bWFkZSB1cCBrZXk")+"after\n")
		brief, body := b.read(t)
		wantOut(t, body, "bWFkZSB1cCBrZXk", "PRIVATE")
		if text := brief.Context.Files[0].Text; !strings.HasPrefix(text, "before\n") || !strings.HasSuffix(text, "after\n") {
			t.Errorf("the text is %q", text)
		}
	})
}

var (
	keptNames = []string{"client_secret_1.json", "service-account.json", "service_account.json",
		".env", ".ENV", ".env.local", ".envrc", "prod.env", "Prod.Env", "prod.env.local", "app.env.bak", "prod.env~", "server.key~", "secrets~", "id_rsa", "ID_RSA", "id_rsa.pub", "id_dsa", "id_ecdsa_sk", "id_ed25519-work",
		"server.pem", "server.PEM", "a.key", "a.p8", "a.p12", "a.pfx", "a.jks", "a.keystore", "a.kdbx", "a.ppk", "a.asc", "a.gpg", "a.tfvars", "a.auto.tfvars.json",
		"terraform.tfstate", "terraform.tfstate.backup", "credentials", "credential.json", "Credentials.md", "secret", "secrets", "secrets.yaml", "password.txt",
		"passwords.md", "passwd", "token", "tokens.json", "htpasswd", "_netrc",
	}
	freeNames = []string{"service.md", "client.json",
		"environment.md", "env.md", "keyboard.md", "key.md", "tokenizer.md", "monkey.txt", "passwordless.md", "secretary.md", "rules.md", "README", "cart", "a.keys",
		"design-tokens.md", "pem.md", "netrc.md", "",
	}
)

func TestKeptSecretName(t *testing.T) {
	for _, name := range keptNames {
		if !keptSecretName(name) {
			t.Errorf("%q may be read", name)
		}
	}
	for _, name := range freeNames {
		if keptSecretName(name) {
			t.Errorf("%q is never read", name)
		}
	}
}

func TestProjectBriefNamesNeverRead(t *testing.T) {
	b := newBriefShop(t, nil)
	visible := 0
	for _, name := range keptNames {
		if strings.EqualFold(name, "credentials") || name == "secrets" {
			continue // the folders below
		}
		b.put(t, "docs/"+name, "never-this-text")
		b.put(t, name, "never-this-text")
		if !strings.HasPrefix(name, ".") {
			visible++
		}
	}
	for _, folder := range []string{"secrets", "credentials", ".git", ".hidden"} {
		b.put(t, "docs/"+folder+"/a.md", "never-this-text")
		b.put(t, folder+"/a.md", "never-this-text")
	}
	b.put(t, "docs/bad\nname.md", "never-this-text")
	b.put(t, `docs/back\slash.md`, "never-this-text")
	b.put(t, "bad\nname.md", "never-this-text")
	b.put(t, "docs/keyboard.md", "typing")
	brief, body := b.read(t)
	wantContext(t, brief, visible+4, "keyboard.md")
	if !slices.Equal(brief.Scope.Entries, []string{"docs/"}) || brief.Scope.More != 0 {
		t.Errorf("the scope is %+v", brief.Scope)
	}
	wantOut(t, body, "never-this-text", "slash", "name.md", ".git", ".hidden")
	for _, name := range keptNames {
		wantOut(t, body, `"`+name)
	}
}

// A link can lead the context folder itself to what is never read in it.
func TestProjectBriefContextLink(t *testing.T) {
	for _, c := range []struct{ context, target, why string }{
		{"docs", "secrets", "private"},
		{"docs", ".git", "private"},
		{"docs", ".hidden/deep", "private"},
		{"docs", "notes", ""},
		{".hidden/deep", "", ""}, // the user wrote this name
		{"secrets", "", ""},
		{".git", "", "private"},
	} {
		t.Run(c.context+" to "+c.target, func(t *testing.T) {
			b := newBriefShop(t, func(_ *settings, p *project) { p.Context = c.context })
			must(t, os.Remove(b.context))
			folder := c.target
			if folder == "" {
				folder = c.context
			}
			b.put(t, folder+"/rules.md", "the-rules")
			if c.target != "" {
				linkOrSkip(t, c.target, b.context)
			}
			brief, body := b.read(t)
			if c.why == "" {
				wantContext(t, brief, 0, "rules.md")
				return
			}
			wantNoContext(t, brief, body, c.why)
			wantOut(t, body, "the-rules")
		})
	}
}

// The name of the project is no choice of the same name in it.
func TestProjectBriefContextLinkSameName(t *testing.T) {
	s := quietSettings(t, nil)
	b := briefShop{s: s, folder: projectFolderIn(t, s, "secrets")}
	b.context = filepath.Join(b.folder, "docs")
	p := shopAt(b.folder)
	p.Context = "docs"
	storedProjects(t, s, p)
	b.e = idleEngine(t, s)
	b.put(t, "docs/rules.md", "fine")
	brief, _ := b.read(t)
	wantContext(t, brief, 0, "rules.md")
	b.put(t, "secrets/db.yaml", "never-this-text")
	must(t, os.RemoveAll(b.context))
	linkOrSkip(t, "secrets", b.context)
	brief, body := b.read(t)
	wantNoContext(t, brief, body, "private")
	wantOut(t, body, "never-this-text")
}

// rootOf opens the context folder, and gives it as it is now.
func (b briefShop) rootOf(t *testing.T) (*os.Root, briefPath) {
	t.Helper()
	root, err := os.OpenRoot(b.context)
	must(t, err)
	t.Cleanup(func() { _ = root.Close() })
	top, err := root.Stat(".")
	must(t, err)
	return root, briefPath{".", top}
}

func TestProjectBriefNamesLimit(t *testing.T) {
	b := newBriefShop(t, nil)
	for _, name := range []string{"a.md", "b.md", "c.md"} {
		b.put(t, "docs/"+name, "x")
	}
	root, top := b.rootOf(t)
	for _, c := range []struct{ may, files, leftOut, rest int }{{4, 3, 0, 1}, {3, 3, 0, 0}, {2, 2, 1, 0}, {1, 1, 1, 0}} {
		walk := briefWalk{root: root, names: c.may}
		if _, err := walk.folder(t.Context(), top); err != nil || len(walk.files) != c.files || walk.leftOut != c.leftOut || walk.names != c.rest {
			t.Errorf("with %d names: %d files, %d left out, %d names left, %v", c.may, len(walk.files), walk.leftOut, walk.names, err)
		}
	}
	walk := briefWalk{root: root} // no name left: a folder that is not there is not opened
	if _, err := walk.folder(t.Context(), briefPath{"gone", nil}); err != nil || walk.leftOut != 1 {
		t.Errorf("without names: %d left out, %v", walk.leftOut, err)
	}
}

// Names that cannot be looked at are left out one by one. A folder that can be
// read but not entered has only such names.
func TestProjectBriefClosedNames(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root looks at every name")
	}
	b := newBriefShop(t, nil)
	b.put(t, "docs/rules.md", "fine")
	b.put(t, "docs/closed/a.md", "x")
	b.put(t, "docs/closed/b.md", "x")
	closed := filepath.Join(b.context, "closed")
	must(t, os.Chmod(closed, 0400))
	t.Cleanup(func() { _ = os.Chmod(closed, 0700) })
	brief, _ := b.read(t)
	wantContext(t, brief, 2, "rules.md")
}

// When the time is nearly over, the files that were read are given.
func TestProjectBriefTimeNearlyOver(t *testing.T) {
	b := newBriefShop(t, nil)
	b.put(t, "docs/a.md", "x")
	b.put(t, "docs/b.md", "x")
	root, top := b.rootOf(t)
	hide := func(text string) string { return text }
	walk := briefWalk{root: root, names: browseRead}
	if _, err := walk.folder(t.Context(), top); err != nil {
		t.Fatal(err)
	}
	soon, cancel := context.WithTimeout(t.Context(), folderCheckTime/3)
	defer cancel()
	if given, err := walk.read(soon, hide); err != nil || len(given.Files) != 0 || given.LeftOut != 2 {
		t.Errorf("nearly over: %+v, %v", given, err)
	}
	if given, err := walk.read(t.Context(), hide); err != nil || len(given.Files) != 2 || given.LeftOut != 0 {
		t.Errorf("with time: %+v, %v", given, err)
	}
}

// A folder that became a pipe after the look at it is not opened, which would
// wait for a writer.
func TestProjectBriefFolderBecamePipe(t *testing.T) {
	b := newBriefShop(t, nil)
	b.put(t, "docs/a/ok.md", "fine")
	root, err := os.OpenRoot(b.context)
	must(t, err)
	defer func() { _ = root.Close() }()
	info, err := root.Lstat("a")
	must(t, err)
	walk := briefWalk{root: root, names: browseRead}
	if infos, err := walk.list(t.Context(), briefPath{"a", info}); err != nil || len(infos) != 1 {
		t.Fatalf("the folder itself: %v, %v", infos, err)
	}
	must(t, os.RemoveAll(filepath.Join(b.context, "a")))
	must(t, syscall.Mkfifo(filepath.Join(b.context, "a"), 0600))
	done := make(chan error, 1)
	go func() { _, err := walk.list(context.Background(), briefPath{"a", info}); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a pipe was listed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the opening of a pipe waits")
	}
}

// A walk that nobody waits for any more ends in the middle of a folder.
func TestProjectBriefWalkEnds(t *testing.T) {
	b := newBriefShop(t, nil)
	b.put(t, "docs/ok.md", "fine")
	root, err := os.OpenRoot(b.context)
	must(t, err)
	defer func() { _ = root.Close() }()
	top, err := root.Stat(".")
	must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	walk := briefWalk{root: root, names: browseRead}
	if _, err := walk.list(ctx, briefPath{".", top}); !errors.Is(err, context.Canceled) {
		t.Errorf("the list after the end: %v", err)
	}
}

func TestProjectBriefLinks(t *testing.T) {
	t.Run("no link is followed", func(t *testing.T) {
		b := newBriefShop(t, nil)
		outside := filled(t, filepath.Join(resolvedFolder(t.TempDir()), "outside"))
		write(t, filepath.Join(outside, "rules.md"), "never-this-text")
		b.put(t, "docs/server.key", "never-this-text")
		b.put(t, "docs/sub/ok.md", "fine")
		b.put(t, "docs/secrets/ok.md", "never-this-text")
		for link, target := range map[string]string{
			"docs/out.md": filepath.Join(outside, "rules.md"), "docs/key.md": "server.key", "docs/out": outside, "docs/in": "secrets",
			"README.md": filepath.Join(outside, "rules.md"), "top": outside,
		} {
			linkOrSkip(t, target, filepath.Join(b.folder, link))
		}
		brief, body := b.read(t)
		wantOut(t, body, "never-this-text", outside)
		wantContext(t, brief, 6, "sub/ok.md")
		if !slices.Equal(brief.Scope.Entries, []string{"README.md", "docs/", "top"}) || brief.Scope.Readme != "" {
			t.Errorf("the scope is %+v", brief.Scope)
		}
	})
	t.Run("a pipe does not block", func(t *testing.T) {
		b := newBriefShop(t, nil)
		must(t, syscall.Mkfifo(filepath.Join(b.context, "a.md"), 0600))
		must(t, syscall.Mkfifo(filepath.Join(b.folder, "README.md"), 0600))
		brief, _ := b.read(t)
		wantContext(t, brief, 1)
		if brief.Scope.Readme != "" || !brief.Scope.Readable || !slices.Equal(brief.Scope.Entries, []string{"README.md", "docs/"}) {
			t.Errorf("the scope is %+v", brief.Scope)
		}
	})
	t.Run("a name that changed after the look at it", func(t *testing.T) {
		b := newBriefShop(t, nil)
		b.put(t, "a.md", "a")
		b.put(t, "server.key", "never-this-text")
		root, err := os.OpenRoot(b.folder)
		must(t, err)
		defer func() { _ = root.Close() }()
		info, err := root.Lstat("a.md")
		must(t, err)
		seen := briefPath{"a.md", info}
		if got, err := readBriefFile(root, seen, 10); err != nil || string(got) != "a" {
			t.Fatalf("the file itself: %q, %v", got, err)
		}
		must(t, os.Remove(filepath.Join(b.folder, "a.md")))
		linkOrSkip(t, "server.key", filepath.Join(b.folder, "a.md"))
		if got, err := readBriefFile(root, seen, 10); err == nil || len(got) != 0 {
			t.Errorf("a link in its place gives %q", got)
		}
		must(t, os.Remove(filepath.Join(b.folder, "a.md")))
		must(t, syscall.Mkfifo(filepath.Join(b.folder, "a.md"), 0600))
		if got, err := readBriefFile(root, seen, 10); err == nil || len(got) != 0 {
			t.Errorf("a pipe in its place gives %q", got)
		}
	})
	t.Run("a folder that changed after the look at it", func(t *testing.T) {
		b := newBriefShop(t, nil)
		b.put(t, "docs/a/b.md", "b")
		b.put(t, "docs/secrets/c.md", "never-this-text")
		root, err := os.OpenRoot(b.context)
		must(t, err)
		defer func() { _ = root.Close() }()
		info, err := root.Lstat("a")
		must(t, err)
		must(t, os.RemoveAll(filepath.Join(b.context, "a")))
		linkOrSkip(t, "secrets", filepath.Join(b.context, "a"))
		walk := briefWalk{root: root, names: 10}
		if _, err := walk.folder(t.Context(), briefPath{"a", info}); err == nil || len(walk.files) != 0 {
			t.Errorf("a link in its place gives %+v", walk.files)
		}
	})
}

// A context folder that may not be read is refused by its code alone, and no
// path of this machine goes to the model.
func TestProjectBriefRefusedContext(t *testing.T) {
	for name, test := range refusedContexts {
		t.Run(name, func(t *testing.T) {
			inBox := false
			b := newBriefShop(t, func(s *settings, p *project) {
				must(t, os.Remove(filepath.Join(p.Path, "docs"))) // the case makes what it needs
				test.set(t, s, p)
				inBox = p.Managed && contains(filepath.Dir(p.Path), projectContextPath(*p))
			})
			brief, body := b.read(t)
			want := test.why
			if inBox { // no box of these cases is usable, and its project is asked first
				if want = brief.Scope.Problem; want != "replaced" && want != "own_folder" {
					t.Errorf("the scope is %+v", brief.Scope)
				}
			}
			if want == "empty" {
				want = ""
			}
			if brief.Context.Problem != want || len(brief.Context.Files) != 0 || !strings.Contains(body, `"files":[]`) {
				t.Errorf("the context is %+v, want the problem %q", brief.Context, want)
			}
			wantOut(t, body, resolvedFolder(os.TempDir()), configFolder(b.s), b.folder)
		})
	}
	t.Run("the folder of the project is one of NightAgent", func(t *testing.T) {
		b := newBriefShop(t, func(s *settings, p *project) {
			p.Path, p.Context = resolvedFolder(filled(t, filepath.Join(folderPath(s, "results"), "a-run"))), ""
		})
		brief, body := b.read(t)
		if brief.Scope.Problem != "own_folder" || brief.Scope.Readable || len(brief.Scope.Entries) != 0 {
			t.Errorf("the scope is %+v", brief.Scope)
		}
		wantOut(t, body, "rules.md", fmt.Sprintf("%q", b.folder))
	})
}
