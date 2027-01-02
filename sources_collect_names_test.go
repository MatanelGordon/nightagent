package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// refusingFiles is an SFTP source whose files of a prompt are refused. The real
// one has no files yet.
type refusingFiles struct {
	*sftpSource
	refused *filesError
}

func (r refusingFiles) underlyingSource() source { return r.sftpSource }

func (r refusingFiles) CopyFiles(context.Context, string, string, filesLimits) (*filesManifest, error) {
	return nil, r.refused
}

// The name of a prompt can hold the password. No report of a skipped source
// repeats it, whatever is wrong with the prompt.
func TestSourceCollectInvalidPromptHidesThePassword(t *testing.T) {
	for _, what := range []string{"invalid", "two of one step", "too long a name", "refused files"} {
		t.Run(what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			password := sftpTestPassword(t)
			server.SetPassword(password)
			src := server.source(t, func(config *sourceConfig) {
				config.Fields["auth"], config.Fields["password"], config.Fields["key_file"] = "password", password, ""
				config.ScheduleByName, config.Timeout = true, 10*time.Second
			})
			s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
			src.settings = s
			var used source = src
			switch what {
			case "invalid":
				server.put(t, "1b-"+password+".md", "")
			case "two of one step":
				server.put(t, "1b-"+password+".md", "one", "1b-other.md", "two")
			case "too long a name":
				server.put(t, "1b-"+password+strings.Repeat("x", 196-len(password)-6)+".md", "text")
			case "refused files":
				server.put(t, "1b-"+password+".md", "text")
				used = refusingFiles{src, &filesError{Why: "link", Path: password + "/link"}}
			}
			e := withSources(t, s, used)
			log := captureEvents(t)
			_, err := triggered(e, "manual")
			var failed *startError
			if !errors.As(err, &failed) || failed.Reason != "invalid_prompt" || failed.File == "" {
				t.Fatal("the start did not fail for the invalid prompt")
			}
			if sftpHolds(err.Error(), password) || sftpHolds(failed.File, password) {
				t.Fatal("the error has the password")
			}
			seen := append(append(log.named("source.skipped"), log.named("run.not_started")...), log.named("prompt.files_refused")...)
			if len(seen) == 0 || slices.ContainsFunc(seen, func(r record) bool { return sftpHolds(fmt.Sprintf("%+v", r), password) }) {
				t.Fatal("nothing was reported, or an event has the password")
			}
			if last := e.sourceStates["drop"].LastStart; last == nil || sftpHolds(fmt.Sprintf("%+v", *last), password) {
				t.Fatal("the state of the source has the password")
			}
		})
	}
}

// The same holds for a prompt that the server does not let NightAgent read, and its
// error can have the name too.
func TestSourceCollectRefusedReadHidesThePassword(t *testing.T) {
	server := startSFTPClaimServer(t)
	password := sftpTestPassword(t)
	server.SetPassword(password)
	name := "1b-" + password + ".md"
	server.put(t, name, "text")
	src := server.source(t, func(config *sourceConfig) {
		config.Fields["auth"], config.Fields["password"], config.Fields["key_file"] = "password", password, ""
		config.ScheduleByName, config.Timeout = true, 10*time.Second
	})
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	src.settings = s
	e := withSources(t, s, src)
	server.onLook(func(method, path string) error {
		if method == "Open" && strings.HasSuffix(path, name) {
			return os.ErrPermission
		}
		return nil
	})
	log := captureEvents(t)
	_, err := triggered(e, "manual")
	if err == nil || nothingToStart(err) || sftpHolds(err.Error(), password) {
		t.Fatal("the start did not fail, or the error has the password")
	}
	seen := append(log.named("source.skipped"), log.named("run.not_started")...)
	if len(seen) != 2 || sftpHolds(fmt.Sprintf("%+v", seen), password) {
		t.Fatalf("%d reports, or one has the password", len(seen))
	}
	if state := e.sourceStates["drop"]; state.LastStart == nil || state.LastError == "" || sftpHolds(fmt.Sprintf("%+v %+v", *state.LastStart, state), password) {
		t.Fatal("the state of the source has the password, or no error")
	}
}

// slowFinish is an SFTP source that does not answer at the end of a lease.
type slowFinish struct {
	*sftpSource
	wait chan struct{}
}

func (s slowFinish) underlyingSource() source { return s.sftpSource }

func (s slowFinish) Finish(context.Context, sourceLease, bool, []sourceEntry) []sourceLeft {
	<-s.wait
	return nil
}

func TestSourceFinishOutOfTimeHidesThePassword(t *testing.T) {
	least, grace := finishLeast, collectGrace
	finishLeast, collectGrace = time.Millisecond, time.Millisecond
	t.Cleanup(func() { finishLeast, collectGrace = least, grace })
	password := sftpTestPassword(t)
	wait := make(chan struct{})
	defer close(wait)
	src := &sftpSource{config: sourceConfig{ID: "drop", Kind: "sftp"}, target: sftpTarget{Password: password}}
	item := &sourceCollection{source: slowFinish{src, wait}, taken: []sourceEntry{{Name: "1b-" + password + ".md"}}}
	left := finishSource(item, true, true, nil)
	if len(left) != 1 || left[0].Why != "unreachable" || sftpHolds(left[0].Name, password) {
		t.Fatal("no report of the prompt, or it has the password")
	}
}
