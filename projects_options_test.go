package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func retriesOf(count int) *int { return &count }

// told is what one start of the harness got: its arguments, and the variables
// about folders and the project.
type told struct {
	args []string
	env  map[string]string
}

// after is the argument that follows flag, or "".
func (got told) after(flag string) string {
	if i := slices.Index(got.args, flag); i >= 0 && i+1 < len(got.args) {
		return got.args[i+1]
	}
	return ""
}

// toldHarness writes down what it got, and goes on as the harness before it.
const toldHarness = `#!/bin/sh
n=$(($(ls "$TOLD" | wc -l) + 1))
mkdir "$TOLD/$n"
for arg in "$@"; do printf '%s\0' "$arg"; done > "$TOLD/$n/args"
env | grep -E '^NIGHTAGENT_(FILES_DIR|CONTEXT_DIR|PROJECT|PROJECT_CONTEXT_DIR)=' > "$TOLD/$n/env"
exec "$TOLD_NEXT" "$@"
`

// toldConfig puts toldHarness in front of the harness of the settings.
func toldConfig(t *testing.T, extra func(config)) func(config) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "harness")
	must(t, os.WriteFile(path, []byte(toldHarness), 0700))
	t.Setenv("TOLD", t.TempDir())
	return func(c config) {
		t.Setenv("TOLD_NEXT", c["harness"]["command"].([]string)[0])
		c["harness"]["command"] = []string{path, "-p", "{prompt}"}
		if extra != nil {
			extra(c)
		}
	}
}

// tellings are what the harness got at each start, in order.
func tellings(t *testing.T) []told {
	t.Helper()
	var all []told
	for n := 1; ; n++ {
		folder := filepath.Join(os.Getenv("TOLD"), strconv.Itoa(n))
		raw, err := os.ReadFile(filepath.Join(folder, "args"))
		if os.IsNotExist(err) {
			return all
		}
		must(t, err)
		got := told{args: strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00"), env: map[string]string{}}
		raw, err = os.ReadFile(filepath.Join(folder, "env"))
		must(t, err)
		for line := range strings.Lines(string(raw)) {
			name, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "=")
			got.env[name] = value
		}
		all = append(all, got)
	}
}

func TestProjectDefaultsMerge(t *testing.T) {
	for name, test := range map[string]struct {
		prompt  overrides
		project projectDefaults
		want    overrides
	}{
		"nothing":                     {},
		"the project":                 {project: projectDefaults{Model: "p", Timeout: "1h", MaxRetries: retriesOf(3), ExtraArgs: []string{"-p"}}, want: overrides{Model: "p", Timeout: "1h", MaxRetries: retriesOf(3), ExtraArgs: []string{"-p"}}},
		"the prompt":                  {prompt: overrides{Model: "o", Timeout: "2h", MaxRetries: retriesOf(4), ExtraArgs: []string{"-o"}}, want: overrides{Model: "o", Timeout: "2h", MaxRetries: retriesOf(4), ExtraArgs: []string{"-o"}}},
		"the prompt over the project": {prompt: overrides{Model: "o", Timeout: "2h", MaxRetries: retriesOf(4), ExtraArgs: []string{"-o"}}, project: projectDefaults{Model: "p", Timeout: "1h", MaxRetries: retriesOf(3), ExtraArgs: []string{"-p"}}, want: overrides{Model: "o", Timeout: "2h", MaxRetries: retriesOf(4), ExtraArgs: []string{"-p", "-o"}}},
		"no retries of the project":   {project: projectDefaults{MaxRetries: retriesOf(0)}, want: overrides{MaxRetries: retriesOf(0)}},
		"no retries of the prompt":    {prompt: overrides{MaxRetries: retriesOf(0)}, project: projectDefaults{MaxRetries: retriesOf(3)}, want: overrides{MaxRetries: retriesOf(0)}},
		"no time":                     {project: projectDefaults{Timeout: "soon"}},
		"a time of zero":              {project: projectDefaults{Timeout: "0s"}},
		"a time below zero":           {project: projectDefaults{Timeout: "-1h"}},
		"retries below zero":          {project: projectDefaults{MaxRetries: retriesOf(-1)}},
		"the rest of the prompt":      {prompt: overrides{Workdir: "cart", SkipReport: true}, project: projectDefaults{Model: "p"}, want: overrides{Workdir: "cart", SkipReport: true, Model: "p"}},
	} {
		if got := test.prompt.withDefaults(test.project); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %+v, want %+v", name, got, test.want)
		}
	}
}

