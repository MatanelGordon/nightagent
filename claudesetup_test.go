package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const setupWanted = `{"env":{"DISABLE_AUTOUPDATER":"1"},"permissions":{"deny":["Bash(git push:*)"]}}`

const setupCurrent = `{
  "model": "opus",
  "env": {"MY_PROXY": "http://proxy.internal:3128"},
  "permissions": {"allow": ["Bash(ls:*)"], "deny": ["Read(./.env)"]},
  "hooks": {"Stop": [{"hooks": [{"type": "command", "command": "notify-send done"}]}]}
}
`

const setupMerged = `{
  "model": "opus",
  "env": {"MY_PROXY": "http://proxy.internal:3128", "DISABLE_AUTOUPDATER": "1"},
  "permissions": {"allow": ["Bash(ls:*)"], "deny": ["Read(./.env)", "Bash(git push:*)"]},
  "hooks": {"Stop": [{"hooks": [{"type": "command", "command": "notify-send done"}]}]}
}`

// The stand-in Claude records each call and its prompt, can edit the target
// mid-session, and prints a prepared stream-json reply.
const setupScript = `#!/bin/sh
echo call >> "$FAKE_SETUP_DIR/calls"
printf '%s' "$2" > "$FAKE_SETUP_DIR/prompt.txt"
if [ -n "${FAKE_SETUP_TOUCH:-}" ]; then printf '{"edited":true}\n' > "$FAKE_SETUP_TOUCH"; fi
cat "$FAKE_SETUP_DIR/reply.jsonl"
`

type setupFixture struct {
	s      *settings
	dir    string
	target string
}

func newSetupFixture(t *testing.T, current string) *setupFixture {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "claude")
	must(t, os.WriteFile(script, []byte(setupScript), 0700))
	wanted := filepath.Join(dir, "wanted.json")
	write(t, wanted, setupWanted)
	t.Setenv("FAKE_SETUP_DIR", dir)
	s := templateTestSettings(t, func(c config) {
		c["harness"]["command"] = []string{script, "-p", "{prompt}", "--append-system-prompt", "{night_note}"}
		c["claude"]["settings_wanted"] = wanted
	})
	target := filepath.Join(dir, "home", ".claude", "settings.json")
	if current != "" {
		must(t, os.MkdirAll(filepath.Dir(target), 0700))
		must(t, os.WriteFile(target, []byte(current), 0640))
	}
	return &setupFixture{s: s, dir: dir, target: target}
}

func (f *setupFixture) replyText(t *testing.T, text string) {
	t.Helper()
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	must(t, encoder.Encode(map[string]any{"type": "system", "subtype": "init", "session_id": "setup-1"}))
	must(t, encoder.Encode(map[string]any{"type": "result", "subtype": "success", "session_id": "setup-1", "result": text}))
	write(t, filepath.Join(f.dir, "reply.jsonl"), b.String())
}

func (f *setupFixture) reply(t *testing.T, merged string, skipped ...[2]string) {
	t.Helper()
	notes := []map[string]string{}
	for _, item := range skipped {
		notes = append(notes, map[string]string{"path": item[0], "reason": item[1]})
	}
	b, err := json.MarshalIndent(map[string]any{"settings": json.RawMessage(merged), "skipped": notes}, "", "  ")
	must(t, err)
	f.replyText(t, "Here is the merge.\n```json\n"+string(b)+"\n```\n")
}

func (f *setupFixture) run(dryRun bool) (string, error) {
	var out bytes.Buffer
	err := claudeSetup(context.Background(), f.s, setupOptions{target: f.target, dryRun: dryRun, out: &out})
	return out.String(), err
}

func (f *setupFixture) calls() int {
	b, _ := os.ReadFile(filepath.Join(f.dir, "calls"))
	return strings.Count(string(b), "call")
}

func (f *setupFixture) prompt(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.dir, "prompt.txt"))
	must(t, err)
	return string(b)
}

func backupsOf(t *testing.T, path string) []string {
	t.Helper()
	matches, err := filepath.Glob(path + ".nightagent-backup-*")
	must(t, err)
	return matches
}

func readSettingsFile(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	var v map[string]any
	must(t, json.Unmarshal(b, &v))
	return v
}

