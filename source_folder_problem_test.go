package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The status of a source and the answers about its prompts say what the
// connection test says. The error itself and the log keep the system's words.
func TestSourceFolderProblem(t *testing.T) {
	for _, byName := range []bool{false, true} {
		for _, c := range []struct {
			name   string
			breaks func(t *testing.T, root string)
			says   string // ROOT stands for the root folder
			is     error
		}{
			{"root is missing", func(t *testing.T, root string) { must(t, os.RemoveAll(root)) }, "ROOT does not exist. Check the path, and that the folder is mounted.", fs.ErrNotExist},
			{"inbox is missing", func(t *testing.T, root string) { must(t, os.Remove(filepath.Join(root, "inbox"))) }, "ROOT/inbox does not exist. Create it, or change the inbox.", fs.ErrNotExist},
			{"root is a file", func(t *testing.T, root string) { must(t, os.RemoveAll(root)); write(t, root, "") }, "ROOT is not a folder.", syscall.ENOTDIR},
		} {
			name := c.name
			if byName {
				name += ", by name"
			}
			t.Run(name, func(t *testing.T) {
				root := filepath.Join(t.TempDir(), "team")
				must(t, os.MkdirAll(filepath.Join(root, "inbox"), 0750))
				s := quietSettings(t, nil)
				s, err := effectiveWith(s.file, s.stored, s.contextSet, []map[string]any{{"id": "team", "kind": "folder", "path": root, "schedule_by_name": byName}})
				must(t, err)
				got := captureEvents(t)
				e := idleEngine(t, s)
				src := e.currentSources().byID["team"]
				c.breaks(t, root)
				want := strings.Replace(c.says, "ROOT", root, 1)

				if detail := src.Check(t.Context()).Checks; detail[len(detail)-1].Detail != want {
					t.Errorf("test says %q, want %q", detail[len(detail)-1].Detail, want)
				}
				_, err = src.List(t.Context())
				if !errors.Is(err, c.is) || err.Error() == want || !strings.HasPrefix(err.Error(), "open "+root) {
					t.Errorf("list error = %v", err)
				}
				for _, target := range []string{"/api/sources/team/prompts", "/api/queue/waiting?source=team"} {
					answer := send(e, http.MethodGet, target, "", nil)
					var body map[string]any
					must(t, json.Unmarshal(answer.Body.Bytes(), &body))
					if answer.Code != http.StatusServiceUnavailable || body["code"] != "source_unavailable" || body["error"] != want || body["retryable"] != true {
						t.Errorf("%s = %d, %v", target, answer.Code, body)
					}
				}
				if byName {
					e.mu.Lock()
					_, err = e.trigger("manual", time.Now())
					e.mu.Unlock()
					if err == nil {
						t.Fatal("a run started")
					}
					skipped := got.named("source.skipped")
					if len(skipped) != 1 || strings.Contains(fieldText(skipped[0].Data["err"]), "Check the path") || !strings.Contains(fieldText(skipped[0].Data["err"]), "open "+root) {
						t.Errorf("skipped = %+v", skipped)
					}
				}
				status := sourceHealthStatus(t, e, src.Config())
				if status["health"] != "down" || status["last_error"] != want {
					t.Errorf("status = %v, want last_error %q", status, want)
				}
				if start, _ := status["last_start"].(*sourceStartResult); byName && (start == nil || start.Error != want) {
					t.Errorf("last start = %+v", start)
				}
			})
		}
	}
}

// A lock that another NightAgent holds is no problem of the folder.
func TestSourceFolderLockedIsNoFolderProblem(t *testing.T) {
	root := t.TempDir()
	must(t, os.Mkdir(filepath.Join(root, "inbox"), 0750))
	s := quietSettings(t, nil)
	src, err := openFolderSource(sourceConfig{ID: "team", Kind: "folder", Enabled: true, ScheduleByName: true, Snapshot: "move", Fields: map[string]any{"path": root, "inbox": "inbox"}}, sourceEnv{Settings: s, StateDir: t.TempDir()})
	must(t, err)
	lock, err := lockFile(filepath.Join(root, "inbox", ".nightagent-claim.lock"))
	must(t, err)
	defer closeFolderLock(lock)
	_, err = src.Begin(context.Background(), sourceStart{Token: "a", Instance: "b"})
	if !errors.Is(err, syscall.EWOULDBLOCK) || sourceProblem(err) != err.Error() {
		t.Fatalf("locked inbox = %v, said as %q", err, sourceProblem(err))
	}
}

func TestSourceS3FieldHelp(t *testing.T) {
	kind, _ := sourceKindNamed("s3")
	for _, field := range kind.Fields {
		if !strings.HasSuffix(field.Help, ".") || len(strings.Fields(field.Help)) < 5 {
			t.Errorf("%s: help %q is no sentence", field.Key, field.Help)
		}
	}
}
