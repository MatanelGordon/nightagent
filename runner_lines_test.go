package main

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestLastLines hides secrets in the last lines of an attempt before it cuts them.
func TestLastLines(t *testing.T) {
	secret := "sk-ant-api03-secret"
	cut := strings.Repeat("x", 298) + secret + " and more"
	got := lastLines("first\n"+cut, newScrubber([]string{secret}))
	if len(got) != 2 || got[0] != "first" || strings.Contains(got[1], "s") || utf8.RuneCountInString(got[1]) != 300 || !strings.HasSuffix(got[1], "x[…") {
		t.Fatalf("a secret at character 299: %q", got)
	}
	var many []string
	for i := 1; i <= 20; i++ {
		many = append(many, fmt.Sprintf("line %d", i))
	}
	if got := lastLines(strings.Join(many, "\n"), newScrubber(nil)); strings.Join(got, ",") != strings.Join(many[12:], ",") {
		t.Fatalf("20 lines: %q", got)
	}
	trace := "TypeError: x is undefined\n    at run (/app/a.js:1:2)\n    at main (/app/b.js:3:4)\n\n"
	if got := lastLines(trace, newScrubber(nil)); len(got) != 1 || got[0] != "TypeError: x is undefined" {
		t.Fatalf("a stack trace: %q", got)
	}
	if got := lastLines("", newScrubber(nil)); len(got) != 0 {
		t.Fatalf("no output: %q", got)
	}
	if got := lastLines(strings.Repeat("ü", 400), newScrubber(nil)); utf8.RuneCountInString(got[0]) != 300 || !utf8.ValidString(got[0]) {
		t.Fatalf("a long line: %q", got)
	}
}

// TestBudgetText: the patterns for usage limits see the same text as before
// secrets were hidden, while the last lines of a record never show a secret,
// not even its start where the line was cut.
func TestBudgetText(t *testing.T) {
	secret := "sk-ant-api03-budgettext-0123456789"
	t.Setenv("NIGHTAGENT_TEST_API_KEY", secret)
	first := strings.Repeat("x", 400) + " " + secret + " Usage limit reached"
	second := strings.Repeat("y", diagnosticLineSize-4) + secret
	script := fmt.Sprintf("printf '%%s\\n%%s\\n' '%s' '%s' >&2; exit 1", first, second)
	s := testSettings(t, nil)
	o := execute(context.Background(), []string{"sh", "-c", script}, s.path("."), os.Environ(), func(string) {}, func(string) {})
	if !isBudget(s, o) {
		t.Fatalf("not seen as a usage limit: %+v", o.err)
	}
	if want := first + "\n" + second[:diagnosticLineSize]; o.diagnostics != want {
		t.Fatalf("the patterns see other text than before:\n%.80q", o.diagnostics)
	}
	lines := strings.Join(lastLines(o.hidden, events.scrubber()), "\n")
	if strings.Contains(o.hidden, secret[:4]) || strings.Contains(lines, secret[:4]) || !strings.Contains(o.hidden, hidden) {
		t.Fatalf("a secret in the last lines: %.80q", lines)
	}
}

// TestHarnessTestHidesSecrets: the last lines of a failed harness test show
// [hidden] where its output had a secret: a report token near character 299 of
// a line, and a private key whose first line is no longer among the last lines.
func TestHarnessTestHidesSecrets(t *testing.T) {
	token := "night-report-token-0123456789"
	for name, output := range map[string]string{
		"a token near character 299": strings.Repeat("x", 290) + " " + token + " was refused\n",
		"a key that began earlier":   "-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC\n", 12),
	} {
		t.Run(name, func(t *testing.T) {
			got := captureEvents(t)
			dir := t.TempDir()
			write(t, filepath.Join(dir, "output"), output)
			script := filepath.Join(dir, "broken-harness")
			must(t, os.WriteFile(script, []byte("#!/bin/sh\ncat \"$(dirname \"$0\")/output\" >&2\nexit 3\n"), 0700))
			s := testSettings(t, func(c config) {
				c["report"]["url"] = ""
				c["report"]["token"] = token
				c["harness"]["command"] = []string{script, "{prompt}"}
			})
			e := engineFor(t, s)
			defer e.close()
			request := httptest.NewRequest("POST", "/api/test/harness", strings.NewReader("{}"))
			request.Header.Set("Content-Type", "application/json")
			e.handler().ServeHTTP(httptest.NewRecorder(), request)
			failed := got.named("harness.test_failed")
			if len(failed) != 1 {
				t.Fatalf("failed: %+v", failed)
			}
			lines := strings.Join(textList(failed[0].Data["last_lines"]), "\n")
			if !strings.Contains(lines, hidden) || strings.Contains(lines, token[:8]) || strings.Contains(lines, "MIIEvQIB") {
				t.Fatalf("last_lines: %q", lines)
			}
		})
	}
}
