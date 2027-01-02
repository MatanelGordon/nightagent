package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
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

func TestModelURLPasswordWarnings(t *testing.T) {
	for _, test := range []struct {
		name      string
		url       func(*testing.T, string) string
		basicAuth bool
	}{
		{name: "password", url: func(t *testing.T, raw string) string { return urlWithPassword(t, raw, "model-user", "url-value-5137") }, basicAuth: true},
		{name: "username", url: func(t *testing.T, raw string) string { return urlWithUser(t, raw, "url-user-value-6248") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
			requests := []modelTestRequest{}
			server := modelTestServer(t, &requests)
			legacyURL := test.url(t, server.URL)
			s := testSettings(t, func(c config) {
				c["report"]["url"] = legacyURL
				c["report"]["token"] = ""
			})
			output := captureOutput(t, func() {
				if err := doctor(context.Background(), s); err != nil {
					t.Fatalf("doctor with a legacy model URL: %v", err)
				}
			})
			if strings.Count(output, "WARN ") != 1 || !strings.Contains(output, "report.url") || !strings.Contains(output, "report.token") || strings.Contains(output, legacyURL) {
				t.Fatalf("doctor warning:\n%s", output)
			}
			if len(requests) == 0 || test.basicAuth && !strings.HasPrefix(requests[0].Authorization, "Basic ") {
				t.Fatalf("doctor did not use the existing URL credentials: %+v", requests)
			}

			got := captureEvents(t)
			e := engineFor(t, s)
			defer e.close()
			e.started("", "started")
			warnings := got.named("settings.url_secret")
			encoded, err := json.Marshal(warnings)
			must(t, err)
			if len(warnings) != 1 || !strings.Contains(string(encoded), "report.url") || strings.Contains(string(encoded), legacyURL) {
				t.Fatalf("startup warnings: %s", encoded)
			}
		})
	}
}

