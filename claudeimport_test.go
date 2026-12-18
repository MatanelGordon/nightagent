package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const operatorSettings = `{
  "model": "internal-sonnet",
  "apiKeyHelper": "/opt/company/claude-key",
  "env": {"ANTHROPIC_BASE_URL": "http://gateway.internal:4000", "ANTHROPIC_AUTH_TOKEN": "op-secret"},
  "permissions": {"allow": ["Bash(ls:*)"], "deny": ["WebFetch"]}
}`

func importOnce(t *testing.T, o importOptions) (string, error) {
	t.Helper()
	var out bytes.Buffer
	o.out = &out
	err := claudeImport(o)
	return out.String(), err
}

func TestClaudeImportSettings(t *testing.T) {
	dir := t.TempDir()
	source, target := filepath.Join(dir, "operator.json"), filepath.Join(dir, "home", ".claude", "settings.json")
	write(t, source, operatorSettings)

	out, err := importOnce(t, importOptions{target: target, settingsFrom: source})
	must(t, err)
	var want map[string]any
	must(t, json.Unmarshal([]byte(operatorSettings), &want))
	delete(want, "permissions") // it changes what Claude does, not how it connects
	if got := readSettingsFile(t, target); !reflect.DeepEqual(got, want) {
		t.Fatalf("imported settings = %v", got)
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("imported settings must be private: %v %v", info, err)
	}
	if !strings.Contains(out, "Left out, because they change what Claude does: permissions\n") || !strings.Contains(out, "env.ANTHROPIC_BASE_URL") || strings.Contains(out, "op-secret") || strings.Contains(out, "gateway.internal") {
		t.Fatalf("output must name settings and hide values:\n%s", out)
	}
	if now, _ := os.ReadFile(source); string(now) != operatorSettings {
		t.Fatal("the source file changed")
	}

	// What the service already holds wins. Only names it lacks are filled.
	existing := `{"model":"night-model","env":{"ANTHROPIC_AUTH_TOKEN":"op-secret"},"permissions":{"allow":["WebFetch"]}}`
	write(t, target, existing)
	_, err = importOnce(t, importOptions{target: target, settingsFrom: source, dryRun: true})
	must(t, err)
	if now, _ := os.ReadFile(target); string(now) != existing {
		t.Fatal("a dry run wrote settings")
	}
	out, err = importOnce(t, importOptions{target: target, settingsFrom: source})
	must(t, err)
	must(t, json.Unmarshal([]byte(`{"model":"night-model","apiKeyHelper":"/opt/company/claude-key",
		"env":{"ANTHROPIC_AUTH_TOKEN":"op-secret","ANTHROPIC_BASE_URL":"http://gateway.internal:4000"},
		"permissions":{"allow":["WebFetch"]}}`), &want))
	if got := readSettingsFile(t, target); !reflect.DeepEqual(got, want) {
		t.Fatalf("filled settings = %v", got)
	}
	if !strings.Contains(out, "Kept: model\n") || strings.Contains(out, "night-model") || len(backupsOf(t, target)) != 1 {
		t.Fatalf("kept values and a backup must be reported:\n%s", out)
	}
	before, _ := os.ReadFile(target)
	_, err = importOnce(t, importOptions{target: target, settingsFrom: source})
	must(t, err)
	if after, _ := os.ReadFile(target); !bytes.Equal(before, after) || len(backupsOf(t, target)) != 1 {
		t.Fatal("a repeated import changed the file")
	}

	write(t, target, `{"env":null}`)
	_, err = importOnce(t, importOptions{target: target, settingsFrom: source})
	must(t, err)
	if env, _ := readSettingsFile(t, target)["env"].(map[string]any); env["ANTHROPIC_AUTH_TOKEN"] != "op-secret" {
		t.Fatalf("a null env was not filled: %v", env)
	}

	write(t, target, "{broken")
	if _, err = importOnce(t, importOptions{target: target, settingsFrom: source}); err == nil {
		t.Fatal("broken target settings were accepted")
	}
	if now, _ := os.ReadFile(target); string(now) != "{broken" {
		t.Fatal("broken target settings were replaced")
	}
}

