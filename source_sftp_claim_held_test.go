package main

import (
	"context"
	"errors"
	"os"
	"path"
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

// The server can list a claimed prompt with the password in its name. The errors
// of a read of it do not repeat that, and a prompt that is gone stays known as gone.
func TestSFTPClaimReadHidesThePassword(t *testing.T) {
	server := startSFTPClaimServer(t)
	password := sftpTestPassword(t)
	server.SetPassword(password)
	name := "1a-" + password + ".md"
	claim := sftpClaimPath("two", "night", "drop", name)
	server.do(t, func(conn *sftpConn) {
		must(t, conn.MkdirAll(path.Dir(claim)))
		sftpTestPut(t, conn, claim, "1")
	})
	open := func() *sftpSource {
		return server.source(t, func(config *sourceConfig) {
			config.Fields["auth"], config.Fields["password"], config.Fields["key_file"] = "password", password, ""
		})
	}
	src := open()
	for _, test := range []struct {
		what, method, name string
		answer, want       error
	}{
		{"its folder is gone", "Lstat", path.Dir(claim), sftp.ErrSSHFxNoSuchFile, errPromptGone},
		{"the file is gone", "Lstat", claim, sftp.ErrSSHFxNoSuchFile, errPromptGone},
		{"the open is refused", "Open", claim, sftp.ErrSSHFxPermissionDenied, os.ErrPermission},
	} {
		server.onLook(func(method, name string) error {
			if method == test.method && name == test.name {
				return test.answer
			}
			return nil
		})
		_, _, err := src.Read(context.Background(), sourceEntry{Name: name})
		if !errors.Is(err, test.want) || sftpHolds(err.Error(), password) {
			t.Errorf("%s: %v", test.what, err)
		}
	}
	server.onLook(nil)
	if raw, _, err := src.Read(context.Background(), sourceEntry{Name: name}); err != nil || string(raw) != "1" {
		t.Errorf("Read = %q, %v", raw, err)
	}

	// A password that is only a word of NightAgent's own text hides nothing.
	password = "read"
	server.SetPassword(password)
	claim = sftpClaimPath("two", "night", "drop", "1a-one.md")
	server.do(t, func(conn *sftpConn) { sftpTestPut(t, conn, claim, "1") })
	server.onLook(func(method, name string) error {
		if method == "Open" && name == claim {
			return sftp.ErrSSHFxPermissionDenied
		}
		return nil
	})
	_, _, err := open().Read(context.Background(), sourceEntry{Name: "1a-one.md"})
	if !errors.Is(err, os.ErrPermission) || !strings.HasPrefix(err.Error(), "1a-one.md cannot be read: ") {
		t.Errorf("the password is a word of the text: %v", err)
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
// without an end cannot fill the memory. What is cut off may be the first step of
// a chain that another NightAgent has, so the source lists nothing and no start
// takes a later step.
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
			sftpClaimWantNoList(t, src)
			if _, _, err = src.Read(ctx, sourceEntry{Name: "1b-missing.md"}); err == nil || errors.Is(err, errPromptGone) {
				t.Fatalf("a prompt that may be claimed: %v", err)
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
		sftpClaimWantNoList(t, server.source(t, nil))
		server.mu.Lock()
		defer server.mu.Unlock()
		if asked == 0 || asked > 2*sftpClaimFoldersMost {
			t.Fatalf("%d folders were listed", asked)
		}
	})
}

// sftpClaimWantNoList wants the refusal to list with only a part of the claims.
func sftpClaimWantNoList(t *testing.T, src *sftpSource) {
	t.Helper()
	listed, err := src.List(context.Background())
	if err == nil || len(listed) != 0 || !strings.Contains(err.Error(), "the claims of other NightAgents on this server cannot be read completely") || !strings.Contains(err.Error(), "so nothing is started from this source") {
		t.Fatalf("listed %q, %v", sftpClaimNames(listed), err)
	}
}

// Claims that may not be read can hold the first step of a chain.
func TestSFTPClaimsWithoutPermissionStopTheList(t *testing.T) {
	const claims = "/prompts/.nightagent/claims"
	for _, readOnly := range []bool{false, true} {
		for _, denied := range []string{"Lstat " + claims, "List " + claims, "List " + claims + "/one", "List " + claims + "/one/night.drop"} {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-one.md", "1")
			sftpClaimStart(t, server.source(t, nil), "night", "one")
			server.put(t, "2a-two.md", "2")
			src := server.source(t, func(config *sourceConfig) {
				if config.ReadOnly = readOnly; readOnly {
					config.Snapshot = "keep"
				}
			})
			server.onLook(func(method, name string) error {
				if method+" "+name == denied {
					return sftp.ErrSSHFxPermissionDenied
				}
				return nil
			})
			sftpClaimWantNoList(t, src)
			server.onLook(nil)
			sftpClaimWantList(t, src, "1a-one.md* 2a-two.md")
		}
	}
}
