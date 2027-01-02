package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/pkg/sftp"
)

// A read-only instance takes no claim, but it must not run a later step of a
// chain that another one has claimed.
func TestSFTPClaimIsHeldForAReadOnlySource(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1")
	sftpClaimStart(t, server.source(t, nil), "night", "one")
	server.put(t, "2a-two.md", "2")
	before := server.files(t, "/prompts")
	src := server.source(t, func(config *sourceConfig) { config.ReadOnly, config.Snapshot = true, "keep" })
	listed := sftpClaimWantList(t, src, "1a-one.md* 2a-two.md")
	if free := unheldEntries(src.settings, listed); len(free) != 0 {
		t.Fatalf("free are %q", sftpClaimNames(free))
	}
	// The same NightAgent, from when it could still write, has to say so too.
	_, err := src.Begin(context.Background(), sourceStart{Token: "next", Instance: "one"})
	must(t, err)
	if listed = sftpClaimWantList(t, src, "1a-one.md* 2a-two.md"); !strings.Contains(listed[0].HeldBy, "read only") {
		t.Fatalf("held by %q", listed[0].HeldBy)
	}
	server.wantFiles(t, before...)
	if state := src.PoolState(); state.Write.Idle+state.Write.InUse != 0 {
		t.Fatalf("a read-only source opened a write connection: %+v", state.Write)
	}
}

// The source that is opened after a save of the settings has listed nothing.
func TestSFTPClaimIsReadByANewSource(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1")
	first := server.source(t, nil)
	lease, entries := sftpClaimStart(t, first, "night", "one")
	src := server.source(t, nil)
	if raw, _, err := src.Read(ctx, sourceEntry{Name: "1a-one.md"}); err != nil || string(raw) != "1" {
		t.Fatalf("Read = %q, %v", raw, err)
	}
	if _, _, err := src.Read(ctx, sourceEntry{Name: "1b-missing.md"}); !errors.Is(err, errPromptGone) {
		t.Fatalf("a missing prompt: %v", err)
	}
	// After the listing it knows the folder, which is gone once the run is made.
	sftpClaimWantList(t, src, "1a-one.md*")
	if left := first.Finish(ctx, lease, true, entries); len(left) != 0 {
		t.Fatalf("Finish left %+v", left)
	}
	if _, _, err := src.Read(ctx, entries[0]); !errors.Is(err, errPromptGone) {
		t.Fatalf("a prompt that ran: %v", err)
	}
}

// A prompt that is claimed or given back while the folder is listed is held, not
// missing: one of the two looks at the claims still shows it.
func TestSFTPClaimDuringAListingIsHeld(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1")
	sftpClaimStart(t, server.source(t, nil), "night", "one")
	server.put(t, "2a-two.md", "2")
	second := server.source(t, nil)
	for hidden := 1; hidden <= 2; hidden++ {
		looks := 0
		server.answerListing(func(folder string) sftp.ListerAt {
			if folder != "/prompts/.nightagent/claims" {
				return nil
			}
			if looks++; looks == hidden {
				return sftpHostileInfos{}
			}
			return nil
		})
		sftpClaimWantList(t, second, "1a-one.md* 2a-two.md")
	}
}

// The names and the sizes in the claims folder are the server's. A listing
// without an end cannot fill the memory. The own claims must be known, so a
// start fails; of the others only the mark is missing.
func TestSFTPClaimListingsAreCut(t *testing.T) {
	ctx := context.Background()
	const own, other = "/prompts/.nightagent/claims/one", "/prompts/.nightagent/claims/two"
	for name, size := range map[string]int64{"too many entries": sftpMaxEntries + 1, "too many bytes": 200000} {
		t.Run(name, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-one.md", "1")
			server.do(t, func(conn *sftpConn) {
				must(t, conn.MkdirAll(own+"/old.drop"))
				must(t, conn.MkdirAll(other+"/night.drop"))
			})
			cut := other + "/night.drop"
			server.answerListing(func(folder string) sftp.ListerAt {
				if folder == cut {
					return sftpHostileMany(size)
				}
				return nil
			})
			src := server.source(t, nil)
			_, err := src.Begin(ctx, sourceStart{Token: "next", Instance: "one"})
			must(t, err)
			sftpClaimWantList(t, src, "1a-one.md")
			if _, _, err = src.Read(ctx, sourceEntry{Name: "1b-missing.md"}); !errors.Is(err, errPromptGone) {
				t.Fatalf("a missing prompt: %v", err)
			}

			server.do(t, func(conn *sftpConn) { must(t, conn.MkdirAll(own+"/old.drop")) })
			server.mu.Lock()
			cut = own
			server.mu.Unlock()
			_, err = src.Begin(ctx, sourceStart{Token: "later", Instance: "one"})
			if err == nil || !strings.Contains(err.Error(), "claims") {
				t.Fatalf("Begin = %v, want a clear failure", err)
			}
			server.answerListing(nil)
			server.wantFiles(t, "/prompts/1a-one.md=1")
		})
	}
	t.Run("too many folders", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "1")
		server.do(t, func(conn *sftpConn) { must(t, conn.MkdirAll(other)) })
		asked := 0
		server.answerListing(func(folder string) sftp.ListerAt {
			if folder == other {
				var many sftpHostileInfos
				for i := range 1000 {
					many = append(many, sftpHostileInfo{name: strings.Repeat("a", i%50+1) + string(rune('a'+i/50)) + ".drop", mode: os.ModeDir | 0755})
				}
				return many
			}
			if strings.HasPrefix(folder, other) {
				asked++
			}
			return nil
		})
		sftpClaimWantList(t, server.source(t, nil), "1a-one.md")
		server.mu.Lock()
		defer server.mu.Unlock()
		if asked == 0 || asked > 2*sftpClaimFoldersMost {
			t.Fatalf("%d folders were listed", asked)
		}
	})
}