// A service that already reaches a provider must not be moved to the operator's.
func TestClaudeImportKeepsConnection(t *testing.T) {
	const terminal = "ANTHROPIC_BASE_URL=http://gateway.internal:4000/\x00ANTHROPIC_AUTH_TOKEN=op-secret\x00https_proxy=http://op-proxy\x00NO_PROXY=.internal\x00"
	for name, test := range map[string]struct {
		settings, envFile, unit string
		copied                  bool
	}{
		"nothing yet":                  {"", "VLLM_URL=x\n", "HOME=/srv\n", true},
		"an empty gateway":             {"", "ANTHROPIC_BASE_URL=\n", "", true},
		"same gateway, no token":       {"", "ANTHROPIC_BASE_URL=http://gateway.internal:4000\n", "", true},
		"own gateway in the env file":  {"", "ANTHROPIC_BASE_URL='http://night:1'\n", "", false},
		"own gateway in the unit":      {"", "", "ANTHROPIC_BASE_URL=http://night:1\n", false},
		"own gateway in its settings":  {`{"env":{"ANTHROPIC_BASE_URL":"http://night:1"}}`, "", "", false},
		"own key, public API by proxy": {"", "ANTHROPIC_API_KEY=night\nHTTPS_PROXY=http://night-proxy\n", "", false},
		"own key helper":               {`{"apiKeyHelper":"/opt/night-key"}`, "", "", false},
		"own cloud provider":           {"", "CLAUDE_CODE_USE_BEDROCK=1\n", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			o := importOptions{target: filepath.Join(dir, "settings.json"), settingsFrom: filepath.Join(dir, "op.json"), envFrom: []string{filepath.Join(dir, "env")},
				envFile: filepath.Join(dir, "nightagent.env"), serviceEnv: filepath.Join(dir, "unit")}
			write(t, o.settingsFrom, `{"model":"internal-sonnet","env":{"ANTHROPIC_CUSTOM_HEADERS":"X-Site: a"}}`)
			write(t, o.envFrom[0], terminal)
			write(t, o.envFile, test.envFile)
			write(t, o.serviceEnv, test.unit)
			if test.settings != "" {
				write(t, o.target, test.settings)
			}
			out, err := importOnce(t, o)
			must(t, err)
			env, _ := os.ReadFile(o.envFile)
			settings, _ := os.ReadFile(o.target)
			if copied := strings.Contains(string(env), "op-secret") && strings.Contains(string(settings), "internal-sonnet"); copied != test.copied {
				t.Fatalf("copied = %v, want %v\n%s\n%s\n%s", copied, test.copied, out, env, settings)
			}
			if !test.copied && (string(env) != test.envFile || string(settings) != test.settings || !strings.Contains(out, "its own")) {
				t.Fatalf("the service was changed:\n%s\n%s\n%s", out, env, settings)
			}
			if strings.Contains(out, "night:1") || strings.Contains(out, "op-secret") {
				t.Fatalf("output shows a value:\n%s", out)
			}
		})
	}

	// A proxy counts as set in either spelling, wherever the service sets it.
	dir := t.TempDir()
	o := importOptions{target: filepath.Join(dir, "settings.json"), settingsFrom: filepath.Join(dir, "op.json"), envFrom: []string{filepath.Join(dir, "etc"), filepath.Join(dir, "env")}, envFile: filepath.Join(dir, "nightagent.env")}
	write(t, o.settingsFrom, `{"env":{"http_proxy":"http://op-proxy"}}`)
	write(t, o.envFrom[0], "# site defaults\nexport SSL_CERT_FILE=\"/etc/site.pem\"\nNO_PROXY=.old\nANTHROPIC_MODEL=from-site\n")
	write(t, o.envFrom[1], terminal)
	write(t, o.envFile, "HTTPS_PROXY=http://night-proxy\nHTTP_PROXY=http://night-proxy\nexport ANTHROPIC_MODEL=ignored-by-systemd\n")
	_, err := importOnce(t, o)
	must(t, err)
	env, _ := os.ReadFile(o.envFile)
	settings, _ := os.ReadFile(o.target)
	if strings.Contains(string(env)+string(settings), "op-proxy") {
		t.Fatalf("a second spelling overrides the service's proxy:\n%s\n%s", env, settings)
	}
	for _, line := range []string{"SSL_CERT_FILE='/etc/site.pem'\n", "NO_PROXY='.internal'\n", "ANTHROPIC_MODEL='from-site'\n"} {
		if !strings.Contains(string(env), line) {
			t.Errorf("missing %q in:\n%s", line, env)
		}
	}

	// The installer's own import leaves every service alone that can connect or may know how to.
	script := filepath.Join(dir, "claude")
	write(t, script, "#!/bin/sh\nexport ANTHROPIC_BASE_URL=http://wrapper\n")
	must(t, os.Mkdir(filepath.Join(dir, "signed-in"), 0700))
	write(t, filepath.Join(dir, "signed-in", ".credentials.json"), "{}")
	for name, change := range map[string]func(*importOptions){
		"same gateway": func(o *importOptions) { write(t, o.envFile, "ANTHROPIC_BASE_URL=http://gateway.internal:4000\n") },
		"wrapper":      func(o *importOptions) { o.commands = [][]string{{script, "-p"}} },
		"other name":   func(o *importOptions) { o.commands = [][]string{{"run-claude"}} },
		"signed in":    func(o *importOptions) { o.target = filepath.Join(dir, "signed-in", "settings.json") },
	} {
		only := o
		only.onlyNew, only.commands, only.target, only.envFile = true, [][]string{{"claude"}}, filepath.Join(dir, "only.json"), filepath.Join(dir, "only.env")
		write(t, only.envFile, "VLLM_URL=x\n")
		change(&only)
		before, _ := os.ReadFile(only.envFile)
		out, err := importOnce(t, only)
		must(t, err)
		after, _ := os.ReadFile(only.envFile)
		if _, err := os.Stat(only.target); err == nil || !bytes.Equal(before, after) || !strings.Contains(out, "its own") {
			t.Errorf("%s: the service was changed:\n%s\n%s", name, out, after)
		}
	}
	// A service that runs as the operator shares their file, so only variables are added.
	write(t, o.target, `{"env":{"ANTHROPIC_BASE_URL":"http://gateway.internal:4000"},"hooks":{}}`)
	write(t, filepath.Join(dir, ".credentials.json"), "{}")
	same := importOptions{target: o.target, envFrom: []string{filepath.Join(dir, "same")}, envFile: filepath.Join(dir, "same.env"), onlyNew: true}
	write(t, same.envFrom[0], "NODE_EXTRA_CA_CERTS=/etc/ca.pem\x00CLAUDE_CONFIG_DIR="+dir+"\x00")
	shared, _ := os.ReadFile(o.target)
	_, err = importOnce(t, same)
	must(t, err)
	if now, _ := os.ReadFile(o.target); !bytes.Equal(now, shared) {
		t.Fatal("the operator's own settings changed")
	}
	if env, _ := os.ReadFile(same.envFile); !strings.Contains(string(env), "NODE_EXTRA_CA_CERTS=") || !strings.Contains(string(env), "CLAUDE_CONFIG_DIR=") {
		t.Fatalf("the service lacks the operator's variables:\n%s", env)
	}

	write(t, o.settingsFrom, "{}")
	write(t, o.envFrom[1], "HOME=/root\x00HTTPS_PROXY=http://proxy\x00")
	o.envFrom, o.target, o.envFile = o.envFrom[1:], filepath.Join(dir, "fresh", "settings.json"), filepath.Join(dir, "fresh.env")
	if _, err = importOnce(t, o); err == nil || !strings.Contains(err.Error(), "found no gateway") {
		t.Fatalf("an operator without a gateway must be reported: %v", err)
	}
	managedSettings = filepath.Join(dir, "managed.json")
	t.Cleanup(func() { managedSettings = "/etc/claude-code/managed-settings.json" })
	write(t, managedSettings, `{"env":{"ANTHROPIC_BASE_URL":"http://gateway.internal:4000"}}`)
	_, err = importOnce(t, o)
	must(t, err)
}

