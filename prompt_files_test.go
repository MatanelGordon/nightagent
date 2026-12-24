package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func writeFilesTree(t *testing.T, root string, files map[string][]byte) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		must(t, os.MkdirAll(filepath.Dir(path), 0750))
		must(t, os.WriteFile(path, content, 0600))
	}
}

func wantFilesError(t *testing.T, err error, why string) *filesError {
	t.Helper()
	var issue *filesError
	if !errors.As(err, &issue) || issue.Why != why {
		t.Fatalf("error = %#v, want files error %q", err, why)
	}
	return issue
}

func TestPromptFilesWalk(t *testing.T) {
	t.Run("count", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing")
		if manifest, err := filesWalk(missing, filepath.Join(t.TempDir(), "copy"), filesLimits{MaxCount: 1000, MaxBytes: 64 << 20}); err != nil || manifest != nil {
			t.Fatalf("missing folder: manifest=%+v err=%v", manifest, err)
		}
		root := filepath.Join(t.TempDir(), "input")
		must(t, os.Mkdir(root, 0750))
		to := filepath.Join(t.TempDir(), "copy")
		manifest, err := filesWalk(root, to, filesLimits{MaxCount: 1000, MaxBytes: 64 << 20})
		if err != nil || manifest != nil || exists(to) {
			t.Fatalf("empty folder: manifest=%+v err=%v copied=%t", manifest, err, exists(to))
		}
		for n := 0; n < 1000; n++ {
			writeFilesTree(t, root, map[string][]byte{fmt.Sprintf("%04d.txt", n): {byte(n)}})
		}
		to = filepath.Join(t.TempDir(), "copy")
		manifest, err = filesWalk(root, to, filesLimits{MaxCount: 1000, MaxBytes: 64 << 20})
		if err != nil || manifest == nil || manifest.Count != 1000 {
			t.Fatalf("exact count: manifest=%+v err=%v", manifest, err)
		}
		writeFilesTree(t, root, map[string][]byte{"1000.txt": {1}})
		to = filepath.Join(t.TempDir(), "copy")
		issue := wantFilesError(t, func() error {
			_, err := filesWalk(root, to, filesLimits{MaxCount: 1000, MaxBytes: 64 << 20})
			return err
		}(), "too_many")
		if issue.Limit != 1000 || exists(to) {
			t.Fatalf("count refusal: %+v copied=%t", issue, exists(to))
		}
	})

	t.Run("size", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "input")
		lim := limitsOf(quietSettings(t, nil))
		writeFilesTree(t, root, map[string][]byte{"exact.bin": {}})
		must(t, os.Truncate(filepath.Join(root, "exact.bin"), 64<<20))
		manifest, err := filesWalk(root, filepath.Join(t.TempDir(), "copy"), lim)
		if err != nil || manifest.Bytes != 64<<20 {
			t.Fatalf("exact limit: %+v, %v", manifest, err)
		}
		writeFilesTree(t, root, map[string][]byte{"over.bin": {1}})
		to := filepath.Join(t.TempDir(), "copy")
		_, err = filesWalk(root, to, lim)
		_ = wantFilesError(t, err, "too_large")
		if exists(to) {
			t.Fatal("an oversized folder left a copy")
		}
	})

	t.Run("depth", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "input")
		at := root
		for n := 0; n < filesMaxDepth-1; n++ {
			at = filepath.Join(at, fmt.Sprintf("d%02d", n))
		}
		writeFilesTree(t, at, map[string][]byte{"ok.txt": []byte("ok")})
		if _, err := filesWalk(root, filepath.Join(t.TempDir(), "copy"), filesLimits{MaxCount: 10, MaxBytes: 100}); err != nil {
			t.Fatalf("depth %d: %v", filesMaxDepth, err)
		}
		writeFilesTree(t, filepath.Join(at, "one-more"), map[string][]byte{"deep.txt": []byte("deep")})
		_ = wantFilesError(t, func() error {
			_, err := filesWalk(root, filepath.Join(t.TempDir(), "copy"), filesLimits{MaxCount: 10, MaxBytes: 100})
			return err
		}(), "too_deep")
	})

	t.Run("path length", func(t *testing.T) {
		pathOfLength := func(length int) string {
			var parts []string
			for length > 200 {
				parts = append(parts, strings.Repeat("d", 200))
				length -= 201
			}
			return strings.Join(append(parts, strings.Repeat("f", length)), "/")
		}
		root := filepath.Join(t.TempDir(), "input")
		writePathFixture := func(name string, content []byte) {
			path := filepath.Join(root, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
				if errors.Is(err, syscall.ENAMETOOLONG) {
					t.Skipf("filesystem refuses the path-length fixture: %v", err)
				}
				t.Fatal(err)
			}
			if err := os.WriteFile(path, content, 0600); err != nil {
				if errors.Is(err, syscall.ENAMETOOLONG) {
					t.Skipf("filesystem refuses the path-length fixture: %v", err)
				}
				t.Fatal(err)
			}
		}
		exact := pathOfLength(filesMaxPath)
		writePathFixture(exact, []byte("ok"))
		if _, err := filesWalk(root, filepath.Join(t.TempDir(), "copy"), filesLimits{MaxCount: 10, MaxBytes: 100}); err != nil {
			t.Fatalf("%d-byte path: %v", filesMaxPath, err)
		}
		writePathFixture(pathOfLength(filesMaxPath+1), []byte("bad"))
		_ = wantFilesError(t, func() error {
			_, err := filesWalk(root, filepath.Join(t.TempDir(), "copy"), filesLimits{MaxCount: 10, MaxBytes: 100})
			return err
		}(), "bad_name")
	})

	t.Run("links", func(t *testing.T) {
		for name, target := range map[string]struct {
			target string
			dir    bool
		}{"file": {"real.txt", false}, "folder": {"real", true}, "absolute": {"/etc", true}} {
			t.Run(name, func(t *testing.T) {
				root := filepath.Join(t.TempDir(), "input")
				must(t, os.MkdirAll(root, 0750))
				if target.dir && !filepath.IsAbs(target.target) {
					must(t, os.Mkdir(filepath.Join(root, target.target), 0750))
				} else if !target.dir {
					write(t, filepath.Join(root, target.target), "real")
				}
				must(t, os.Symlink(target.target, filepath.Join(root, "link")))
				to := filepath.Join(t.TempDir(), "copy")
				_ = wantFilesError(t, func() error { _, err := filesWalk(root, to, filesLimits{MaxCount: 10, MaxBytes: 100}); return err }(), "link")
				if exists(to) {
					t.Fatal("a linked tree left a copy")
				}
			})
		}
		root, actual := filepath.Join(t.TempDir(), "link"), filepath.Join(t.TempDir(), "actual")
		must(t, os.Mkdir(actual, 0750))
		must(t, os.Symlink(actual, root))
		_ = wantFilesError(t, func() error {
			_, err := filesWalk(root, filepath.Join(t.TempDir(), "copy"), filesLimits{MaxCount: 10, MaxBytes: 100})
			return err
		}(), "link")
	})

	t.Run("special", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "input")
		must(t, os.Mkdir(root, 0750))
		fifo := filepath.Join(root, "pipe")
		if err := syscall.Mkfifo(fifo, 0600); err != nil {
			t.Skipf("FIFO unsupported: %v", err)
		}
		_ = wantFilesError(t, func() error {
			_, err := filesWalk(root, filepath.Join(t.TempDir(), "copy"), filesLimits{MaxCount: 10, MaxBytes: 100})
			return err
		}(), "special")
		must(t, os.Remove(fifo))
		listener, err := net.Listen("unix", filepath.Join(root, "socket"))
		if err != nil {
			t.Skipf("Unix socket unsupported: %v", err)
		}
		defer func() { _ = listener.Close() }()
		_ = wantFilesError(t, func() error {
			_, err := filesWalk(root, filepath.Join(t.TempDir(), "copy"), filesLimits{MaxCount: 10, MaxBytes: 100})
			return err
		}(), "special")
	})

	t.Run("names", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "input")
		writeFilesTree(t, root, map[string][]byte{"space + %/.hidden-שלום.txt": []byte("ok")})
		if _, err := filesWalk(root, filepath.Join(t.TempDir(), "copy"), filesLimits{MaxCount: 10, MaxBytes: 100}); err != nil {
			t.Fatal(err)
		}
		bad := string([]byte{'b', 'a', 'd', 0xff})
		if err := os.WriteFile(filepath.Join(root, bad), []byte("bad"), 0600); err != nil {
			if errors.Is(err, syscall.EILSEQ) {
				t.Skipf("filesystem refuses the invalid UTF-8 fixture: %v", err)
			}
			t.Fatal(err)
		}
		_ = wantFilesError(t, func() error {
			_, err := filesWalk(root, filepath.Join(t.TempDir(), "copy"), filesLimits{MaxCount: 10, MaxBytes: 100})
			return err
		}(), "bad_name")
	})

	t.Run("property", func(t *testing.T) {
		rng := rand.New(rand.NewSource(17))
		for seed := 0; seed < 100; seed++ {
			root, to := filepath.Join(t.TempDir(), "input"), filepath.Join(t.TempDir(), "copy")
			files := map[string][]byte{}
			for n := 0; n < 1+rng.Intn(8); n++ {
				name := fmt.Sprintf("d%d/f%02d.bin", rng.Intn(4), n)
				files[name] = make([]byte, rng.Intn(256))
				_, _ = rng.Read(files[name])
			}
			writeFilesTree(t, root, files)
			manifest, err := filesWalk(root, to, filesLimits{MaxCount: 20, MaxBytes: 4096})
			must(t, err)
			archive := filepath.Join(t.TempDir(), "archive")
			must(t, filesLink(to, archive))
			var lines []string
			for name, content := range files {
				lines = append(lines, fmt.Sprintf("%s\t%d\t%s\n", name, len(content), digest(content)))
			}
			slices.Sort(lines)
			if manifest.Count != len(files) || manifest.Digest != digest([]byte(strings.Join(lines, ""))) {
				t.Fatalf("seed %d manifest: %+v", seed, manifest)
			}
			for name, want := range files {
				got, err := os.ReadFile(filepath.Join(archive, filepath.FromSlash(name)))
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("seed %d %s differs: %v", seed, name, err)
				}
			}
		}
	})

	t.Run("changing", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "input")
		writeFilesTree(t, root, map[string][]byte{"changing.txt": []byte("before")})
		original := copyFilesFile
		t.Cleanup(func() { copyFilesFile = original })
		copyFilesFile = func(dst io.Writer, src io.Reader) (int64, error) {
			n, err := original(dst, src)
			if err == nil {
				err = os.WriteFile(filepath.Join(root, "changing.txt"), []byte("different size"), 0600)
			}
			return n, err
		}
		to := filepath.Join(t.TempDir(), "copy")
		_ = wantFilesError(t, func() error { _, err := filesWalk(root, to, filesLimits{MaxCount: 10, MaxBytes: 100}); return err }(), "unreadable")
		if exists(to) {
			t.Fatal("a changing file left a copy")
		}
	})

	t.Run("parent replaced by link", func(t *testing.T) {
		root, to := t.TempDir(), filepath.Join(t.TempDir(), "copy")
		writeFilesTree(t, root, map[string][]byte{"a": {1}, "dir/b": {2}})
		original := copyFilesFile
		t.Cleanup(func() { copyFilesFile = original })
		copyFilesFile = func(dst io.Writer, src io.Reader) (int64, error) {
			copyFilesFile = original
			dir, moved := filepath.Join(root, "dir"), filepath.Join(root, "moved")
			must(t, os.Rename(dir, moved))
			must(t, os.Symlink(moved, dir))
			return original(dst, src)
		}
		_, err := filesWalk(root, to, filesLimits{MaxCount: 2, MaxBytes: 2})
		_ = wantFilesError(t, err, "link")
		if exists(to) {
			t.Fatal("copied through a link")
		}
	})
}

