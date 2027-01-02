package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/pkg/sftp"
)

// Two NightAgents read the same prompts and claim them at the same moment. Each
// prompt must have one owner, and each chain as a whole.
func TestSFTPClaimRaceHasOneWinner(t *testing.T) {
	const rounds, chains, steps = 20, 10, 5
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	instances := []string{"one", "two"}
	sources := []*sftpSource{server.source(t, nil), server.source(t, nil)}
	wins := map[string]int{}
	for round := range rounds {
		var prompts []string
		for chain := range chains {
			for step := 1; step <= steps; step++ {
				name := fmt.Sprintf("%d%c-work.md", step, 'a'+chain)
				prompts = append(prompts, name, fmt.Sprintf("round %d %s", round, name))
			}
		}
		server.put(t, prompts...)
		leases := make([]sourceLease, len(sources))
		entries := make([][]sourceEntry, len(sources))
		for i, src := range sources {
			var err error
			leases[i], err = src.Begin(ctx, sourceStart{Token: fmt.Sprintf("night%d", round), Instance: instances[i]})
			must(t, err)
		}
		for i, src := range sources {
			if entries[i] = sftpClaimRead(t, src); len(entries[i]) != chains*steps {
				t.Fatalf("round %d: %s read %d prompts", round, instances[i], len(entries[i]))
			}
		}
		lost := make([][]sourceEntry, len(sources))
		errs := make([]error, len(sources))
		var group sync.WaitGroup
		begin := make(chan struct{})
		for i, src := range sources {
			group.Add(1)
			go func() {
				defer group.Done()
				<-begin
				lost[i], errs[i] = src.Claim(ctx, leases[i], entries[i])
			}()
		}
		close(begin)
		group.Wait()
		owner, chainOwner := map[string]string{}, map[string]string{}
		taken := make([][]sourceEntry, len(sources))
		for i := range sources {
			must(t, errs[i])
			for _, entry := range entries[i] {
				if slices.ContainsFunc(lost[i], func(item sourceEntry) bool { return item.Name == entry.Name }) {
					continue
				}
				taken[i] = append(taken[i], entry)
				chain := entry.Name[1:2]
				if owner[entry.Name] != "" || chainOwner[chain] != "" && chainOwner[chain] != instances[i] {
					t.Fatalf("round %d: %s has the owners %q and %s, its chain %q", round, entry.Name, owner[entry.Name], instances[i], chainOwner[chain])
				}
				owner[entry.Name], chainOwner[chain] = instances[i], instances[i]
				wins[instances[i]]++
			}
		}
		if len(owner) != chains*steps {
			t.Fatalf("round %d: %d of %d prompts have an owner", round, len(owner), chains*steps)
		}
		for i, src := range sources {
			if left := src.Finish(ctx, leases[i], true, taken[i]); len(left) != 0 {
				t.Fatalf("round %d: %s left %+v", round, instances[i], left)
			}
		}
		server.wantFiles(t)
	}
	t.Logf("prompts won: %v", wins)
}

func TestSFTPClaimKeepsAChainTogether(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1", "2a-two.md", "2", "1b-alone.md", "b")
	first, second := server.source(t, nil), server.source(t, nil)
	lease, err := second.Begin(ctx, sourceStart{Token: "late", Instance: "two"})
	must(t, err)
	entries := sftpClaimRead(t, second)
	// The other one got the first step after this start had read it.
	theirs, err := first.Begin(ctx, sourceStart{Token: "early", Instance: "one"})
	must(t, err)
	if lost, err := first.Claim(ctx, theirs, entries[:1]); err != nil || len(lost) != 0 {
		t.Fatalf("the first claim lost %+v, %v", lost, err)
	}
	lost, err := second.Claim(ctx, lease, entries)
	if names := sftpClaimNames(lost); err != nil || sftpClaimNames(entries) != "1a-one.md 1b-alone.md 2a-two.md" || names != "1a-one.md 2a-two.md" {
		t.Fatalf("of %q lost %q, %v", sftpClaimNames(entries), names, err)
	}
	server.wantFiles(t, sftpClaimPath("one", "early", "drop", "1a-one.md")+"=1", "/prompts/2a-two.md=2", sftpClaimPath("two", "late", "drop", "1b-alone.md")+"=b")
}