func TestClaudeImportEnvironment(t *testing.T) {
	dir := t.TempDir()
	source, envFile := filepath.Join(dir, "env"), filepath.Join(dir, "nightagent.env")
	write(t, source, strings.Join([]string{
		"Welcome to the build host\n", "HOME=/home/op", "PATH=/usr/bin", "ANTHROPIC_BASE_URL=http://gateway.internal:4000",
		"ANTHROPIC_AUTH_TOKEN=a b$c", "NO_PROXY=.internal", "https_proxy=http://proxy:3128", "NODE_EXTRA_CA_CERTS=/etc/pki/ca.pem",
		"CLAUDE_CODE_SSE_PORT=1234", "CLAUDE_CODE_ENTRYPOINT=cli", "CLAUDE_CONFIG_DIR=/home/op/cc", "ANTHROPIC_MODEL=it's", "ANTHROPIC_SMALL_FAST_MODEL=\xff", "API_TIMEOUT_MS=",
		"DISABLE_TELEMETRY=1", "AWS_SECRET_ACCESS_KEY=cloud", "VLLM_TOKEN=x", "",
	}, "\x00"))
	operator := filepath.Join(dir, "operator.json")
	write(t, operator, "{}")
	original := "# Read by systemd.\n# NO_PROXY=example\nVLLM_URL=http://vllm:8000\nDISABLE_TELEMETRY=0"
	must(t, os.WriteFile(envFile, []byte(original), 0600))
	out, err := importOnce(t, importOptions{target: filepath.Join(dir, "none.json"), settingsFrom: operator, envFrom: []string{source}, envFile: envFile})
	must(t, err)
	b, err := os.ReadFile(envFile)
	must(t, err)
	got := string(b)
	if !strings.HasPrefix(got, original+"\n") {
		t.Fatalf("existing lines changed:\n%s", got)
	}
	added := strings.TrimPrefix(got, original+"\n")
	for _, line := range []string{"ANTHROPIC_BASE_URL='http://gateway.internal:4000'\n", "ANTHROPIC_AUTH_TOKEN='a b$c'\n", "NO_PROXY='.internal'\n", "https_proxy='http://proxy:3128'\n", "NODE_EXTRA_CA_CERTS='/etc/pki/ca.pem'\n"} {
		if !strings.Contains(added, line) {
			t.Errorf("missing %q in:\n%s", line, added)
		}
	}
	for _, name := range []string{"HOME", "PATH=", "SSE_PORT", "ENTRYPOINT", "CLAUDE_CONFIG_DIR", "ANTHROPIC_MODEL", "ANTHROPIC_SMALL_FAST_MODEL", "API_TIMEOUT_MS", "DISABLE_TELEMETRY", "AWS_", "VLLM_", "Welcome"} {
		if strings.Contains(added, name) {
			t.Errorf("%s must not be imported:\n%s", name, added)
		}
	}
	if strings.Contains(out, "a b$c") || !strings.Contains(out, "ANTHROPIC_AUTH_TOKEN") || !strings.Contains(out, "ANTHROPIC_MODEL") {
		t.Fatalf("output must name variables, hide values and name the skipped one:\n%s", out)
	}
	if !strings.Contains(out, "Check: NODE_EXTRA_CA_CERTS") {
		t.Fatalf("a certificate the service cannot read must be named:\n%s", out)
	}
	if info, _ := os.Stat(envFile); info.Mode().Perm() != 0600 {
		t.Fatalf("mode changed to %v", info.Mode())
	}
	_, err = importOnce(t, importOptions{target: filepath.Join(dir, "none.json"), settingsFrom: operator, envFrom: []string{source}, envFile: envFile})
	must(t, err)
	if again, _ := os.ReadFile(envFile); string(again) != got {
		t.Fatalf("a repeated import changed the file:\n%s", again)
	}
}

