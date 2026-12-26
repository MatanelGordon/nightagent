package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"
)

func TestCrashRecovery(t *testing.T) {
	if file := os.Getenv("NIGHTAGENT_CRASH_TEST_CONFIG"); file != "" {
		s, err := loadSettings(file)
		must(t, err)
		e := engineFor(t, s)
		defer e.close()
		startTest(t, e)
		time.Sleep(20 * time.Second)
		return
	}
	dir := t.TempDir()
	gate, first, pidFile := filepath.Join(dir, "gate"), filepath.Join(dir, "first"), filepath.Join(dir, "pid")
	must(t, syscall.Mkfifo(gate, 0600))
	harness := filepath.Join(dir, "harness")
	script := "#!/bin/sh\necho $$ > '" + pidFile + "'\nif [ ! -e '" + first + "' ]; then touch '" + first + "'; echo '{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"crash-session\"}'; read value < '" + gate + "'; else case \" $* \" in *' --resume crash-session '*) ;; *) echo 'missing resume arguments' >&2; exit 97;; esac; fi\necho '{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"Done\"}'\n"
	must(t, os.WriteFile(harness, []byte(script), 0700))
	s := testSettings(t, func(c config) {
		c["report"]["url"] = ""
		c["harness"]["command"] = []string{harness, "{prompt}"}
	})
	prompts(t, s, map[string]string{"1a-recover.md": "---\nskip_report: true\n---\nResume after recovery"})
	config, err := yaml.Marshal(s.stored)
	must(t, err)
	must(t, atomic(s.file, config, 0600))
	executable, err := os.Executable()
	must(t, err)
	child := exec.Command(executable, "-test.run=^TestCrashRecovery$")
	child.Env = append(os.Environ(), "NIGHTAGENT_CRASH_TEST_CONFIG="+s.file)
	must(t, child.Start())
	collected := false
	defer func() {
		if !collected {
			child.Process.Kill()
			child.Wait()
		}
	}()
	var persisted run
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		entries, _ := filepath.Glob(filepath.Join(s.folder("results"), "*", ".state", "run.json"))
		if len(entries) == 1 {
			b, _ := os.ReadFile(entries[0])
			if json.Unmarshal(b, &persisted) == nil && len(persisted.Steps) == 1 && persisted.Steps[0].Status == "running" && persisted.Steps[0].Session != "" {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(persisted.Steps) != 1 || persisted.Steps[0].Session == "" {
		t.Fatal("child did not persist an active session")
	}
	must(t, child.Process.Kill())
	if err = child.Wait(); err == nil {
		t.Fatal("child did not crash")
	}
	rawPID, err := os.ReadFile(pidFile)
	must(t, err)
	harnessPID, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	must(t, err)
	if err = syscall.Kill(-harnessPID, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("kill held harness: %v", err)
	}
	collected = true
	e := engineFor(t, s)
	defer e.close()
	r := finish(t, e, persisted.ID, func(r *run) bool { return !r.Finished.IsZero() })
	p := r.Steps[0]
	if p.Status != "done" || p.Attempts != 2 || p.Session != persisted.Steps[0].Session {
		t.Fatalf("recovery did not resume: %+v", p)
	}
}

func TestProcessTimeout(t *testing.T) {
	s := testSettings(t, nil)
	args, err := commandArgs(s, prompt{Body: "[HANG]"}, "")
	must(t, err)
	// macOS takes a moment to check a program that was just built.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result := execute(ctx, args, s.path("."), os.Environ(), func(string) {}, func(string) {})
	if !errors.Is(result.err, context.DeadlineExceeded) || result.session == "" {
		t.Fatalf("expected an interrupted session, got %+v", result)
	}
}

func TestStopAfterAndRetry(t *testing.T) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	prompts(t, s, map[string]string{"1a-working.md": "---\nskip_report: true\n---\n[SLEEP:350ms] First", "2a-after.md": "---\nskip_report: true\n---\nSecond"})
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool { return r.Steps[0].Status == "running" })
	e.mu.Lock()
	r := e.getRun(id)
	// A recurring run: a step of a run of the chain would go on in the chain (engine_back_test.go).
	r.Stop, r.Origin = time.Now().Add(-time.Second), &origin{ScheduleID: "weekly"}
	e.mu.Unlock()
	result := finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() })
	if result.Steps[0].Status != "done" || result.Steps[1].Status != "not_started" {
		t.Fatalf("stop time applied incorrectly: %+v", result)
	}
	e.mu.Lock()
	err := e.control(r, r.Steps[1], "retry")
	e.mu.Unlock()
	must(t, err)
	result = finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() })
	if result.Steps[1].Status != "done" {
		t.Fatal("stopped step did not requeue")
	}
}

func TestStopAfterClosesRetryWindow(t *testing.T) {
	s := testSettings(t, func(c config) {
		c["report"]["url"] = ""
		c["budget"]["retry_minutes"] = 1.0
		c["budget"]["max_retries"] = 1
		c["budget"]["backoff"] = "1m"
	})
	prompts(t, s, map[string]string{
		"1a-budget.md": "[BUDGET:1] Wait for quota",
		"1b-failed.md": "[FAIL] Retry after failure",
	})
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool {
		return r.Steps[0].Status == "waiting_for_budget" && r.Steps[1].Status == "retrying"
	})
	e.mu.Lock()
	r := e.getRun(id)
	r.Stop = time.Now().Add(-time.Second)
	e.mu.Unlock()
	result := finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() })
	for _, p := range result.Steps {
		if p.Attempts != 1 || p.Status != "failed" || !strings.Contains(p.Events[len(p.Events)-1].Note, "Execution window closed") {
			t.Fatalf("retry escaped the execution window: %+v", p)
		}
	}
}
