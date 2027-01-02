package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// A claimed file that ran and only waits for its rest has a mark at the end of its
// name (source_sftp_mark.go), so it is a claim for nobody.

const sftpMarkNext = "2a-next.md"

// sftpMarkClaim is the claimed file of these tests, and with the mark after Finish.
var (
	sftpMarkClaim  = sftpClaimPath("one", "night", "drop", sftpYoungName)
	sftpMarkedFile = sftpMarkClaim + ".ran"
)

// sftpMarkStart takes a prompt that was written a minute ago, so its claimed file
// has not rested when the run is saved.
func sftpMarkStart(t *testing.T, name, text string) (*sftpClaimServer, *sftpSource, sourceLease, []sourceEntry) {
	t.Helper()
	restFor(t, 10*time.Minute)
	server := startSFTPClaimServer(t)
	server.put(t, name, text)
	server.showTime("/prompts/"+name, time.Now().Add(-time.Minute))
	src := server.source(t, nil)
	lease, entries := sftpClaimStart(t, src, "night", "one")
	return server, src, lease, entries
}

// sftpMarkFinished is sftpMarkStart with the Finish of its saved run.
func sftpMarkFinished(t *testing.T) (*sftpClaimServer, *sftpSource) {
	t.Helper()
	server, src, lease, entries := sftpMarkStart(t, sftpYoungName, "1")
	wantLeft(t, src.Finish(context.Background(), lease, true, entries))
	return server, src
}

// Nobody can add a prompt again that has just run.
func TestSFTPIdentityMarkIsNoWaitingPrompt(t *testing.T) {
	ctx := context.Background()
	server, src := sftpMarkFinished(t)
	sftpClaimWantList(t, src, "")
	server.wantFiles(t, sftpMarkedFile+"=1")
	e := withSources(t, src.settings, src)
	items, err := e.waitingFiles(ctx, "drop")
	must(t, err)
	if len(items) != 0 {
		t.Errorf("the waiting list has %+v", items)
	}
	if raw, _, err := e.readWaiting(ctx, "drop", sftpYoungName); !errors.Is(err, errPromptGone) {
		t.Errorf("the prompt can be added: %q, %v", raw, err)
	}
	prompts, err := scanSourcePrompts(ctx, src.settings, src)
	must(t, err)
	if len(prompts) != 0 {
		t.Errorf("an import has %+v", prompts)
	}
}

// The file holds back neither the next step of its chain nor a new prompt of its
// name, for nobody, also when its own NightAgent never comes back.
func TestSFTPIdentityMarkHoldsNothingBack(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		what, instance string
		change         func(*sourceConfig)
	}{
		{"another NightAgent", "two", nil},
		{"another source of this NightAgent", "one", func(config *sourceConfig) { config.ID = "other" }},
	} {
		t.Run(test.what, func(t *testing.T) {
			server, _ := sftpMarkFinished(t)
			src := server.source(t, test.change)
			server.put(t, sftpMarkNext, "2")
			sftpClaimWantList(t, src, sftpMarkNext)
			lease, entries := sftpClaimStart(t, src, "later", test.instance)
			if names := sftpClaimNames(entries); names != sftpMarkNext {
				t.Fatalf("took %q", names)
			}
			wantLeft(t, src.Finish(ctx, lease, true, entries))
			server.put(t, sftpYoungName, "new")
			lease, entries = sftpClaimStart(t, src, "last", test.instance)
			if names := sftpClaimNames(entries); names != sftpYoungName {
				t.Fatalf("took %q", names)
			}
			wantLeft(t, src.Finish(ctx, lease, true, entries))
			server.wantFiles(t, sftpMarkedFile+"=1")
		})
	}
	t.Run("the source is read only now", func(t *testing.T) {
		server, _ := sftpMarkFinished(t)
		server.put(t, sftpMarkNext, "2")
		sftpClaimWantList(t, server.source(t, func(config *sourceConfig) { config.ReadOnly = true }), sftpMarkNext)
	})
}