// A prompt that was replaced after the start read it did not run as it is now,
// also when its size and its second are the same.
func TestSFTPClaimChecksTheDigest(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "old text")
	src := server.source(t, nil)
	lease, err := src.Begin(ctx, sourceStart{Token: "night", Instance: "one"})
	must(t, err)
	entries := sftpClaimRead(t, src)
	server.put(t, "1a-one.md", "new text")
	server.do(t, func(conn *sftpConn) {
		info, err := conn.Lstat("/prompts/1a-one.md")
		must(t, err)
		entries[0].Version = sftpVersion(info) // as in the same second
	})
	lost, err := src.Claim(ctx, lease, entries)
	if !errors.Is(err, errSFTPBeingWritten) || len(lost) != 1 { // The start took nothing at all.
		t.Fatalf("lost %+v, %v", lost, err)
	}
	server.wantFiles(t, "/prompts/1a-one.md=new text")
	if left := src.Finish(ctx, lease, true, nil); len(left) != 0 {
		t.Fatalf("Finish left %+v", left)
	}
	server.wantFiles(t, "/prompts/1a-one.md=new text")
}

// The server renames the prompt and the connection ends before its answer.
func TestSFTPClaimSurvivesALostAnswer(t *testing.T) {
	ctx := context.Background()
	lose := func(t *testing.T) (*sftpClaimServer, *sftpSource, sourceLease, []sourceEntry) {
		t.Helper()
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "1", "2a-two.md", "2")
		src := server.source(t, nil)
		lease, err := src.Begin(ctx, sourceStart{Token: "night", Instance: "one"})
		must(t, err)
		entries := sftpClaimRead(t, src)
		server.hook(nil, func(method, _, _ string) error {
			if method == "PosixRename" {
				server.Drop()
			}
			return nil
		})
		if lost, err := src.Claim(ctx, lease, entries); err == nil {
			t.Fatalf("Claim worked and lost %+v", lost)
		}
		server.hook(nil, nil)
		server.wantFiles(t, sftpClaimPath("one", "night", "drop", "1a-one.md")+"=1", "/prompts/2a-two.md=2")
		return server, src, lease, entries
	}
	t.Run("Finish", func(t *testing.T) {
		server, src, lease, entries := lose(t)
		if left := src.Finish(ctx, lease, false, entries); len(left) != 0 {
			t.Fatalf("Finish left %+v", left)
		}
		server.wantFiles(t, "/prompts/1a-one.md=1", "/prompts/2a-two.md=2")
	})
	t.Run("Begin", func(t *testing.T) {
		server, _, _, _ := lose(t)
		_, err := server.source(t, nil).Begin(ctx, sourceStart{Token: "next", Instance: "one"})
		must(t, err)
		server.wantFiles(t, "/prompts/1a-one.md=1", "/prompts/2a-two.md=2")
	})
	t.Run("the same claim again", func(t *testing.T) {
		server, src, lease, entries := lose(t)
		lost, err := src.Claim(ctx, lease, entries)
		if err != nil || len(lost) != 0 {
			t.Fatalf("lost %+v, %v", lost, err)
		}
		server.wantFiles(t, sftpClaimPath("one", "night", "drop", "1a-one.md")+"=1", sftpClaimPath("one", "night", "drop", "2a-two.md")+"=2")
	})
	t.Run("the same claim again after a new prompt came", func(t *testing.T) {
		server, src, lease, entries := lose(t)
		server.put(t, "1a-one.md", "a new prompt")
		lost, err := src.Claim(ctx, lease, entries)
		if err != nil || len(lost) != 2 {
			t.Fatalf("lost %+v, %v", lost, err)
		}
		if left := src.Finish(ctx, lease, true, nil); len(left) != 0 {
			t.Fatalf("Finish left %+v", left)
		}
		server.wantFiles(t, "/prompts/1a-one.md=a new prompt", "/prompts/2a-two.md=2", "/prompts/.nightagent/replaced/night/1a-one.md=1")
	})
}

