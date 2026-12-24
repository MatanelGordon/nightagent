package main

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestDoctorNoReportModelMatchesMigrationGuide(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	output := captureOutput(t, func() {
		if err := doctor(context.Background(), s); err != nil {
			t.Fatalf("doctor without a report model: %v", err)
		}
	})
	const message = "No model is assigned to Report generation. Reports will remain queued."
	if !strings.Contains(output, message) {
		t.Fatalf("doctor output lacks %q:\n%s", message, output)
	}
	guide, err := os.ReadFile("docs/MIGRATION.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(guide), message) {
		t.Fatalf("migration guide does not accept doctor message %q", message)
	}
}
