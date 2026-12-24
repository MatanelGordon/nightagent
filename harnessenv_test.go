package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A wrapper such as remote/nightagent-ssh learns from its environment which run
// and step it serves, and where the files of that step belong.
func TestHarnessStepEnvironment(t *testing.T) {
	t.Run("a run tells the harness its run, step and results folder", func(t *testing.T) {
		t.Setenv("NIGHTAGENT_STEP", "inherited-from-the-service.md") // the step's own value wins
		s := testSettings(t, func(c config) {
			c["harness"]["command"] = []string{"sh", "-c", `printf '%s\n' "$NIGHTAGENT_RUN_ID" "$NIGHTAGENT_STEP" "$NIGHTAGENT_RESULTS_DIR" > env.txt && printf '%s\n' "$1"`, "sh", "{prompt}"}
		})
		prompts(t, s, map[string]string{"1a-env.md": "Report the environment"})
		e := engineFor(t, s)
		defer e.close()
		id := startTest(t, e)
		r := finish(t, e, id, func(r *run) bool { return terminal(r.getStep("1a-env.md").Status) })
		if status := r.getStep("1a-env.md").Status; status != "done" {
			t.Fatalf("step ended as %s", status)
		}
		b, err := os.ReadFile(filepath.Join(s.str("harness", "workdir"), "env.txt"))
		must(t, err)
		want := strings.Join([]string{id, "1a-env.md", filepath.Join(s.folder("results"), id, "1a-env")}, "\n") + "\n"
		if string(b) != want {
			t.Fatalf("harness environment:\n%q\nwant:\n%q", b, want)
		}
	})
	t.Run("the results folder is absolute when the configuration path is relative", func(t *testing.T) {
		s, err := effective("nightagent.yaml", defaults())
		must(t, err)
		want, err := filepath.Abs(filepath.Join("share", "results", "2026-12-22_1700", "1a-plan"))
		must(t, err)
		got := map[string]string{}
		for _, entry := range stepEnv(s, job{"2026-12-22_1700", "1a-plan.md"}, "", "") {
			name, value, _ := strings.Cut(entry, "=")
			got[name] = value
		}
		if got["NIGHTAGENT_RUN_ID"] != "2026-12-22_1700" || got["NIGHTAGENT_STEP"] != "1a-plan.md" || got["NIGHTAGENT_RESULTS_DIR"] != want {
			t.Fatalf("step environment: %q, want results in %s", got, want)
		}
	})
}