// The next Begin decides about the marked file as about the prompt that it was.
func TestSFTPIdentityMarkAtBegin(t *testing.T) {
	ctx := context.Background()
	const back, aside = "/prompts/" + sftpYoungName, "/prompts/.nightagent/replaced/night/" + sftpYoungName
	for _, test := range []struct {
		what, ran string
		before    func(t *testing.T, server *sftpClaimServer)
		left      []string
		want      []string
	}{
		{"it rested", "=1", func(_ *testing.T, server *sftpClaimServer) {
			server.showTime(sftpMarkedFile, time.Now().Add(-11*time.Minute))
		}, nil, nil},
		{"it did not rest", "=1", func(*testing.T, *sftpClaimServer) {}, nil, []string{sftpMarkedFile + "=1"}},
		{"its text changed", "=1", func(t *testing.T, server *sftpClaimServer) {
			server.upload(t, sftpMarkedFile, "1 and the rest")
		}, nil, []string{back + "=1 and the rest"}},
		{"its text changed, and a new one is there", "=1", func(t *testing.T, server *sftpClaimServer) {
			server.upload(t, sftpMarkedFile, "1 and the rest")
			server.put(t, sftpYoungName, "new")
		}, []string{sftpYoungName + " set_aside"}, []string{back + "=new", aside + "=1 and the rest"}},
		{"the run did not record its text", "", func(*testing.T, *sftpClaimServer) {},
			[]string{sftpYoungName + " set_aside"}, []string{aside + "=1"}},
	} {
		t.Run(test.what, func(t *testing.T) {
			server, _ := sftpMarkFinished(t)
			server.wantFiles(t, sftpMarkedFile+"=1")
			test.before(t, server)
			src := server.source(t, nil)
			lease, err := src.Begin(ctx, sftpClaimRanAt(time.Hour, "next", "one", "night", sftpYoungName+test.ran))
			must(t, err)
			wantLeft(t, src.Finish(ctx, lease, false, nil), test.left...)
			server.wantFiles(t, test.want...)
		})
	}
}

// The mark says that a text of the file ran, also when the history of that run is
// gone. So the file never goes back to the folder, where it would run again. One
// without the mark has no such sign, and goes back as before.
func TestSFTPIdentityMarkWithoutItsRun(t *testing.T) {
	ctx := context.Background()
	const aside = "/prompts/.nightagent/replaced/night/" + sftpYoungName
	for what, text := range map[string]string{"small": "1", "large": strings.Repeat("1", sftpSettleSmall+1)} {
		t.Run(what, func(t *testing.T) {
			server, _ := sftpMarkFinished(t)
			server.upload(t, sftpMarkedFile, text)
			server.put(t, strings.TrimPrefix(sftpClaimPath("one", "night", "drop", sftpMarkNext), "/prompts/"), "2")
			src := server.source(t, nil)
			lease, entries := sftpClaimStart(t, src, "next", "one")
			if names := sftpClaimNames(entries); names != sftpMarkNext {
				t.Errorf("took %q", names)
			}
			left := src.Finish(ctx, lease, true, entries)
			wantLeft(t, left, sftpYoungName+" set_aside")
			if len(left) == 1 && !strings.Contains(left[0].Err.Error(), ".nightagent/replaced/night") {
				t.Errorf("the report says %q", left[0].Err)
			}
			server.wantFiles(t, aside+"="+text)
		})
	}
}

// After a crash between the save of the run and its Finish, Begin gives the mark.
func TestSFTPIdentityMarkAfterACrash(t *testing.T) {
	ctx := context.Background()
	for what, text := range map[string]string{"small": "1", "large": strings.Repeat("1", sftpSettleSmall+1)} {
		t.Run(what, func(t *testing.T) {
			server, _, _, _ := sftpMarkStart(t, sftpYoungName, text)
			src := server.source(t, nil)
			start := sftpClaimRanAt(0, "next", "one", "night", sftpYoungName+"="+text)
			lease, err := src.Begin(ctx, start)
			must(t, err)
			wantLeft(t, src.Finish(ctx, lease, false, nil))
			server.wantFiles(t, sftpMarkedFile+"="+text)
			sftpClaimWantList(t, server.source(t, nil), "")
			server.showTime(sftpMarkedFile, time.Now().Add(-11*time.Minute))
			_, err = src.Begin(ctx, start)
			must(t, err)
			server.wantFiles(t)
		})
	}
}

// The connection ends just before or just after the rename that gives the mark.
// The file is in one of the two places, and the next Begin finds it in both.
func TestSFTPIdentityMarkLostConnection(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		what   string
		moved  bool // the rename was done
		finish bool // in Finish, and not in Begin
		want   string
	}{
		{"before the rename in Finish", false, true, sftpMarkClaim},
		{"after the rename in Finish", true, true, sftpMarkedFile},
		{"before the rename in Begin", false, false, sftpMarkClaim},
		{"after the rename in Begin", true, false, sftpMarkedFile},
	} {
		t.Run(test.what, func(t *testing.T) {
			server, src, lease, entries := sftpMarkStart(t, sftpYoungName, "1")
			start := sftpClaimRanAt(0, "next", "one", "night", sftpYoungName+"=1")
			drops := 0
			drop := func(_, _, to string) error {
				if to != sftpMarkedFile {
					return nil
				}
				drops++
				server.Drop()
				return sftp.ErrSSHFxConnectionLost
			}
			if test.moved {
				server.hook(nil, drop)
			} else {
				server.hook(drop, nil)
			}
			if test.finish {
				wantLeft(t, src.Finish(ctx, lease, true, entries))
			} else {
				_, err := server.source(t, nil).Begin(ctx, start)
				must(t, err)
			}
			server.hook(nil, nil)
			if drops != 1 {
				t.Fatalf("the connection ended %d times", drops)
			}
			server.wantFiles(t, test.want+"=1")
			_, err := server.source(t, nil).Begin(ctx, start)
			must(t, err)
			server.wantFiles(t, sftpMarkedFile+"=1")
			server.showTime(sftpMarkedFile, time.Now().Add(-11*time.Minute))
			_, err = server.source(t, nil).Begin(ctx, start)
			must(t, err)
			server.wantFiles(t)
		})
	}
}