func TestClaudeSetupRefusesExtras(t *testing.T) {
	for name, test := range map[string]struct{ reply, mention string }{
		"new top-level key": {strings.Replace(setupMerged, `"model": "opus",`, `"model": "opus", "apiKeyHelper": "/bin/false",`, 1), "apiKeyHelper"},
		"new environment":   {strings.Replace(setupMerged, `"DISABLE_AUTOUPDATER"`, `"ANTHROPIC_BASE_URL": "https://api.anthropic.com", "DISABLE_AUTOUPDATER"`, 1), "env.ANTHROPIC_BASE_URL"},
		"new empty list":    {strings.Replace(setupMerged, `"model": "opus",`, `"model": "opus", "availableModels": [],`, 1), "availableModels"},
		"new array entry":   {strings.Replace(setupMerged, `"Bash(git push:*)"`, `"Bash(git push:*)", "Bash(curl:*)"`, 1), "permissions.deny"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSetupFixture(t, setupCurrent)
			f.reply(t, test.reply)
			_, err := f.run(false)
			if err == nil || !strings.Contains(err.Error(), test.mention) || strings.Contains(err.Error(), "api.anthropic.com") {
				t.Fatalf("expected refusal naming %q only, got %v", test.mention, err)
			}
			assertUnchanged(t, f, setupCurrent)
		})
	}
	t.Run("merged hook matcher is fine", func(t *testing.T) {
		current, wanted := `{"hooks":{"Stop":[{"matcher":"x","hooks":[{"command":"a"}]}]}}`, `{"hooks":{"Stop":[{"matcher":"x","hooks":[{"command":"b"}]}]}}`
		merged := `{"hooks":{"Stop":[{"matcher":"x","hooks":[{"command":"a"},{"command":"b"}]}]}}`
		var trees [3]map[string]any
		for i, text := range []string{current, wanted, merged} {
			must(t, json.Unmarshal([]byte(text), &trees[i]))
		}
		must(t, checkMerge(trees[0], trees[1], trees[2], nil))
	})
	for name, list := range map[string]string{"allow": "Bash(git push:*)", "ask": "Bash(git push *)"} {
		t.Run("user's "+name+" rule wins over our deny", func(t *testing.T) {
			current := `{"permissions":{"` + name + `":["` + list + `"]}}`
			f := newSetupFixture(t, current)
			f.reply(t, `{"env":{"DISABLE_AUTOUPDATER":"1"},"permissions":{"`+name+`":["`+list+`"]}}`)
			out, err := f.run(false)
			must(t, err)
			if strings.Contains(f.prompt(t), `"deny"`) || !strings.Contains(out, "Kept your value: permissions."+name) {
				t.Fatalf("deny rule still requested:\n%s", out)
			}
			if _, denied := readSettingsFile(t, f.target)["permissions"].(map[string]any)["deny"]; denied {
				t.Fatal("deny rule written over the user's own rule")
			}
		})
	}
}