// Without posix-rename a claim is a plain rename, or is refused by claim_mode.
func TestSFTPClaimModes(t *testing.T) {
	ctx := context.Background()
	must(t, sftp.SetSFTPExtensions("hardlink@openssh.com"))
	t.Cleanup(func() {
		must(t, sftp.SetSFTPExtensions("hardlink@openssh.com", "posix-rename@openssh.com", "statvfs@openssh.com"))
	})
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1")
	atomic := server.source(t, func(config *sourceConfig) { config.Fields["claim_mode"] = "atomic" })
	lease, err := atomic.Begin(ctx, sourceStart{Token: "strict", Instance: "one"})
	must(t, err)
	entries := sftpClaimRead(t, atomic)
	if _, err = atomic.Claim(ctx, lease, entries); !errors.Is(err, errSFTPNotAtomic) {
		t.Fatalf("Claim = %v, want the refusal of claim_mode", err)
	}
	if left := atomic.Finish(ctx, lease, false, entries); len(left) != 0 {
		t.Fatalf("Finish left %+v", left)
	}
	server.wantFiles(t, "/prompts/1a-one.md=1")

	src := server.source(t, nil)
	lease, entries = sftpClaimStart(t, src, "night", "two")
	server.wantFiles(t, sftpClaimPath("two", "night", "drop", "1a-one.md")+"=1")
	if left := src.Finish(ctx, lease, true, entries); len(left) != 0 {
		t.Fatalf("Finish left %+v", left)
	}
	server.wantFiles(t)
}

// A link in the place of a folder of NightAgent could lead anywhere.
func TestSFTPClaimRefusesLinkedFolders(t *testing.T) {
	ctx := context.Background()
	folders := []string{"/prompts/.nightagent", "/prompts/.nightagent/claims", "/prompts/.nightagent/claims/one", "/prompts/.nightagent/claims/one/night.drop"}
	for i, link := range folders {
		t.Run(link, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-one.md", "1")
			server.do(t, func(conn *sftpConn) {
				must(t, conn.Mkdir("/elsewhere"))
				sftpTestPut(t, conn, "/elsewhere/2a-theirs.md", "not ours")
				for _, folder := range folders[:i] {
					must(t, conn.Mkdir(folder))
				}
				must(t, conn.Symlink("/elsewhere", link))
			})
			src := server.source(t, nil)
			lease, err := src.Begin(ctx, sourceStart{Token: "night", Instance: "one"})
			if err == nil {
				_, err = src.Claim(ctx, lease, sftpClaimRead(t, src))
			}
			if !errors.Is(err, errSFTPNotFolder) {
				t.Fatalf("error = %v, want the refused link", err)
			}
			if got := server.files(t, "/elsewhere"); !slices.Equal(got, []string{"/elsewhere/2a-theirs.md=not ours"}) {
				t.Fatalf("the target of the link has %q", got)
			}
			sftpClaimWantList(t, src, "1a-one.md")
		})
	}
}

// The server refuses the rename: the claim fails and the prompt stays.
func TestSFTPClaimThatIsRefusedTakesNothing(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1")
	src := server.source(t, nil)
	lease, err := src.Begin(ctx, sourceStart{Token: "night", Instance: "one"})
	must(t, err)
	entries := sftpClaimRead(t, src)
	server.hook(func(method, _, _ string) error {
		if strings.HasSuffix(method, "Rename") {
			return sftp.ErrSSHFxPermissionDenied
		}
		return nil
	}, nil)
	if _, err = src.Claim(ctx, lease, entries); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("Claim = %v, want the refusal", err)
	}
	if left := src.Finish(ctx, lease, false, entries); len(left) != 0 {
		t.Fatalf("Finish left %+v", left)
	}
	server.wantFiles(t, "/prompts/1a-one.md=1")
}
