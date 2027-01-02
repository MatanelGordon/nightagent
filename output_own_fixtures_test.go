package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tellingHarness is the fake harness behind a line in $OUTPUT_SEEN with the
// folder for new files and the folders of --add-dir that it was given.
// $ON_HARNESS runs before the fake harness does.
const tellingHarness = `#!/bin/sh
seen="dir=${NIGHTAGENT_OUTPUT_DIR-}"
[ -n "${NIGHTAGENT_OUTPUT_DIR+set}" ] || seen=unset
before=
for arg do
	[ "$before" = --add-dir ] && seen="$seen pass=$arg"
	before=$arg
done
printf '%s\n' "$seen" >> "$OUTPUT_SEEN"
eval "$ON_HARNESS"
exec "$FAKE_HARNESS" "$@"
`

// ownStep is a step whose attempts a test begins one by one, and the folder
// that harness.output_dir names.
type ownStep struct {
	s    *settings
	e    *engine
	j    job
	base string
}

// tellingSettings have the harness of tellingHarness with this file name, and
// an output_dir that exists.
func tellingSettings(t *testing.T, name string, extra func(config)) *settings {
	t.Helper()
	cwd, err := os.Getwd()
	must(t, err)
	t.Setenv("FAKE_HARNESS", filepath.Join(cwd, "build", "fake-claude"))
	t.Setenv("OUTPUT_SEEN", filepath.Join(t.TempDir(), "seen"))
	t.Setenv("ON_HARNESS", "")
	harness, base := filepath.Join(t.TempDir(), name), t.TempDir()
	must(t, os.WriteFile(harness, []byte(tellingHarness), 0700))
	return quietSettings(t, func(c config) {
		c["harness"]["command"] = []string{harness, "-p", "{prompt}"}
		c["harness"]["dir_args"] = []string{"--add-dir", "{dir}"}
		c["harness"]["output_dir"] = base
		c["folders"]["context"] = ""
		if extra != nil {
			extra(c)
		}
	})
}

// ownStepOf is the step of a prompt with this text, before its first attempt.
func ownStepOf(t *testing.T, raw string, extra func(config)) *ownStep {
	t.Helper()
	return ownStepIn(t, tellingSettings(t, "harness", extra), raw)
}

func ownStepIn(t *testing.T, s *settings, raw string) *ownStep {
	t.Helper()
	e, j := noteRun(t, s, raw)
	return &ownStep{s: s, e: e, j: j, base: outputDir(s)}
}

// attempt begins one attempt as the engine does, waits for its end and returns
// the step as run.json has it.
func (o *ownStep) attempt(t *testing.T) *step {
	t.Helper()
	locked(o.e, o.j.run, func(r *run) { o.e.launch(r, r.getStep(o.j.step), time.Now()) })
	freeWorkers(t, o.e)
	return o.saved(t)
}

func (o *ownStep) saved(t *testing.T) *step {
	t.Helper()
	var r run
	must(t, json.Unmarshal([]byte(savedStep(t, o.s, o.j)), &r))
	return r.getStep(o.j.step)
}

// set is a save of one setting of the harness that is in use at once.
func (o *ownStep) set(t *testing.T, key string, value any) {
	t.Helper()
	stored := cloneConfig(o.s.stored)
	stored["harness"][key] = value
	s, err := effective(o.s.file, stored)
	must(t, err)
	o.e.mu.Lock()
	defer o.e.mu.Unlock()
	o.s, o.e.s = s, s
}

// change changes the step, and run.json with it.
func (o *ownStep) change(t *testing.T, f func(p *step)) {
	t.Helper()
	locked(o.e, o.j.run, func(r *run) { f(r.getStep(o.j.step)); must(t, o.e.persist(r)) })
}

// restart ends the engine and starts another one, which reads run.json.
func (o *ownStep) restart(t *testing.T) {
	t.Helper()
	o.e.close()
	o.e = idleEngine(t, o.s)
}

func (o *ownStep) control(t *testing.T, action string) {
	t.Helper()
	locked(o.e, o.j.run, func(r *run) { must(t, o.e.control(r, r.getStep(o.j.step), action)) })
}

// given is what the harness was given in the session of the step.
func given(t *testing.T, p *step) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(os.Getenv("FAKE_CLAUDE_STATE"), p.Session))
	must(t, err)
	return string(b)
}

// seenByHarness has a line for each start of the harness.
func seenByHarness(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(os.Getenv("OUTPUT_SEEN"))
	if os.IsNotExist(err) {
		return nil
	}
	must(t, err)
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// lastSeen is the line of the last start of the harness.
func lastSeen(t *testing.T) string {
	t.Helper()
	seen := seenByHarness(t)
	if len(seen) == 0 {
		t.Fatal("the harness was not started")
	}
	return seen[len(seen)-1]
}

// lastNote is why the step is as it is.
func lastNote(p *step) string { return p.Events[len(p.Events)-1].Note }