func TestDoctorClaudeSettings(t *testing.T) {
	dir := t.TempDir()
	target, ca := filepath.Join(dir, "settings.json"), filepath.Join(dir, "ca.pem")
	write(t, ca, "certificate")
	none := func(string) string { return "" }
	check := func(contents string, env func(string) string) error {
		write(t, target, contents)
		_, err := inspectClaudeSettings(target, env)
		return err
	}
	if note, err := inspectClaudeSettings(filepath.Join(dir, "missing.json"), none); err != nil || !strings.Contains(note, "missing.json") {
		t.Fatalf("missing settings: %q %v", note, err)
	}
	must(t, check(`{"env":{"NODE_EXTRA_CA_CERTS":"`+ca+`"},"apiKeyHelper":"echo key"}`, none))
	for name, test := range map[string]struct {
		contents, mention string
		env               func(string) string
	}{
		"broken JSON":             {"{", target, none},
		"missing certificate":     {`{"env":{"NODE_EXTRA_CA_CERTS":"/nope/ca.pem"}}`, "NODE_EXTRA_CA_CERTS", none},
		"missing in service env":  {`{}`, "SSL_CERT_FILE", func(name string) string { return map[string]string{"SSL_CERT_FILE": "/nope/ca.pem"}[name] }},
		"missing helper":          {`{"apiKeyHelper":"/nope/helper --flag"}`, "apiKeyHelper", none},
		"missing helper at home":  {`{"apiKeyHelper":"~/bin/key"}`, "apiKeyHelper", func(name string) string { return map[string]string{"HOME": "/nope"}[name] }},
		"missing helper script":   {`{"apiKeyHelper":"python3 /nope/key.py"}`, "apiKeyHelper", none},
		"helper is not a program": {`{"apiKeyHelper":"` + ca + `"}`, "apiKeyHelper", none},
	} {
		if err := check(test.contents, test.env); err == nil || !strings.Contains(err.Error(), test.mention) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read every file")
	}
	write(t, target, "{}")
	must(t, os.Chmod(target, 0))
	if _, err := inspectClaudeSettings(target, none); err == nil || !strings.Contains(err.Error(), "cannot read "+target) || !strings.Contains(err.Error(), "chown") {
		t.Fatalf("unreadable settings: %v", err)
	}
}
