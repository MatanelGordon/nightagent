package main

import (
	"context"
	"errors"
	"fmt"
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