func assertUnchanged(t *testing.T, f *setupFixture, original string) {
	t.Helper()
	b, err := os.ReadFile(f.target)
	must(t, err)
	if string(b) != original {
		t.Fatalf("settings changed:\n%s", b)
	}
	if found := backupsOf(t, f.target); len(found) != 0 {
		t.Fatalf("unexpected backups %v", found)
	}
}

func TestClaudeSetupMergesThroughClaude(t *testing.T) {
	f := newSetupFixture(t, setupCurrent)
	f.reply(t, setupMerged)
	out, err := f.run(false)
	must(t, err)
	if f.calls() != 1 {
		t.Fatalf("expected one Claude session, got %d", f.calls())
	}
	prompt := f.prompt(t)
	for _, text := range []string{"MY_PROXY", "Bash(git push:*)", "DISABLE_AUTOUPDATER", f.target} {
		if !strings.Contains(prompt, text) {
			t.Fatalf("prompt misses %q:\n%s", text, prompt)
		}
	}
	got := readSettingsFile(t, f.target)
	var want map[string]any
	must(t, json.Unmarshal([]byte(setupMerged), &want))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("merged settings = %v", got)
	}
	info, err := os.Stat(f.target)
	must(t, err)
	if info.Mode().Perm() != 0640 {
		t.Fatalf("mode changed to %v", info.Mode().Perm())
	}
	backups := backupsOf(t, f.target)
	if len(backups) != 1 {
		t.Fatalf("expected one backup, got %v", backups)
	}
	saved, err := os.ReadFile(backups[0])
	must(t, err)
	if string(saved) != setupCurrent {
		t.Fatalf("backup differs from original:\n%s", saved)
	}
	for _, text := range []string{"env.DISABLE_AUTOUPDATER", "permissions.deny", "Backup", backups[0]} {
		if !strings.Contains(out, text) {
			t.Fatalf("output misses %q:\n%s", text, out)
		}
	}
}

func TestClaudeSetupRefusesLoss(t *testing.T) {
	cases := []struct {
		name, reply, mention string
	}{
		{"dropped key", `{"env":{"MY_PROXY":"http://proxy.internal:3128","DISABLE_AUTOUPDATER":"1"},"permissions":{"allow":["Bash(ls:*)"],"deny":["Read(./.env)","Bash(git push:*)"]},"hooks":{"Stop":[{"hooks":[{"type":"command","command":"notify-send done"}]}]}}`, "model"},
		{"changed value", strings.Replace(setupMerged, "proxy.internal", "other.internal", 1), "env.MY_PROXY"},
		{"dropped array entry", strings.Replace(setupMerged, `"Read(./.env)", `, "", 1), "permissions.deny"},
		{"dropped hook", strings.Replace(setupMerged, `"Stop": [{"hooks": [{"type": "command", "command": "notify-send done"}]}]`, `"Stop": []`, 1), "hooks.Stop"},
		{"not an object", `["model"]`, "object"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSetupFixture(t, setupCurrent)
			f.reply(t, c.reply)
			_, err := f.run(false)
			if err == nil || !strings.Contains(err.Error(), c.mention) {
				t.Fatalf("expected refusal naming %q, got %v", c.mention, err)
			}
			assertUnchanged(t, f, setupCurrent)
		})
	}
	t.Run("no JSON in the answer", func(t *testing.T) {
		f := newSetupFixture(t, setupCurrent)
		f.replyText(t, "I could not merge these settings.")
		if _, err := f.run(false); err == nil {
			t.Fatal("expected an error")
		}
		assertUnchanged(t, f, setupCurrent)
	})
	t.Run("Claude session fails", func(t *testing.T) {
		f := newSetupFixture(t, setupCurrent)
		write(t, filepath.Join(f.dir, "reply.jsonl"), `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"boom"}`+"\n")
		if _, err := f.run(false); err == nil {
			t.Fatal("expected an error")
		}
		assertUnchanged(t, f, setupCurrent)
	})
}