func TestPromptFilesResolve(t *testing.T) {
	exact := strings.Repeat(strings.Repeat("x", 127)+"/", 7) + strings.Repeat("x", 128)
	if issue := checkFilesName(exact); issue != nil {
		t.Fatalf("1024-byte path: %v", issue)
	}
	for _, name := range []string{exact + "x", "bad\xff"} {
		if issue := checkFilesName(name); issue == nil || issue.Why != "bad_name" {
			t.Errorf("accepted %q", name)
		}
	}
	root := filepath.Join(t.TempDir(), "files")
	writeFilesTree(t, root, map[string][]byte{"nested/data.txt": []byte("data")})
	for _, bad := range []string{"../outside", "/absolute", ".", "nested/../outside", `nested\outside`, "nested//outside", "bad\x00"} {
		bad = strings.ReplaceAll(bad, `\x00`, "\x00")
		if _, err := filesResolve(root, bad); err == nil {
			t.Errorf("resolved %q", bad)
		}
	}
	must(t, os.Symlink("/", filepath.Join(root, "nested", "link")))
	_ = wantFilesError(t, func() error { _, err := filesResolve(root, "nested/link/etc/passwd"); return err }(), "link")
}

func TestPromptFilesStore(t *testing.T) {
	s := quietSettings(t, nil)
	store, ctx := inboxFiles(s), context.Background()
	const name = "data.md"
	if store.HasFiles(name) {
		t.Fatal("no waiting folder yet")
	}
	put := func(path, data string) error {
		return store.PutFile(ctx, name, path, strings.NewReader(data), 4)
	}
	must(t, put("dir/a", "abcd"))
	must(t, put("b", "xyz"))
	_ = wantFilesError(t, put("dir/a", "larger"), "too_large")
	list, err := store.ListFiles(ctx, name)
	must(t, err)
	if !inboxFiles(s).HasFiles(name) || !slices.Equal(list, []fileItem{{"b", 3}, {"dir/a", 4}}) {
		t.Fatalf("waiting files: %v", list)
	}
	dest := filepath.Join(t.TempDir(), "clean")
	m, err := store.CopyFiles(ctx, name, dest, limitsOf(s))
	must(t, err)
	if m.Count != 2 || m.Bytes != 7 {
		t.Fatalf("manifest: %+v", m)
	}
	_, err = store.CopyFiles(ctx, name, dest, limitsOf(s))
	if !errors.Is(err, fs.ErrExist) || !errors.Is(filesLink(dest, dest), fs.ErrExist) {
		t.Fatal("a copy replaced an existing folder")
	}
	must(t, store.RemoveFiles(ctx, name, "dir/a"))
	must(t, store.MoveFiles(ctx, name, "other.md"))
	must(t, put("empty/leaf", ""))
	if err := store.MoveFiles(ctx, name, "other.md"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("moved over a folder: %v", err)
	}
	must(t, store.RemoveFiles(ctx, "other.md", ""))
	must(t, store.RemoveFiles(ctx, name, "empty/leaf"))
	must(t, store.RemoveFiles(ctx, name, ""))
	if inboxFiles(s).HasFiles(name) {
		t.Fatal("an empty subtree was left behind")
	}
}