func TestMigrationConfiguredTemplateRollback(t *testing.T) {
	guide, err := os.ReadFile("docs/MIGRATION.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(guide)
	stepStart := strings.Index(text, "### 9. Update the report templates")
	if stepStart < 0 {
		t.Fatal("migration guide has no step 9 heading")
	}
	step := text[stepStart:]
	openingEnd := strings.Index(step, "<<'ROOT'")
	if openingEnd < 0 {
		t.Fatal("migration guide has no step 9 shell block")
	}
	opening := step[:openingEnd]
	for _, variable := range []string{"FINAL_TEMPLATE", "MAP_TEMPLATE", "REDUCE_TEMPLATE", "HTML_TEMPLATE"} {
		if strings.Contains(opening, variable) {
			t.Errorf("the normal step 9 command unexpectedly sets %s", variable)
		}
		if strings.Count(step, variable) < 2 {
			t.Errorf("migration guide does not show the configured %s override", variable)
		}
	}
	if !strings.Contains(step, "A later run backs up and records a configured path that is not recorded yet, without overwriting any recorded backup.") {
		t.Error("migration guide does not explain safe correction after a wrong configured path")
	}
	for _, compact := range []string{"restore_report_templates() { if", "; then while", "; do rm", "D=$FD M=$FM"} {
		if strings.Contains(text, compact) {
			t.Errorf("migration commands still contain compressed statement %q", compact)
		}
	}
	for _, marker := range []string{"report-templates.tsv", "backup_report_template", "restore_report_templates"} {
		if strings.Count(text, marker) < 2 {
			t.Errorf("migration guide does not use %s in both install styles", marker)
		}
	}
	if !strings.Contains(text, `IFS="$(printf '\t')" read -r name backup path`) || !strings.Contains(text, `rm -f -- "$path"`) {
		t.Error("configured template rollback does not document space-safe reads and absent-file restoration")
	}

	install := migrationHeredoc(t, step, "<<'ROOT'", "ROOT")
	for _, rollback := range []struct {
		name, anchor string
	}{
		{name: "systemd", anchor: "## Roll back"},
		{name: "standalone", anchor: "**Roll back,**"},
	} {
		t.Run(rollback.name, func(t *testing.T) {
			restore := migrationRestoreScript(t, text, rollback.anchor)
			t.Run("default paths", func(t *testing.T) {
				prefix, work, originals := migrationTemplateFixture(t)
				runMigrationShell(t, install, prefix, work, nil)
				runMigrationShell(t, restore, prefix, work, nil)
				for name, original := range originals {
					path := filepath.Join(prefix, "config", "templates", name)
					body, err := os.ReadFile(path)
					must(t, err)
					if string(body) != original {
						t.Errorf("%s was not restored", name)
					}
					if _, err = os.Stat(path + ".new"); !os.IsNotExist(err) {
						t.Errorf("%s.new remains after rollback", name)
					}
				}
			})

			t.Run("corrected configured paths", func(t *testing.T) {
				prefix, work, _ := migrationTemplateFixture(t)
				firstMap := filepath.Join(prefix, "configured paths", "first map.txt")
				secondMap := filepath.Join(prefix, "configured paths", "second map.txt")
				missingFinal := filepath.Join(prefix, "configured paths", "new final.txt")
				must(t, os.MkdirAll(filepath.Dir(firstMap), 0755))
				write(t, firstMap, "first map before migration\n")
				write(t, secondMap, "second map before migration\n")
				runMigrationShell(t, install, prefix, work, map[string]string{
					"FINAL_TEMPLATE": missingFinal,
					"MAP_TEMPLATE":   firstMap,
				})
				if body, err := os.ReadFile(missingFinal); err != nil || string(body) != "release final.txt\n" {
					t.Fatalf("absent configured template was not installed: %q, %v", body, err)
				}
				runMigrationShell(t, install, prefix, work, map[string]string{
					"FINAL_TEMPLATE": missingFinal,
					"MAP_TEMPLATE":   secondMap,
				})
				manifest, err := os.ReadFile(filepath.Join(work, "backup", "report-templates.tsv"))
				must(t, err)
				if strings.Count(string(manifest), "\t"+firstMap+"\n") != 1 || strings.Count(string(manifest), "\t"+secondMap+"\n") != 1 {
					t.Fatalf("corrected paths were not each recorded once:\n%s", manifest)
				}
				runMigrationShell(t, restore, prefix, work, nil)
				for path, want := range map[string]string{firstMap: "first map before migration\n", secondMap: "second map before migration\n"} {
					body, readErr := os.ReadFile(path)
					if readErr != nil || string(body) != want {
						t.Errorf("configured path %s was not restored: %q, %v", path, body, readErr)
					}
				}
				if _, err = os.Stat(missingFinal); !os.IsNotExist(err) {
					t.Errorf("originally absent template remains after rollback: %v", err)
				}
			})
		})
	}
}

func migrationHeredoc(t *testing.T, text, opener, closer string) string {
	t.Helper()
	start := strings.Index(text, opener+"\n")
	if start < 0 {
		t.Fatalf("migration guide has no %s block", opener)
	}
	body := text[start+len(opener)+1:]
	end := strings.Index(body, "\n"+closer+"\n")
	if end < 0 {
		t.Fatalf("migration guide does not close %s block", opener)
	}
	return body[:end] + "\n"
}

func migrationRestoreScript(t *testing.T, text, anchor string) string {
	t.Helper()
	start := strings.Index(text, anchor)
	if start < 0 {
		t.Fatalf("migration guide has no %s section", anchor)
	}
	section := text[start:]
	function := strings.Index(section, "restore_report_templates() {\n")
	if function < 0 {
		t.Fatalf("%s has no restore function", anchor)
	}
	section = section[function:]
	call := strings.Index(section, "\nrestore_report_templates ")
	if call < 0 {
		t.Fatalf("%s does not call its restore function", anchor)
	}
	end := strings.IndexByte(section[call+1:], '\n')
	if end < 0 {
		t.Fatalf("%s restore call has no end", anchor)
	}
	return section[:call+1+end+1]
}

func migrationTemplateFixture(t *testing.T) (string, string, map[string]string) {
	t.Helper()
	root := t.TempDir()
	prefix := filepath.Join(root, "prefix")
	work := filepath.Join(root, "migration")
	must(t, os.MkdirAll(filepath.Join(prefix, "config", "templates"), 0755))
	must(t, os.MkdirAll(filepath.Join(work, "release", "templates"), 0755))
	write(t, filepath.Join(prefix, "config", "nightagent.yaml"), "report: {}\n")
	originals := map[string]string{}
	for _, name := range []string{"final.txt", "map.txt", "reduce.txt", "report.html"} {
		originals[name] = "installed " + name + "\n"
		write(t, filepath.Join(prefix, "config", "templates", name), originals[name])
		write(t, filepath.Join(work, "release", "templates", name), "release "+name+"\n")
	}
	return prefix, work, originals
}

func runMigrationShell(t *testing.T, script, prefix, work string, extra map[string]string) {
	t.Helper()
	command := exec.Command("sh", "-eu")
	command.Stdin = strings.NewReader(script)
	command.Env = append(os.Environ(), "P="+prefix, "W="+work, "B="+filepath.Join(work, "backup"), "C="+filepath.Join(prefix, "config"), "FROM=old",
		"FINAL_TEMPLATE=", "MAP_TEMPLATE=", "REDUCE_TEMPLATE=", "HTML_TEMPLATE=")
	for name, value := range extra {
		command.Env = append(command.Env, name+"="+value)
	}
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("migration shell failed: %v\n%s", err, output)
	}
}