func TestClaudeSetupConflictsAndSkips(t *testing.T) {
	t.Run("user value kept", func(t *testing.T) {
		current := `{"env":{"DISABLE_AUTOUPDATER":"0"},"permissions":{"deny":[]}}`
		f := newSetupFixture(t, current)
		f.reply(t, `{"env":{"DISABLE_AUTOUPDATER":"0"},"permissions":{"deny":["Bash(git push:*)"]}}`)
		out, err := f.run(false)
		must(t, err)
		got := readSettingsFile(t, f.target)
		if got["env"].(map[string]any)["DISABLE_AUTOUPDATER"] != "0" {
			t.Fatalf("user value replaced: %v", got)
		}
		if !strings.Contains(out, "Kept your value") || !strings.Contains(out, "env.DISABLE_AUTOUPDATER") {
			t.Fatalf("conflict not reported:\n%s", out)
		}
	})
	t.Run("skipped with a reason", func(t *testing.T) {
		current := `{"permissions":{"deny":["Bash(git:*)"]}}`
		f := newSetupFixture(t, current)
		reason := "Bash(git:*) already denies git push"
		f.reply(t, `{"env":{"DISABLE_AUTOUPDATER":"1"},"permissions":{"deny":["Bash(git:*)"]}}`, [2]string{"permissions.deny", reason})
		out, err := f.run(false)
		must(t, err)
		if !strings.Contains(out, reason) {
			t.Fatalf("skip reason missing:\n%s", out)
		}
	})
	t.Run("left out without a reason", func(t *testing.T) {
		current := `{"model":"opus"}`
		f := newSetupFixture(t, current)
		f.reply(t, `{"model":"opus","env":{"DISABLE_AUTOUPDATER":"1"}}`)
		_, err := f.run(false)
		if err == nil || !strings.Contains(err.Error(), "permissions.deny") {
			t.Fatalf("expected refusal naming permissions.deny, got %v", err)
		}
		assertUnchanged(t, f, current)
	})
}

