package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestSFTPHostileFilesAreRefused: what a hostile server says about its files
// ends in a short error within the time limit, and leaves no connection.
func TestSFTPHostileFilesAreRefused(t *testing.T) {
	server, keyFile, files := startSFTPHostileFiles(t)
	read := func(folder, name string, timeout time.Duration, want ...string) error {
		t.Helper()
		src := sftpTestSource(t, server, keyFile, folder, timeout)
		err := sftpTestHeld(t, server, src, "reading "+folder+"/"+name, func() error {
			body, _, err := src.Read(context.Background(), sourceEntry{Name: name})
			if len(body) != 0 {
				t.Fatalf("%s/%s gave %d bytes with its error", folder, name, len(body))
			}
			return err
		})
		for _, text := range want {
			if strings.Contains(err.Error(), text) {
				return err
			}
		}
		if len(want) > 0 {
			t.Fatalf("%s/%s: %v, want %q", folder, name, err, want)
		}
		return err
	}

	t.Run("a listing of 20 000 names", func(t *testing.T) {
		src := sftpTestSource(t, server, keyFile, "/many", 5*time.Second)
		err := sftpTestHeld(t, server, src, "the listing", func() error {
			entries, err := src.List(context.Background())
			if len(entries) != 0 {
				t.Fatalf("the listing gave %d entries with its error", len(entries))
			}
			return err
		})
		if !strings.Contains(err.Error(), "more than 10000 entries") && !strings.Contains(err.Error(), "its listing is larger than") {
			t.Fatalf("the listing: %v", err)
		}
	})

	t.Run("a body larger than its size", func(t *testing.T) {
		before := files.Sent.Load()
		read("/lie", "small.md", 10*time.Second, "is larger than")
		// The connection closes at the prompt limit and what one answer may
		// have on top; the server can have handed out a few packets more.
		if sent, most := files.Sent.Load()-before, int64(sftpMaxPromptBytes+sftpAnswerBytes+(1<<20)); sent > most {
			t.Fatalf("the server could send %d bytes of a prompt, more than %d", sent, most)
		}
	})

	t.Run("a size larger than a prompt", func(t *testing.T) {
		before := files.Opened.Load()
		read("/lie", "large.md", 5*time.Second, "is larger than")
		if files.Opened.Load() != before {
			t.Fatal("a file that is too large was opened")
		}
	})

	t.Run("another size once it is open", func(t *testing.T) {
		read("/lie", "grows.md", 5*time.Second, "changed while it was")
	})

	t.Run("one byte a second", func(t *testing.T) {
		if err := read("/drip", "a.md", time.Second); !sftpTestLate(err) {
			t.Fatalf("the slow file: %v, want the time limit", err)
		}
	})

	t.Run("closed in the middle", func(t *testing.T) {
		opened, connects := files.Opened.Load(), server.Connects.Load()
		read("/cut", "a.md", 5*time.Second)
		if again := files.Opened.Load() - opened; again != 1 {
			t.Fatalf("the file was opened %d times in one call", again)
		}
		// The next call connects again and works.
		src := sftpTestSource(t, server, keyFile, "/names", 5*time.Second)
		body, _, err := src.Read(context.Background(), sourceEntry{Name: "good.md"})
		if err != nil || string(body) != "good" {
			t.Fatalf("the read after the cut = %q, %v", body, err)
		}
		if server.Connects.Load() <= connects+1 {
			t.Fatal("the read after the cut made no new connection")
		}
		sftpTestLeft(t, server, src)
	})

	t.Run("two links in a loop", func(t *testing.T) {
		before := files.Opened.Load()
		src := sftpTestSource(t, server, keyFile, "/loop", 5*time.Second)
		entries, err := src.List(context.Background())
		if err != nil || len(entries) != 0 {
			t.Fatalf("the listing of the links = %+v, %v", entries, err)
		}
		sftpTestLeft(t, server, src)
		read("/loop", "a.md", 5*time.Second, "is not a regular file")
		read("/loop", "b.md", 5*time.Second, "is not a regular file")
		if files.Opened.Load() != before {
			t.Fatal("a link was opened")
		}
	})
}

// TestSFTPHostileNamesStayInTheFolder: names of a listing that try to leave
// the folder, a hidden one and one with a control character never come out as
// such, and asking for them sends nothing to the server.
func TestSFTPHostileNamesStayInTheFolder(t *testing.T) {
	server, keyFile, files := startSFTPHostileFiles(t)
	src := sftpTestSource(t, server, keyFile, "/names", 5*time.Second)
	entries, err := src.List(context.Background())
	must(t, err)
	good := false
	for _, entry := range entries {
		if err := sftpName(entry.Name); err != nil || !strings.HasSuffix(entry.Name, ".md") {
			t.Fatalf("the listing holds the name %q: %v", entry.Name, err)
		}
		if _, err := sftpRemotePath("/names", entry.Name); err != nil {
			t.Fatalf("the name %q leaves the folder: %v", entry.Name, err)
		}
		good = good || entry.Name == "good.md"
	}
	if !good {
		t.Fatalf("the listing has no good.md: %+v", entries)
	}
	body, _, err := src.Read(context.Background(), sourceEntry{Name: "good.md"})
	if err != nil || string(body) != "good" {
		t.Fatalf("good.md = %q, %v", body, err)
	}

	asked := files.Asked.Load()
	for _, name := range []string{"../x.md", "a/b.md", ".hidden.md", "a\x01b.md", "..", "", `a\b.md`, "/etc/passwd", "../../names/good.md"} {
		body, _, err := src.Read(context.Background(), sourceEntry{Name: name})
		var wrong wrongInput
		if err == nil || len(body) != 0 || !errors.As(err, &wrong) {
			t.Fatalf("reading %q = %q, %v; want the name refused", name, body, err)
		}
		sftpTestShort(t, "the refusal of "+name, err.Error())
	}
	if files.Asked.Load() != asked {
		t.Fatal("a refused name reached the server")
	}
	sftpTestLeft(t, server, src)
}

