package main

import (
	"path/filepath"
	"testing"
)

func TestQueuePublish(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, file, "sources:\n  - id: copied\n    kind: folder\n    path: copied\n    outputs: outputs\n  - id: off\n    kind: folder\n    enabled: false\n    path: off\n    outputs: outputs\n  - id: local-only\n    kind: folder\n    path: local-only\n    outputs: ''\n")
	s, err := loadSettings(file)
	must(t, err)
	e := &engine{s: s, sourceStates: map[string]sourceState{}}
	must(t, e.reopenSources(s))

	for _, test := range []struct {
		name, source string
		queued       bool
	}{
		{"default", "", false},
		{"copies disabled", "local-only", false},
		{"copies enabled", "copied", true},
		{"copies held while off", "off", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			step := &step{Source: test.source}
			e.queuePublish(step)
			if (step.Publish != nil) != test.queued {
				t.Fatalf("Publish = %+v, queued want %t", step.Publish, test.queued)
			}
			if step.Publish != nil && (step.Publish.State != "queued" || step.Publish.Next.IsZero()) {
				t.Fatalf("queued state = %+v", step.Publish)
			}
		})
	}

	step := &step{Source: "copied", Options: overrides{SkipReport: true}}
	e.queueReport(step)
	if step.Report != "" || step.Publish == nil || step.Publish.State != "queued" {
		t.Fatalf("skip-report completion = report %q, publish %+v", step.Report, step.Publish)
	}
}