// Both slices have room behind their end, which an append would write to.
func TestProjectDefaultsMergeCopies(t *testing.T) {
	project, prompt := append(make([]string, 0, 4), "-p"), append(make([]string, 0, 4), "-o")
	got := overrides{ExtraArgs: prompt}.withDefaults(projectDefaults{ExtraArgs: project})
	got.ExtraArgs[0] = "changed"
	got.ExtraArgs = overrides{ExtraArgs: prompt}.withDefaults(projectDefaults{}).ExtraArgs
	got.ExtraArgs[0] = "changed"
	if !reflect.DeepEqual(project[:2], []string{"-p", ""}) || !reflect.DeepEqual(prompt[:2], []string{"-o", ""}) {
		t.Errorf("the merge wrote to %q and %q", project[:2], prompt[:2])
	}
}

// The model and the flags that the harness got, in a new session and in one
// that goes on.
func TestProjectDefaultsArguments(t *testing.T) {
	for name, test := range map[string]struct {
		front    string
		defaults projectDefaults
		want     []string
	}{
		"only Settings":             {want: []string{"--settings", "--model", "of-settings"}},
		"the project over Settings": {defaults: projectDefaults{Model: "of-project", ExtraArgs: []string{"--project"}}, want: []string{"--settings", "--model", "of-project", "--project"}},
		"the prompt over the project": {front: "\nmodel: of-prompt\nextra_args: [--prompt]", defaults: projectDefaults{Model: "of-project", ExtraArgs: []string{"--project"}},
			want: []string{"--settings", "--model", "of-prompt", "--project", "--prompt"}},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPlaceRun(t, promptWith("project: shop"+test.front, "Work"), toldConfig(t, func(c config) {
				c["harness"]["model"], c["harness"]["extra_args"] = "of-settings", []string{"--settings"}
			}))
			shop := shopAt(p.folder)
			shop.Defaults = test.defaults
			p.setProjects(shop)
			first := p.attempt(t.Context())
			harnessGiven(t, first)
			p.in.session = first.session
			harnessGiven(t, p.attempt(t.Context()))
			got := tellings(t)
			if len(got) != 2 {
				t.Fatalf("the harness was started %d times", len(got))
			}
			if flags := got[0].args[2:]; !reflect.DeepEqual(flags, test.want) {
				t.Errorf("a new session got %q, want %q", flags, test.want)
			}
			if flags, want := got[1].args[2:], append(slices.Clone(test.want), "--resume", first.session); !reflect.DeepEqual(flags, want) {
				t.Errorf("a session that goes on got %q, want %q", flags, want)
			}
		})
	}
}