// TestSFTPServerThatHangsAfterSignIn: a server that lets the key in and then
// answers nothing, not even the start of SFTP, holds no operation past the
// time limit.
func TestSFTPServerThatHangsAfterSignIn(t *testing.T) {
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	server.Hang.Store(true)
	keyFile := sftpTestKeyFile(t, private)
	for what, do := range map[string]func(*sftpSource) error{
		"List": func(src *sftpSource) error {
			_, err := src.List(context.Background())
			return err
		},
		"Read": func(src *sftpSource) error {
			_, _, err := src.Read(context.Background(), sourceEntry{Name: "a.md"})
			return err
		},
	} {
		src := sftpTestSource(t, server, keyFile, "/prompts", time.Second)
		if err := sftpTestHeld(t, server, src, what, func() error { return do(src) }); !sftpTestLate(err) {
			t.Fatalf("%s: %v, want the time limit", what, err)
		}
	}
	src := sftpTestSource(t, server, keyFile, "/prompts", time.Second)
	started := time.Now()
	health := src.Check(context.Background())
	if took := time.Since(started); health.OK || took > 3*time.Second {
		t.Fatalf("Check = %+v after %s", health, took)
	}
	for _, check := range health.Checks {
		sftpTestShort(t, "the check "+check.Name, check.Detail)
	}
	sftpTestLeft(t, server, src)
	if server.SignIns.Load() == 0 {
		t.Fatal("no sign in reached the server, so the case proves nothing")
	}
}

// TestSFTPServerThatRefuses: a server that closes every connection at once,
// and one that signs in and opens no session, fail each operation quickly
// and keep nothing open.
func TestSFTPServerThatRefuses(t *testing.T) {
	for what, refuse := range map[string]func(*sftpTestServer){
		"every connection": func(server *sftpTestServer) { server.RefuseConnFrom.Store(1) },
		"every session":    func(server *sftpTestServer) { server.RefuseSessionFrom.Store(1) },
	} {
		t.Run(what, func(t *testing.T) {
			public, private := sftpTestKey(t)
			server := startSFTPTestServer(t, public)
			refuse(server)
			keyFile := sftpTestKeyFile(t, private)
			src := sftpTestSource(t, server, keyFile, "/prompts", 2*time.Second)
			sftpTestHeld(t, server, src, "List", func() error {
				_, err := src.List(context.Background())
				return err
			})
			src = sftpTestSource(t, server, keyFile, "/prompts", 2*time.Second)
			sftpTestHeld(t, server, src, "Read", func() error {
				_, _, err := src.Read(context.Background(), sourceEntry{Name: "a.md"})
				return err
			})
			src = sftpTestSource(t, server, keyFile, "/prompts", 2*time.Second)
			health := src.Check(context.Background())
			if health.OK {
				t.Fatalf("Check = %+v", health)
			}
			for _, check := range health.Checks {
				sftpTestShort(t, "the check "+check.Name, check.Detail)
			}
			sftpTestLeft(t, server, src)
			if server.Connects.Load() == 0 {
				t.Fatal("no connection reached the server, so the case proves nothing")
			}
		})
	}
}

// TestSFTPHostKeyChangeBetweenConnects: a server that shows another host key
// from its second connection on is refused there before any sign in.
func TestSFTPHostKeyChangeBetweenConnects(t *testing.T) {
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	keyFile := sftpTestKeyFile(t, private)

	first := sftpTestSource(t, server, keyFile, "/", 5*time.Second)
	if _, err := first.List(context.Background()); err != nil {
		t.Fatalf("the listing with the saved host key: %v", err)
	}
	sftpTestLeft(t, server, first)
	// Every connection after the ones of the first source is shown another key.
	changed := server.Connects.Load()
	server.NewHostKeyAfter.Store(changed)
	signIns, passwords := server.SignIns.Load(), server.Passwords.Load()
	if signIns == 0 {
		t.Fatal("the first listing did not sign in")
	}

	for what, do := range map[string]func(*sftpSource) error{
		"List": func(src *sftpSource) error {
			_, err := src.List(context.Background())
			return err
		},
		"Read": func(src *sftpSource) error {
			_, _, err := src.Read(context.Background(), sourceEntry{Name: "a.md"})
			return err
		},
	} {
		src := sftpTestSource(t, server, keyFile, "/", 5*time.Second)
		if err := sftpTestHeld(t, server, src, what, func() error { return do(src) }); !errors.Is(err, errSFTPHostKey) {
			t.Fatalf("%s after the change: %v, want the host key refused", what, err)
		}
	}
	src := sftpTestSource(t, server, keyFile, "/", 5*time.Second)
	health := src.Check(context.Background())
	if got := sftpTestChecks(health); got != "connect ok, host key failed" || health.OK {
		t.Fatalf("checks after the change = %q, ok = %v", got, health.OK)
	}
	sftpTestLeft(t, server, src)
	if server.Connects.Load() < changed+3 {
		t.Fatalf("only %d connections reached the server after the change", server.Connects.Load()-changed)
	}
	if server.SignIns.Load() != signIns || server.Passwords.Load() != passwords {
		t.Fatalf("a sign in was tried after the host key changed: %d keys, %d passwords", server.SignIns.Load()-signIns, server.Passwords.Load()-passwords)
	}
}