func TestClaudeSetupAlreadySatisfied(t *testing.T) {
	for name, current := range map[string]string{
		"every value present": `{"env":{"DISABLE_AUTOUPDATER":"1","OTHER":"x"},"permissions":{"deny":["Read(./.env)","Bash(git push:*)"]}}`,
		"only conflicts left": `{"env":{"DISABLE_AUTOUPDATER":"0"},"permissions":{"deny":["Bash(git push:*)"]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newSetupFixture(t, current)
			out, err := f.run(false)
			must(t, err)
			if f.calls() != 0 {
				t.Fatalf("started %d Claude sessions", f.calls())
			}
			if !strings.Contains(out, "already") {
				t.Fatalf("output:\n%s", out)
			}
			assertUnchanged(t, f, current)
		})
	}
}

func TestClaudeSetupInvalidExisting(t *testing.T) {
	for name, c := range map[string]struct{ current, mention string }{
		"broken JSON": {"{ \"model\": ", "not valid JSON"},
		"not object":  {"[1, 2]", "object"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSetupFixture(t, c.current)
			_, err := f.run(false)
			if err == nil || !strings.Contains(err.Error(), c.mention) {
				t.Fatalf("expected %q error, got %v", c.mention, err)
			}
			if f.calls() != 0 {
				t.Fatal("Claude ran on an unreadable file")
			}
			assertUnchanged(t, f, c.current)
		})
	}
}

func TestClaudeSetupRedactsSecrets(t *testing.T) {
	current := `{"apiKeyHelper":"/usr/local/bin/get-key --secret","env":{"ANTHROPIC_AUTH_TOKEN":"sk-secret-123","ANTHROPIC_BASE_URL":"https://gw.internal"}}`
	t.Run("secrets hidden and restored", func(t *testing.T) {
		f := newSetupFixture(t, current)
		// Secrets are numbered in sorted path order: apiKeyHelper, then env.ANTHROPIC_AUTH_TOKEN.
		f.reply(t, `{"apiKeyHelper":"`+secretPlaceholder(1)+`","env":{"ANTHROPIC_AUTH_TOKEN":"`+secretPlaceholder(2)+`","ANTHROPIC_BASE_URL":"https://gw.internal","DISABLE_AUTOUPDATER":"1"},"permissions":{"deny":["Bash(git push:*)"]}}`)
		_, err := f.run(false)
		must(t, err)
		prompt := f.prompt(t)
		for _, secret := range []string{"sk-secret-123", "get-key --secret"} {
			if strings.Contains(prompt, secret) {
				t.Fatalf("prompt leaked %q", secret)
			}
		}
		if !strings.Contains(prompt, "https://gw.internal") {
			t.Fatal("non-secret context missing from prompt")
		}
		got := readSettingsFile(t, f.target)
		if got["apiKeyHelper"] != "/usr/local/bin/get-key --secret" || got["env"].(map[string]any)["ANTHROPIC_AUTH_TOKEN"] != "sk-secret-123" {
			t.Fatalf("secrets not restored: %v", got)
		}
	})
	t.Run("unknown placeholder refused", func(t *testing.T) {
		f := newSetupFixture(t, current)
		f.reply(t, `{"apiKeyHelper":"`+secretPlaceholder(1)+`","env":{"ANTHROPIC_AUTH_TOKEN":"`+secretPlaceholder(2)+`","ANTHROPIC_BASE_URL":"https://gw.internal","DISABLE_AUTOUPDATER":"`+secretPlaceholder(9)+`"},"permissions":{"deny":["Bash(git push:*)"]}}`)
		if _, err := f.run(false); err == nil {
			t.Fatal("expected refusal")
		}
		assertUnchanged(t, f, current)
	})
}

func TestClaudeSetupDryRun(t *testing.T) {
	f := newSetupFixture(t, setupCurrent)
	f.reply(t, setupMerged)
	out, err := f.run(true)
	must(t, err)
	for _, text := range []string{"Dry run", `"DISABLE_AUTOUPDATER": "1"`, `"MY_PROXY"`} {
		if !strings.Contains(out, text) {
			t.Fatalf("dry run output misses %q:\n%s", text, out)
		}
	}
	assertUnchanged(t, f, setupCurrent)
}

func TestClaudeSetupSymlink(t *testing.T) {
	f := newSetupFixture(t, "")
	real := filepath.Join(f.dir, "dotfiles", "claude-settings.json")
	must(t, os.MkdirAll(filepath.Dir(real), 0700))
	write(t, real, setupCurrent)
	must(t, os.MkdirAll(filepath.Dir(f.target), 0700))
	must(t, os.Symlink(real, f.target))
	f.reply(t, setupMerged)
	_, err := f.run(false)
	must(t, err)
	info, err := os.Lstat(f.target)
	must(t, err)
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced by a regular file")
	}
	if readSettingsFile(t, real)["env"].(map[string]any)["DISABLE_AUTOUPDATER"] != "1" {
		t.Fatal("linked file not updated")
	}
	if len(backupsOf(t, real)) != 1 || len(backupsOf(t, f.target)) != 0 {
		t.Fatalf("backup should sit beside %s", real)
	}
}

func TestClaudeSetupConcurrentEdit(t *testing.T) {
	f := newSetupFixture(t, setupCurrent)
	f.reply(t, setupMerged)
	t.Setenv("FAKE_SETUP_TOUCH", f.target)
	_, err := f.run(false)
	if err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("expected a changed-file error, got %v", err)
	}
	assertUnchanged(t, f, "{\"edited\":true}\n")
}

func TestClaudeSetupTarget(t *testing.T) {
	t.Run("missing file is created", func(t *testing.T) {
		f := newSetupFixture(t, "")
		f.reply(t, setupWanted)
		_, err := f.run(false)
		must(t, err)
		info, err := os.Stat(f.target)
		must(t, err)
		if info.Mode().Perm() != 0600 {
			t.Fatalf("new file mode %v", info.Mode().Perm())
		}
		if len(backupsOf(t, f.target)) != 0 {
			t.Fatal("backup made for a file that did not exist")
		}
	})
	t.Run("resolution", func(t *testing.T) {
		home, config := t.TempDir(), t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		got, err := settingsTarget("")
		must(t, err)
		if got != filepath.Join(home, ".claude", "settings.json") {
			t.Fatalf("home target %s", got)
		}
		t.Setenv("CLAUDE_CONFIG_DIR", config)
		got, err = settingsTarget("")
		must(t, err)
		if got != filepath.Join(config, "settings.json") {
			t.Fatalf("config dir target %s", got)
		}
		explicit := filepath.Join(home, "custom.json")
		got, err = settingsTarget(explicit)
		must(t, err)
		if got != explicit {
			t.Fatalf("explicit target %s", got)
		}
	})
	t.Run("shipped templates", func(t *testing.T) {
		s := testSettings(t, nil)
		b, err := os.ReadFile(s.path(s.str("claude", "settings_wanted")))
		must(t, err)
		var wanted map[string]any
		must(t, json.Unmarshal(b, &wanted))
		prompt, err := os.ReadFile(s.path(s.str("claude", "settings_prompt")))
		must(t, err)
		for _, field := range []string{"{target}", "{current}", "{wanted}"} {
			if !strings.Contains(string(prompt), field) {
				t.Fatalf("merge prompt lacks %s", field)
			}
		}
	})
}