// The mark is one atomic rename where the server has it: OpenSSH does the plain one
// as link and unlink, and a cut between them leaves both names.
func TestSFTPIdentityMarkIsOneRename(t *testing.T) {
	for _, want := range []string{"PosixRename", "Rename"} {
		t.Run(want, func(t *testing.T) {
			if want == "Rename" {
				sftpProbeNoRename(t)
			}
			server, src, lease, entries := sftpMarkStart(t, sftpYoungName, "1")
			var sent []string
			server.hook(func(method, _, to string) error {
				if to == sftpMarkedFile {
					sent = append(sent, method)
				}
				return nil
			}, nil)
			wantLeft(t, src.Finish(context.Background(), lease, true, entries))
			server.hook(nil, nil)
			if got := strings.Join(sent, " "); got != want {
				t.Errorf("the mark was sent as %q, want %q", got, want)
			}
			server.wantFiles(t, sftpMarkedFile+"=1")
		})
	}
}

// Without its mark the file is held as every claim is: nothing is lost, nothing
// runs twice, and no report speaks of it.
func TestSFTPIdentityMarkRefused(t *testing.T) {
	ctx := context.Background()
	long := "1a-" + strings.Repeat("x", sftpNameBytes-len("1a-.md")) + ".md"
	for what, name := range map[string]string{"by the server": sftpYoungName, "for the length of the name": long} {
		t.Run(what, func(t *testing.T) {
			server, src, lease, entries := sftpMarkStart(t, name, "1")
			claim := sftpClaimPath("one", "night", "drop", name)
			refused := 0
			server.hook(func(method, _, to string) error {
				if to == claim+".ran" {
					refused++
					return sftp.ErrSSHFxPermissionDenied
				}
				return nil
			}, nil)
			wantLeft(t, src.Finish(ctx, lease, true, entries))
			sftpClaimWantList(t, src, name+"*")
			start := sftpClaimRanAt(0, "next", "one", "night", name+"=1")
			lease, err := src.Begin(ctx, start)
			must(t, err)
			wantLeft(t, src.Finish(ctx, lease, false, nil))
			server.wantFiles(t, claim+"=1")
			if want := map[bool]int{true: 2}[name == sftpYoungName]; refused != want {
				t.Errorf("%d renames were refused, want %d", refused, want)
			}
			server.showTime(claim, time.Now().Add(-11*time.Minute))
			_, err = src.Begin(ctx, start)
			must(t, err)
			server.wantFiles(t)
		})
	}
}

// A release that does not know the mark gives a marked file back with its whole
// name, as it does with each name that its run does not have. There it is no prompt.
func TestSFTPIdentityMarkedFileInTheFolderIsNoPrompt(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, sftpYoungName+".ran", "1", sftpMarkNext, "2")
	src := server.source(t, nil)
	sftpClaimWantList(t, src, sftpMarkNext)
	lease, entries := sftpClaimStart(t, src, "night", "one")
	wantLeft(t, src.Finish(context.Background(), lease, true, entries))
	server.wantFiles(t, "/prompts/"+sftpYoungName+".ran=1")
}

// The text of the original of a copy was not known at the claim. Finish says so,
// because nothing else would show that the file waits for the next start.
func TestSFTPIdentityUnreadOriginalIsNamed(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, sftpYoungName, "the text")
	src, lease, entries := sftpQuietBegin(t, server)
	entries[0].Copied, entries[0].Digest = true, ""
	lost, err := src.Claim(ctx, lease, entries)
	if err != nil || len(lost) != 0 {
		t.Fatalf("Claim lost %+v, %v", lost, err)
	}
	left := src.Finish(ctx, lease, true, entries)
	wantLeft(t, left, sftpYoungName+" claim_kept")
	if text := left[0].Err.Error(); !strings.Contains(text, "its text was not known") || !strings.Contains(text, "the next start compares it") {
		t.Errorf("the report says %q", text)
	}
	server.wantFiles(t, sftpMarkClaim+"=the text")
}

// Only the whole mark behind the name of a prompt is one.
func TestSFTPIdentityMarkNames(t *testing.T) {
	for file, want := range map[string]string{
		"1a-x.md": "1a-x.md", "1a-x.md.ran": "1a-x.md", "1a-x.ran": "1a-x.ran", "1a-x.ran.md": "1a-x.ran.md", "1a-x.md.ran.ran": "1a-x.md.ran.ran",
	} {
		if got := sftpPromptOf(file); got != want {
			t.Errorf("%s is the file of %q, want %q", file, got, want)
		}
	}
}