// run.json keeps what the prompt says, and the list what the project says.
func TestProjectDefaultsNotStored(t *testing.T) {
	s, _ := seeingSettings(t, toldConfig(t, nil))
	shop := shopAt(projectFolderIn(t, s, "shop"))
	shop.Defaults = projectDefaults{Model: "of-project", Timeout: "1m", MaxRetries: retriesOf(2), ExtraArgs: []string{"--project"}}
	storedProjects(t, s, shop)
	e, id := startNight(t, s, map[string]string{"1a-work.md": promptWith("project: shop\nextra_args: [--prompt]", "Work")})
	finish(t, e, id, ended)
	if got := tellings(t); len(got) != 1 || !slices.Contains(got[0].args, "--project") {
		t.Fatalf("the harness got %+v", got)
	}
	if got, want := runOnDisk(t, e, id).Steps[0].Options, (overrides{ExtraArgs: []string{"--prompt"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("run.json has the options %+v, want %+v", got, want)
	}
	disk, err := readProjects(s)
	must(t, err)
	if got := disk.Projects[0].Defaults; !reflect.DeepEqual(got, shop.Defaults) {
		t.Errorf("projects.json has the defaults %+v, want %+v", got, shop.Defaults)
	}
}

// nightWithDefaults runs one prompt of the project shop with these defaults to
// its end. Settings have 1 retry and a timeout of 8 seconds.
func nightWithDefaults(t *testing.T, front, body string, defaults projectDefaults) (*step, *capturedEvents) {
	t.Helper()
	return nightWithRetries(t, 1, front, body, defaults)
}

// nightWithRetries is nightWithDefaults with this number of retries in Settings.
func nightWithRetries(t *testing.T, retries int, front, body string, defaults projectDefaults) (*step, *capturedEvents) {
	t.Helper()
	got := captureEvents(t)
	s := placeSettings(t, func(c config) {
		c["harness"]["model"], c["budget"]["max_retries"] = "of-settings", retries
	})
	shop := shopAt(projectFolderIn(t, s, "shop"))
	shop.Defaults = defaults
	storedProjects(t, s, shop)
	e, id := startNight(t, s, map[string]string{"1a-work.md": promptWith("project: shop"+front, body)})
	return finish(t, e, id, ended).Steps[0], got
}

func TestProjectDefaultsRetries(t *testing.T) {
	for name, test := range map[string]struct {
		settings int
		front    string
		project  *int
		want     int
	}{
		"only Settings":                {1, "", nil, 1},
		"none in Settings":             {0, "", nil, 0},
		"more than none in Settings":   {0, "", retriesOf(2), 2},
		"more than Settings":           {1, "", retriesOf(3), 3},
		"none":                         {1, "", retriesOf(0), 0},
		"the prompt over the project":  {1, "\nmax_retries: 2", retriesOf(0), 2},
		"none in the prompt":           {1, "\nmax_retries: 0", retriesOf(3), 0},
		"a wrong number uses Settings": {1, "", retriesOf(-1), 1},
	} {
		t.Run(name, func(t *testing.T) {
			p, got := nightWithRetries(t, test.settings, test.front, "[FAIL] Work", projectDefaults{MaxRetries: test.project})
			if p.Status != "failed" || p.Attempts != test.want+1 {
				t.Errorf("the step is %s after %d attempts, want %d", p.Status, p.Attempts, test.want+1)
			}
			again := about(got, "step.retrying", p.Name)
			if len(again) != test.want {
				t.Errorf("%d records of step.retrying, want %d", len(again), test.want)
			}
			for _, r := range again {
				if !is(r, "max_retries", test.want) {
					t.Errorf("step.retrying: %+v, want max_retries %d", r, test.want)
				}
			}
		})
	}
}

func TestProjectDefaultsTimeout(t *testing.T) {
	t.Run("of the project", func(t *testing.T) {
		p, _ := nightWithDefaults(t, "", "[HANG] Work", projectDefaults{Timeout: "300ms", MaxRetries: retriesOf(0)})
		if took := p.Finished.Sub(p.Started); p.Status != "failed" || took > 6*time.Second {
			t.Errorf("the step is %s after %s", p.Status, took)
		}
	})
	t.Run("the prompt over the project", func(t *testing.T) {
		if p, _ := nightWithDefaults(t, "\ntimeout: 1m", "[SLEEP:300ms] Work", projectDefaults{Timeout: "1ms"}); p.Status != "done" || p.Attempts != 1 {
			t.Errorf("the step is %s after %d attempts", p.Status, p.Attempts)
		}
	})
	for _, wrong := range []string{"soon", "0s", "-1h"} {
		t.Run("a wrong time uses Settings, "+wrong, func(t *testing.T) {
			if p, _ := nightWithDefaults(t, "", "Work", projectDefaults{Timeout: wrong}); p.Status != "done" || p.Attempts != 1 {
				t.Errorf("the step is %s after %d attempts", p.Status, p.Attempts)
			}
		})
	}
}

func TestProjectDefaultsModelInStarted(t *testing.T) {
	for name, test := range map[string]struct{ front, project, want string }{
		"only Settings": {"", "", "of-settings"},
		"the project":   {"", "of-project", "of-project"},
		"the prompt":    {"\nmodel: of-prompt", "of-project", "of-prompt"},
	} {
		t.Run(name, func(t *testing.T) {
			p, got := nightWithDefaults(t, test.front, "Work", projectDefaults{Model: test.project})
			if started := oneAbout(t, got, "step.started", p.Name); !is(started, "model", test.want) {
				t.Errorf("step.started: %+v, want the model %s", started, test.want)
			}
		})
	}
}

// Only an active project of a list that can be read has defaults at the launch.
func TestProjectDefaultsAtLaunch(t *testing.T) {
	shop := shopAt("/srv/shop")
	shop.Defaults.Model = "of-project"
	trashed := shop
	trashed.State = projectStateTrashed
	pin := &stepProject{ID: "shop"}
	for name, test := range map[string]struct {
		pin   *stepProject
		list  []project
		fault error
		want  string
	}{
		"active":           {pin, []project{shop}, nil, "of-project"},
		"no pin":           {nil, []project{shop}, nil, ""},
		"another project":  {&stepProject{ID: "other"}, []project{shop}, nil, ""},
		"not active":       {pin, []project{trashed}, nil, ""},
		"no list to trust": {pin, []project{shop}, os.ErrInvalid, ""},
	} {
		e := &engine{projects: projectsDisk{Projects: test.list}, projectsFault: test.fault}
		if got := e.pinnedDefaults(&step{Project: test.pin}).Model; got != test.want {
			t.Errorf("%s: the model %q, want %q", name, got, test.want)
		}
	}
}

// The step of an earlier build has no pin, so the launch knows no project. The
// attempt does, and its end says which retries count.
func TestProjectDefaultsOfTheAttempt(t *testing.T) {
	p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
	shop := shopAt(p.folder)
	shop.Defaults.MaxRetries = retriesOf(5)
	p.setProjects(shop)
	o, end := p.e.attempt(context.Background(), p.j, p.s, p.in)
	harnessGiven(t, o)
	if got := end.defaults.MaxRetries; got == nil || *got != 5 {
		t.Errorf("the attempt ended with the retries %v, want 5", got)
	}
}

// An attempt that cannot open its step log never sees the project, so the
// defaults of the launch say how often it is tried.
func TestProjectDefaultsWithoutLog(t *testing.T) {
	n := startRetryingNight(t, projectDefaults{MaxRetries: retriesOf(2)})
	log := filepath.Join(n.s.folder("results"), n.id, ".state", retryingStep+".log")
	must(t, os.Remove(log))
	must(t, os.Mkdir(log, 0700))
	n.again(t, n.shop)
	again := about(n.got, "step.retrying", retryingStep)
	if len(again) != 2 || !is(again[1], "phase", "prepare") || !is(again[1], "max_retries", 2) {
		t.Errorf("step.retrying: %+v", again)
	}
}

const retryingStep = "1a-work.md"

// retryingNight is a run whose only step, in the project shop, always fails and
// waits for its next attempt. Settings have no retries.
type retryingNight struct {
	s    *settings
	e    *engine
	id   string
	shop project
	got  *capturedEvents
}

func startRetryingNight(t *testing.T, defaults projectDefaults) *retryingNight {
	t.Helper()
	got := captureEvents(t)
	s := placeSettings(t, toldConfig(t, func(c config) {
		c["budget"]["max_retries"], c["budget"]["backoff"] = 0, "1h"
	}))
	shop := shopAt(projectFolderIn(t, s, "shop"))
	shop.Defaults = defaults
	storedProjects(t, s, shop)
	e, id := startNight(t, s, map[string]string{retryingStep: promptWith("project: shop", "[FAIL] Work")})
	finish(t, e, id, stepIn(retryingStep, "retrying"))
	return &retryingNight{s, e, id, shop, got}
}

// again lets the step fail once more, with the project as it is now.
func (n *retryingNight) again(t *testing.T, now project) {
	t.Helper()
	locked(n.e, n.id, func(r *run) {
		n.e.projects.Projects = []project{now}
		r.Steps[0].Next = time.Now()
	})
	n.e.notify()
	finish(t, n.e, n.id, func(r *run) bool { return r.Steps[0].Attempts == 2 && r.Steps[0].Status == "retrying" })
}

// A change of the defaults counts from the next attempt of a step.
func TestProjectDefaultsNextAttempt(t *testing.T) {
	n := startRetryingNight(t, projectDefaults{Model: "first", MaxRetries: retriesOf(1)})
	changed := n.shop
	changed.Defaults = projectDefaults{Model: "second", MaxRetries: retriesOf(2)}
	n.again(t, changed) // with the first defaults this failure would be the last one
	started, again := about(n.got, "step.started", retryingStep), about(n.got, "step.retrying", retryingStep)
	if len(started) != 2 || !is(started[0], "model", "first") || !is(started[1], "model", "second") {
		t.Errorf("step.started: %+v", started)
	}
	if len(again) != 2 || !is(again[0], "max_retries", 1) || !is(again[1], "max_retries", 2) {
		t.Errorf("step.retrying: %+v", again)
	}
	if told := tellings(t); len(told) != 2 || told[0].after("--model") != "first" || told[1].after("--model") != "second" {
		t.Errorf("the harness got %+v", told)
	}
}
