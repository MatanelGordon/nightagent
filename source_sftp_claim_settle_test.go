package main

import (
	"context"
	"errors"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/pkg/sftp"
)

// The run of the claim is there, so its prompt does not run again. The token of
// a start can also have a claim that the start gave up: that prompt did not run.
func TestSFTPClaimOfARunIsRemovedAtBegin(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1", "1b-two.md", "2")
	sftpClaimStart(t, server.source(t, nil), "night", "one")

	again := server.source(t, nil)
	_, err := again.Begin(ctx, sftpClaimRan("next", "one", "night", "1a-one.md=1"))
	must(t, err)
	server.wantFiles(t, "/prompts/1b-two.md=2")
	sftpClaimWantList(t, again, "1b-two.md")
	server.do(t, func(conn *sftpConn) {
		// The folder of the instance stays: another source may be using it. In it is
		// only the one of the new start, which gave the time of the server.
		if infos, err := conn.ReadDir("/prompts/.nightagent/claims/one"); err != nil || len(infos) != 1 || infos[0].Name() != "next.drop" {
			t.Fatalf("folders left: %d, %v", len(infos), err)
		}
	})
}

func TestSFTPClaimWithoutARunGoesBack(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1", "2a-two.md", "2")
	sftpClaimStart(t, server.source(t, nil), "night", "one")
	again := server.source(t, nil)
	sftpClaimWantList(t, again, "1a-one.md* 2a-two.md*")
	for range 2 { // The second time there is nothing to do.
		_, err := again.Begin(ctx, sourceStart{Token: "next", Instance: "one"})
		must(t, err)
		server.wantFiles(t, "/prompts/1a-one.md=1", "/prompts/2a-two.md=2")
		sftpClaimWantList(t, again, "1a-one.md 2a-two.md")
	}
}

// Only the owner ends a claim, whatever its age: the prompt may be running.
func TestSFTPClaimOfAnotherIsHeld(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1")
	sftpClaimStart(t, server.source(t, nil), "night", "one")
	server.put(t, "2a-two.md", "2", "1b-free.md", "b")

	second := server.source(t, nil)
	// Even a start that believes the run of that token is its own.
	_, err := second.Begin(ctx, sftpClaimRan("next", "two", "night", "1a-one.md"))
	must(t, err)
	claim := sftpClaimPath("one", "night", "drop", "1a-one.md")
	listed := sftpClaimWantList(t, second, "1a-one.md* 1b-free.md 2a-two.md")
	if want := "NightAgent one, claim " + path.Dir(claim); listed[0].HeldBy != want {
		t.Fatalf("held by %q, want %q", listed[0].HeldBy, want)
	}
	if raw, entry, err := second.Read(ctx, listed[0]); err != nil || string(raw) != "1" || entry.Name != "1a-one.md" || entry.Digest != digest(raw) {
		t.Fatalf("Read of a held prompt = %q, %+v, %v", raw, entry, err)
	}
	if free := sftpClaimNames(unheldEntries(second.settings, listed)); free != "1b-free.md" {
		t.Fatalf("free are %q: the chain of a held step waits", free)
	}
	server.wantFiles(t, claim+"=1", "/prompts/2a-two.md=2", "/prompts/1b-free.md=b")
}

func TestSFTPClaimOfAnotherSourceIsHeld(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1")
	sftpClaimStart(t, server.source(t, func(config *sourceConfig) { config.ID = "old" }), "night", "one")
	src := server.source(t, nil)
	_, err := src.Begin(ctx, sftpClaimRan("next", "one", "night", "1a-one.md"))
	must(t, err)
	claim := sftpClaimPath("one", "night", "old", "1a-one.md")
	listed := sftpClaimWantList(t, src, "1a-one.md*")
	if want := "this NightAgent for its source old, claim " + path.Dir(claim); listed[0].HeldBy != want {
		t.Fatalf("held by %q, want %q", listed[0].HeldBy, want)
	}
	server.wantFiles(t, claim+"=1")
}