func TestPromptFilesStorePaths(t *testing.T) {
	s := quietSettings(t, nil)
	ctx, store := context.Background(), inboxFiles(s)
	name := "data.md"
	outside := t.TempDir()
	write(t, filepath.Join(outside, "file"), "keep")
	root := addPromptFiles(t, s, name, map[string]string{"file": "data"})
	must(t, os.Symlink(outside, filepath.Join(root, "link")))
	must(t, os.Symlink(outside, promptFilesPath(s, "linked.md")))
	for _, tc := range []struct{ name, rel, why string }{
		{name, "../file", "bad_name"}, {name, "file/leaf", "bad_name"},
		{name, "link/file", "link"}, {name, "link", "link"}, {"linked.md", "file", "link"},
		{"../escape.md", "file", "bad_name"},
	} {
		_ = wantFilesError(t, store.PutFile(ctx, tc.name, tc.rel, strings.NewReader("new"), 4), tc.why)
		_ = wantFilesError(t, store.RemoveFiles(ctx, tc.name, tc.rel), tc.why)
	}
	_ = wantFilesError(t, store.MoveFiles(ctx, name, "other.md"), "link")
	_ = wantFilesError(t, store.RemoveFiles(ctx, name, ""), "link")
	if data, err := os.ReadFile(filepath.Join(outside, "file")); err != nil || string(data) != "keep" {
		t.Fatalf("outside file changed: %q, %v", data, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	_, listErr := store.ListFiles(ctx, name)
	_, copyErr := store.CopyFiles(ctx, name, outside, limitsOf(s))
	for _, err := range []error{listErr, copyErr, store.PutFile(ctx, name, "x", nil, 0), store.RemoveFiles(ctx, name, ""), store.MoveFiles(ctx, name, "new.md")} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("canceled operation returned %v", err)
		}
	}
}