func TestSFTPClaimNeverRemovesANewPrompt(t *testing.T) {
	ctx := context.Background()
	t.Run("Begin", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "old")
		sftpClaimStart(t, server.source(t, nil), "night", "one")
		server.put(t, "1a-one.md", "new")
		src := server.source(t, nil)
		sftpClaimWantList(t, src, "1a-one.md")
		_, err := src.Begin(ctx, sftpClaimRan("next", "one", "night", "1a-one.md=old"))
		must(t, err)
		server.wantFiles(t, "/prompts/1a-one.md=new")
	})
	t.Run("Finish", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "old")
		src := server.source(t, nil)
		lease, entries := sftpClaimStart(t, src, "night", "one")
		server.put(t, "1a-one.md", "new")
		if left := src.Finish(ctx, lease, true, entries); len(left) != 0 {
			t.Fatalf("Finish left %+v", left)
		}
		server.wantFiles(t, "/prompts/1a-one.md=new")
	})
}

// The new prompt of the name runs, and the one that did not run is kept.
func TestSFTPClaimSetsAReplacedPromptAside(t *testing.T) {
	ctx := context.Background()
	settle := map[string]func(t *testing.T, server *sftpClaimServer, src *sftpSource, lease sourceLease, entries []sourceEntry){
		"Begin": func(t *testing.T, server *sftpClaimServer, _ *sftpSource, _ sourceLease, _ []sourceEntry) {
			_, err := server.source(t, nil).Begin(ctx, sourceStart{Token: "next", Instance: "one"})
			must(t, err)
		},
		"Finish": func(t *testing.T, _ *sftpClaimServer, src *sftpSource, lease sourceLease, entries []sourceEntry) {
			if left := src.Finish(ctx, lease, false, entries); len(left) != 0 {
				t.Fatalf("Finish left %+v", left)
			}
		},
		"releasePart": func(t *testing.T, _ *sftpClaimServer, src *sftpSource, lease sourceLease, entries []sourceEntry) {
			if left := src.releasePart(ctx, lease, entries); len(left) != 0 {
				t.Fatalf("releasePart left %+v", left)
			}
		},
	}
	for name, end := range settle {
		t.Run(name, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-one.md", "old")
			src := server.source(t, nil)
			lease, entries := sftpClaimStart(t, src, "night", "one")
			server.put(t, "1a-one.md", "new")
			end(t, server, src, lease, entries)
			server.wantFiles(t, "/prompts/1a-one.md=new", "/prompts/.nightagent/replaced/night/1a-one.md=old")
			sftpClaimWantList(t, src, "1a-one.md")
		})
	}
}

func TestSFTPClaimThatIsGoneIsDone(t *testing.T) {
	ctx := context.Background()
	for _, committed := range []bool{true, false} {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "1")
		src := server.source(t, nil)
		lease, entries := sftpClaimStart(t, src, "night", "one")
		server.do(t, func(conn *sftpConn) { must(t, conn.Remove(sftpClaimPath("one", "night", "drop", "1a-one.md"))) })
		for range 2 { // The second Finish finds no folder either.
			if left := src.Finish(ctx, lease, committed, entries); len(left) != 0 {
				t.Fatalf("committed %t: Finish left %+v", committed, left)
			}
		}
		if left := src.releasePart(ctx, lease, entries); len(left) != 0 {
			t.Fatalf("releasePart left %+v", left)
		}
		_, err := src.Begin(ctx, sftpClaimRan("next", "one", "night", "1a-one.md=1"))
		must(t, err)
		server.wantFiles(t)
	}
}

// A start that gave up a chain could not release it, and then its run was made
// without that chain: the prompt did not run, so Finish must not remove it.
func TestSFTPClaimThatDidNotRunComesBackAtFinish(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1", "1b-two.md", "2")
	src := server.source(t, nil)
	lease, entries := sftpClaimStart(t, src, "night", "one")
	server.hook(func(method, _, _ string) error {
		if method == "Rename" {
			return sftp.ErrSSHFxPermissionDenied
		}
		return nil
	}, nil)
	if left := src.releasePart(ctx, lease, entries[1:]); len(left) != 1 || left[0].Name != "1b-two.md" || left[0].Why != "claim_kept" || !errors.Is(left[0].Err, os.ErrPermission) {
		t.Fatalf("releasePart left %+v", left)
	}
	server.hook(nil, nil)
	if left := src.Finish(ctx, lease, true, entries[:1]); len(left) != 0 {
		t.Fatalf("Finish left %+v", left)
	}
	server.wantFiles(t, "/prompts/1b-two.md=2")
}