func TestPromptFilesHarness(t *testing.T) {
	t.Run("archived files gone", func(t *testing.T) {
		for name, change := range map[string]func(dir string) error{
			"missing": os.RemoveAll,
			"partly":  func(dir string) error { return os.Remove(filepath.Join(dir, "b.txt")) },
			"file":    func(dir string) error { return errors.Join(os.RemoveAll(dir), os.WriteFile(dir, nil, 0600)) },
			"same size": func(dir string) error {
				path := filepath.Join(dir, "b.txt")
				return errors.Join(os.Chmod(path, 0640), os.WriteFile(path, []byte("c"), 0640))
			},
		} {
			t.Run(name, func(t *testing.T) {
				s := quietSettings(t, func(c config) {
					c["harness"]["command"] = []string{"sh", "-c", `touch invoked && printf '%s' "$1"`, "sh", "{prompt}"}
				})
				e := idleEngine(t, s)
				p := historyPromptWithFiles(t, s, "1a-files.md", "Use the files", map[string][]byte{"a.txt": []byte("a"), "b.txt": []byte("b")})
				run := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", p)
				must(t, change(filepath.Join(s.folder("archive"), run, ".files", p.Name)))
				o, _ := e.attempt(context.Background(), job{run, p.Name}, s, attemptInput{files: p.Files, at: time.Now(), cancel: func(error) {}})
				if o.err == nil || exists(filepath.Join(s.str("harness", "workdir"), "invoked")) {
					t.Fatalf("an attempt ran without its archived files: %v", o.err)
				}
			})
		}
	})
	t.Run("harness edits its files", func(t *testing.T) {
		// What a harness with an edit-capable --add-dir could do to the folder it is given.
		s := quietSettings(t, func(c config) {
			c["harness"]["command"] = []string{"sh", "-c", `cat "$NIGHTAGENT_FILES_DIR/a.txt" >> seen.txt && chmod -R u+w "$NIGHTAGENT_FILES_DIR" && printf z > "$NIGHTAGENT_FILES_DIR/a.txt" && printf '%s' "$1"`, "sh", "{prompt}"}
		})
		e := idleEngine(t, s)
		p := historyPromptWithFiles(t, s, "1a-files.md", "Use the files", map[string][]byte{"a.txt": []byte("a")})
		run := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", p)
		for i := 0; i < 2; i++ {
			if o, _ := e.attempt(context.Background(), job{run, p.Name}, s, attemptInput{files: p.Files, at: time.Now(), cancel: func(error) {}}); o.err != nil {
				t.Fatal(o.err)
			}
		}
		archived, err := filesManifestAt(filepath.Join(s.folder("archive"), run, ".files", p.Name), limitsOf(s))
		seen, _ := os.ReadFile(filepath.Join(s.str("harness", "workdir"), "seen.txt"))
		if err != nil || !sameFilesManifest(archived, p.Files) || string(seen) != "aa" {
			t.Fatalf("the harness changed the archived files: %v, %+v, attempts saw %q", err, archived, seen)
		}
	})
	t.Run("inherited folders", func(t *testing.T) {
		t.Setenv("NIGHTAGENT_FILES_DIR", "stale")
		t.Setenv("NIGHTAGENT_CONTEXT_DIR", "stale")
		s := quietSettings(t, func(c config) {
			c["harness"]["command"] = []string{"sh", "-c", `printf '%s:%s' "$NIGHTAGENT_FILES_DIR" "$NIGHTAGENT_CONTEXT_DIR" > paths.txt && printf '%s' "$1"`, "sh", "{prompt}"}
		})
		e, id := startNight(t, s, map[string]string{"1a-env.md": "Work"})
		finish(t, e, id, ended)
		b, err := os.ReadFile(filepath.Join(s.str("harness", "workdir"), "paths.txt"))
		must(t, err)
		if string(b) != ":" {
			t.Fatalf("inherited unavailable folders: %q", b)
		}
	})
	t.Run("literal path", func(t *testing.T) {
		p := prompt{FilesPath: "/data/{context}/files", ContextPath: "/reference"}
		if got := withPromptFolders("{files}", p); got != p.FilesPath {
			t.Errorf("expanded part of a folder name: %q", got)
		}
	})
	t.Run("environment", func(t *testing.T) {
		s := quietSettings(t, nil)
		env := stepEnv(s, job{run: "run", step: "step.md"}, "/archive/files", "/share/context")
		for _, want := range []string{"NIGHTAGENT_FILES_DIR=/archive/files", "NIGHTAGENT_CONTEXT_DIR=/share/context"} {
			if !slices.Contains(env, want) {
				t.Errorf("environment lacks %q: %v", want, env)
			}
		}
		plain := stepEnv(s, job{run: "run", step: "step.md"}, "", "")
		if strings.Contains(strings.Join(plain, " "), "NIGHTAGENT_FILES_DIR") || strings.Contains(strings.Join(plain, " "), "NIGHTAGENT_CONTEXT_DIR") {
			t.Fatalf("empty folders leaked into %v", plain)
		}
	})

	t.Run("placeholders", func(t *testing.T) {
		s := quietSettings(t, func(c config) {
			c["harness"]["command"] = []string{"agent", "{night_note}", "{prompt}"}
		})
		note := filepath.Join(t.TempDir(), "note.txt")
		write(t, note, "note {files} {context}")
		s.values["harness"]["night_note"] = note
		p := prompt{Body: "body {files} {context}", FilesPath: "/archive/files", ContextPath: "/share/context"}
		args, err := commandArgs(s, p, "")
		must(t, err)
		if strings.Join(args, "|") != "agent|note /archive/files /share/context|body /archive/files /share/context" {
			t.Fatalf("new args: %q", args)
		}
		continued := filepath.Join(t.TempDir(), "continue.txt")
		write(t, continued, "continue {files} {context}")
		s.values["harness"]["continue_prompt"] = continued
		args, err = commandArgs(s, p, "saved")
		must(t, err)
		if !strings.Contains(strings.Join(args, " "), "continue /archive/files /share/context") {
			t.Fatalf("continue args: %q", args)
		}
		p.FilesPath, p.ContextPath = "", ""
		args, err = commandArgs(s, p, "")
		must(t, err)
		if !strings.Contains(strings.Join(args, " "), "{files} {context}") {
			t.Fatalf("missing values changed placeholders: %q", args)
		}
	})

	t.Run("note", func(t *testing.T) {
		s := quietSettings(t, nil)
		p := prompt{Body: "Do work", FilesPath: "/archive/files"}
		got, err := filesPreamble(s, p, "Join parents")
		must(t, err)
		if !strings.HasPrefix(got, "Files for this prompt are in /archive/files") || strings.Contains(got, "{context}") || !strings.HasSuffix(got, "Join parents") {
			t.Fatalf("files preamble: %q", got)
		}
		p.Body, p.ContextPath = "Use {files}", "/share/context"
		if got, err = filesPreamble(s, p, "Join parents"); err != nil || got != "Join parents" {
			t.Fatalf("placeholder suppressed note: %q, %v", got, err)
		}
		s.values["harness"]["files_note"] = ""
		p.Body = "Do work"
		if got, err = filesPreamble(s, p, ""); err != nil || got != "" {
			t.Fatalf("empty note setting: %q, %v", got, err)
		}
	})

	t.Run("flags", func(t *testing.T) {
		s := quietSettings(t, func(c config) {
			c["harness"]["command"] = []string{"agent", extraArgsSlot, "{prompt}"}
			c["harness"]["dir_args"] = []string{"--add-dir", "{dir}"}
		})
		files, context := filepath.Join(t.TempDir(), "files"), filepath.Join(t.TempDir(), "context")
		must(t, os.Mkdir(files, 0750))
		must(t, os.Mkdir(context, 0750))
		args, err := commandArgs(s, prompt{Body: "work", FilesPath: files, ContextPath: context}, "")
		must(t, err)
		want := []string{"agent", "--add-dir", files, "--add-dir", context, "work"}
		if !slices.Equal(args, want) {
			t.Fatalf("flags: %q, want %q", args, want)
		}
		must(t, os.RemoveAll(context))
		args, err = commandArgs(s, prompt{Body: "work", FilesPath: files, ContextPath: context}, "")
		must(t, err)
		if strings.Contains(strings.Join(args, " "), context) {
			t.Fatalf("missing folder was passed: %q", args)
		}
		s.values["harness"]["command"] = []string{"agent", "{prompt}"}
		args, err = commandArgs(s, prompt{Body: "work", FilesPath: files}, "")
		must(t, err)
		if !slices.Equal(args, []string{"agent", "work", "--add-dir", files}) {
			t.Fatalf("flags without slot: %q", args)
		}
		s.values["harness"]["command"] = harnessPresets()[0].Command
		s.values["harness"]["dir_args"] = []string{}
		args, err = commandArgs(s, prompt{Body: "work", FilesPath: files}, "")
		must(t, err)
		if strings.Contains(strings.Join(args, " "), "--add-dir") {
			t.Fatalf("unset flags were added: %q", args)
		}
	})
}