// Somebody wrote into the claimed file itself after the run took it.
func TestSFTPClaimThatChangedIsNotRemoved(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1", "1b-two.md", "2")
	src := server.source(t, nil)
	lease, entries := sftpClaimStart(t, src, "night", "one")
	server.do(t, func(conn *sftpConn) {
		sftpTestPut(t, conn, sftpClaimPath("one", "night", "drop", "1a-one.md"), "a longer text")
	})
	left := src.Finish(ctx, lease, true, entries)
	if len(left) != 1 || left[0].Name != "1a-one.md" || left[0].Why != "changed" || !errors.Is(left[0].Err, errTakenChanged) {
		t.Fatalf("Finish left %+v", left)
	}
	server.wantFiles(t, "/prompts/1a-one.md=a longer text")
}

// A prompt that cannot be removed after its run stays claimed, so it is held,
// and the next start removes it.
func TestSFTPClaimThatCannotBeRemovedStaysHeld(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1")
	src := server.source(t, nil)
	lease, entries := sftpClaimStart(t, src, "night", "one")
	server.hook(func(method, _, _ string) error {
		if method == "Remove" || method == "Rmdir" {
			return sftp.ErrSSHFxPermissionDenied
		}
		return nil
	}, nil)
	if left := src.Finish(ctx, lease, true, entries); len(left) != 1 || left[0].Why != "not_removed" {
		t.Fatalf("Finish left %+v", left)
	}
	_, err := src.Begin(ctx, sftpClaimRan("next", "one", "night", "1a-one.md=1"))
	must(t, err)
	listed := sftpClaimWantList(t, src, "1a-one.md*")
	if listed[0].HeldBy != "" {
		t.Fatalf("an own claim is held by %q", listed[0].HeldBy)
	}
	server.hook(nil, nil)
	_, err = src.Begin(ctx, sftpClaimRan("later", "one", "night", "1a-one.md=1"))
	must(t, err)
	server.wantFiles(t)
}

// Finish cannot reach the server at all: every prompt of the run is named.
func TestSFTPClaimFinishWithoutAServer(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1", "1b-two.md", "2")
	src := server.source(t, nil)
	lease, entries := sftpClaimStart(t, src, "night", "one")
	server.RefuseConnFrom.Store(1)
	server.Drop()
	left := src.Finish(ctx, lease, true, entries)
	if len(left) != 2 || left[0].Why != "not_removed" || left[1].Err == nil {
		t.Fatalf("Finish left %+v", left)
	}
	server.RefuseConnFrom.Store(0)
	server.wantFiles(t, sftpClaimPath("one", "night", "drop", "1a-one.md")+"=1", sftpClaimPath("one", "night", "drop", "1b-two.md")+"=2")
}

// A source that leaves its prompts where they are gives every claim back.
func TestSFTPClaimOfAKeptPromptGoesBack(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1")
	src := server.source(t, func(config *sourceConfig) { config.Snapshot = "keep" })
	lease, err := src.Begin(ctx, sourceStart{Token: "night", Instance: "one"})
	must(t, err)
	// The engine claims nothing in this mode.
	if left := src.Finish(ctx, lease, true, sftpClaimRead(t, src)); len(left) != 0 {
		t.Fatalf("Finish left %+v", left)
	}
	server.wantFiles(t, "/prompts/1a-one.md=1")
	lease, entries := sftpClaimStart(t, src, "second", "one")
	if left := src.Finish(ctx, lease, true, entries); len(left) != 0 {
		t.Fatalf("Finish left %+v", left)
	}
	server.wantFiles(t, "/prompts/1a-one.md=1")
}

// What is in the claims folder and is not of NightAgent's making stays.
func TestSFTPClaimLeavesForeignFilesAlone(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.do(t, func(conn *sftpConn) {
		must(t, conn.MkdirAll("/prompts/.nightagent/claims/one/night.drop/folder"))
		must(t, conn.MkdirAll("/prompts/.nightagent/claims/one/no-source"))
		sftpTestPut(t, conn, "/prompts/.nightagent/claims/one/night.drop/.hidden", "h")
		sftpTestPut(t, conn, "/prompts/.nightagent/claims/one/no-source/1a-x.md", "x")
		sftpTestPut(t, conn, "/prompts/.nightagent/claims/one/note.txt", "n")
	})
	before := server.names(t, "/prompts")
	src := server.source(t, nil)
	_, err := src.Begin(ctx, sourceStart{Token: "next", Instance: "one"})
	must(t, err)
	if after := server.names(t, "/prompts"); !slices.Equal(after, before) || len(after) != 10 {
		t.Fatalf("files before:\n%s\nafter:\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
	}
	sftpClaimWantList(t, src, "")
}
