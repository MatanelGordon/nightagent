package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The installer's import leaves a service alone that can connect. It must then say what is missing,
// and it must look at how the service really connects.
func TestClaudeImportOnlyNew(t *testing.T) {
	const (
		terminal = "ANTHROPIC_BASE_URL=http://gateway\x00ANTHROPIC_AUTH_TOKEN=op-secret\x00HTTPS_PROXY=http://op-proxy\x00"
		keyOnly  = "ANTHROPIC_API_KEY=op-secret\x00NODE_EXTRA_CA_CERTS=/etc/ca.pem\x00"
		gateway  = "ANTHROPIC_BASE_URL='http://gateway'\n"
		token    = "ANTHROPIC_AUTH_TOKEN='op-secret'\n"
		proxy    = "HTTPS_PROXY='http://op-proxy'\n"
	)
	for name, test := range map[string]struct {
		terminal, env    string
		managed, dropin  string
		claude           string   // the claude on the service's PATH
		command, resume  []string // default claude, and nothing
		signedIn, shared bool
		says             []string
		copied, left     []string // in nightagent.env
		model            bool     // the operator's model is copied
	}{
		"the same token without a gateway": {env: "ANTHROPIC_AUTH_TOKEN=op-secret\n", says: []string{"its own ANTHROPIC_AUTH_TOKEN", "lacks what the operator has: ANTHROPIC_BASE_URL, HTTPS_PROXY, model", "--import-claude"}, left: []string{gateway, proxy}},
		"another gateway":                  {env: "ANTHROPIC_BASE_URL=http://night\n", says: []string{"its own ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN, HTTPS_PROXY, model", "by hand"}, left: []string{token, proxy}},
		"only the model is missing":        {env: "ANTHROPIC_BASE_URL=http://gateway\nANTHROPIC_AUTH_TOKEN=op-secret\nhttps_proxy=http://night\n", says: []string{"lacks what the operator has: model"}, left: []string{proxy}},
		"a plain Claude":                   {claude: "#!/usr/bin/env node\n// (c) Anthropic PBC.\nprocess.env.ANTHROPIC_BASE_URL\n", copied: []string{gateway, token, proxy}, model: true},
		"a script that only starts Claude": {claude: "#!/bin/sh\nexec /opt/claude/claude \"$@\"\n", copied: []string{gateway, token, proxy}, model: true},
		"a script with its own gateway":    {claude: "#!/bin/sh\nexport ANTHROPIC_BASE_URL=http://night\n", says: []string{"its own connection in ", "--import-claude"}, left: []string{gateway, token}},
		"a script that reads a file":       {claude: "#!/bin/bash\nset -a; . /etc/site/claude\nexec claude.real\n", says: []string{"its own connection in "}, left: []string{gateway, token}},
		"node with Claude":                 {command: []string{"node", "--no-warnings", "DIR/cli.js", "-p"}, copied: []string{gateway, token, proxy}, model: true},
		"node with a launcher":             {command: []string{"node", "DIR/launch.js"}, says: []string{"its own harness.command"}, left: []string{gateway, token}},
		"a Node launcher":                  {command: []string{"DIR/launch.js"}, says: []string{"its own harness.command"}, left: []string{gateway, token}},
		"a Node launcher with a gateway":   {command: []string{"site.js"}, says: []string{"its own connection in "}, left: []string{gateway, token}},
		"a Node script named claude":       {claude: "#!/usr/bin/env node\nprocess.env.ANTHROPIC_BASE_URL = 'http://night'\n", says: []string{"its own connection in "}, left: []string{gateway, token}},
		"a shell in a folder of Node":      {claude: "#!/opt/nodetools/bash\nexport ANTHROPIC_BASE_URL=http://night\n", says: []string{"its own connection in "}, left: []string{gateway, token}},
		"a gateway in the command":         {command: []string{"env", "ANTHROPIC_BASE_URL=http://night", "claude"}, says: []string{"its own harness.command"}, left: []string{gateway, token}},
		"a settings file in the command":   {command: []string{"claude", "--settings", "/etc/site-claude.json", "-p"}, says: []string{"its own harness.command"}, left: []string{gateway, token}},
		"flags that name other files":      {command: []string{"claude", "--disallowedTools", "Read(./.env)", "--append-system-prompt", "Only the repository (source files)."}, copied: []string{gateway, token, proxy}, model: true},
		"a settings file after a sign":     {command: []string{"claude", "--settings=/etc/site-claude.json"}, says: []string{"its own harness.command"}, left: []string{gateway, token}},
		"variables from a file for Node":   {command: []string{"node", "--env-file=/etc/site", "DIR/cli.js"}, says: []string{"its own harness.command"}, left: []string{gateway, token}},
		"a script that exports a file":     {claude: "#!/bin/sh\nexport $(cat /etc/site/claude.conf)\nexec /opt/claude/claude \"$@\"\n", says: []string{"its own connection in "}, left: []string{gateway, token}},
		"a gateway in the resume command":  {resume: []string{"env", "ANTHROPIC_BASE_URL=http://night", "claude"}, says: []string{"its own harness.command"}, left: []string{gateway, token}},
		"a launcher with another name":     {command: []string{"launch"}, says: []string{"its own harness.command", "Not set outside that command: ANTHROPIC_AUTH_TOKEN, ANTHROPIC_BASE_URL", "--import-claude, which wins over what the command sets"}, left: []string{gateway, token}},
		"another harness":                  {command: []string{"/opt/tools/codex", "exec"}, says: []string{"NightAgent runs codex, not Claude Code"}, left: []string{gateway, token}},
		"a managed drop-in that signs in":  {dropin: `{"env":{"ANTHROPIC_AUTH_TOKEN":"site"}}`, copied: []string{proxy}, left: []string{gateway, token}},
		"a cloud provider":                 {terminal: "CLAUDE_CODE_USE_BEDROCK=1\x00AWS_REGION=eu-west-1\x00AWS_PROFILE=op-secret\x00", says: []string{"AWS_PROFILE, AWS_REGION"}, copied: []string{"CLAUDE_CODE_USE_BEDROCK='1'\n"}, left: []string{"AWS_"}, model: true},
		"managed settings that sign in":    {managed: `{"apiKeyHelper":"/opt/key","env":{"ANTHROPIC_BASE_URL":"http://site"}}`, says: []string{"managed settings connect Claude: ANTHROPIC_AUTH_TOKEN, model."}, copied: []string{proxy}, left: []string{gateway, token}},
		"a managed gateway without a key":  {managed: `{"env":{"ANTHROPIC_BASE_URL":"http://site"}}`, copied: []string{token, proxy}, left: []string{gateway}, model: true},
		"a shared account with a sign-in":  {terminal: keyOnly, shared: true, signedIn: true, says: []string{"is signed in: ANTHROPIC_API_KEY"}, copied: []string{"NODE_EXTRA_CA_CERTS='/etc/ca.pem'\n"}, left: []string{"ANTHROPIC_API_KEY="}},
		"an old sign-in behind a gateway":  {shared: true, signedIn: true, copied: []string{gateway, token, proxy}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			at := func(name string) string { return filepath.Join(dir, name) }
			if test.terminal == "" {
				test.terminal = terminal
			}
			if test.claude == "" {
				test.claude = "\x7fELF"
			}
			must(t, os.WriteFile(at("claude"), []byte(test.claude), 0755))
			must(t, os.WriteFile(at("node"), []byte("\x7fELF"), 0755))
			must(t, os.WriteFile(at("launch"), []byte("#!/bin/sh\nexec /opt/site/start \"$@\"\n"), 0755))
			must(t, os.WriteFile(at("launch.js"), []byte("#!/usr/bin/env node\nrequire('./start')\n"), 0755))
			must(t, os.WriteFile(at("site.js"), []byte("#!/usr/bin/env node\nprocess.env.ANTHROPIC_BASE_URL = 'http://night'\n"), 0755))
			must(t, os.WriteFile(at("cli.js"), []byte("#!/usr/bin/env node\n// (c) Anthropic PBC.\nprocess.env.ANTHROPIC_BASE_URL\n"), 0755))
			t.Setenv("PATH", dir)
			managed := managedSettings
			managedSettings = at("managed.json")
			t.Cleanup(func() { managedSettings = managed })
			if test.managed != "" {
				write(t, managedSettings, test.managed)
			}
			if test.dropin != "" {
				must(t, os.Mkdir(at("managed.d"), 0700))
				write(t, at("managed.d/10-site.json"), test.dropin)
			}
			o := importOptions{target: at("settings.json"), settingsFrom: at("op.json"), envFrom: []string{at("terminal")}, envFile: at("nightagent.env"), onlyNew: true, commands: [][]string{{"claude", "-p"}}}
			if test.command != nil {
				command := make([]string, len(test.command))
				for i, word := range test.command {
					command[i] = strings.Replace(word, "DIR", dir, 1)
				}
				o.commands = [][]string{command}
			}
			if test.resume != nil {
				o.commands = append(o.commands, test.resume)
			}
			write(t, o.envFrom[0], test.terminal)
			write(t, o.envFile, test.env)
			write(t, o.settingsFrom, `{"model":"internal-sonnet","hooks":{}}`)
			if test.shared {
				o.settingsFrom = ""
			}
			if test.signedIn {
				write(t, at(".credentials.json"), "{}")
			}
			out, err := importOnce(t, o)
			must(t, err)
			raw, _ := os.ReadFile(o.envFile)
			env := string(raw)
			settings, _ := os.ReadFile(o.target)
			for _, line := range test.copied {
				if !strings.Contains(env, line) {
					t.Errorf("missing %q in:\n%s", line, env)
				}
			}
			for _, line := range test.left {
				if strings.Contains(env, line) {
					t.Errorf("%q was copied:\n%s", line, env)
				}
			}
			for _, text := range test.says {
				if !strings.Contains(out, text) {
					t.Errorf("no %q in:\n%s", text, out)
				}
			}
			if copied := strings.Contains(string(settings), "internal-sonnet"); copied != test.model {
				t.Errorf("model copied = %v, want %v", copied, test.model)
			}
			if len(test.copied) == 0 && (env != test.env || len(settings) > 0) {
				t.Errorf("the service was changed:\n%s\n%s", env, settings)
			}
			if strings.Contains(out, "op-secret") || strings.Contains(out, "http://night") {
				t.Errorf("output shows a value:\n%s", out)
			}
		})
	}
}

func TestClaudeImportSources(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	o := importOptions{target: at("settings.json"), settingsFrom: at("op.json"), envFrom: []string{at("terminal")}, envFile: at("nightagent.env"), onlyNew: true}
	// Without a gateway of the operator, their model would only change what the service uses.
	write(t, o.settingsFrom, `{"model":"internal-sonnet","env":{"ANTHROPIC_MODEL":"x","NO_PROXY":".internal"}}`)
	write(t, o.envFrom[0], "HTTPS_PROXY=http://op-proxy\x00")
	// The service reads its variables through a link, which must stay one.
	write(t, at("site.env"), "VLLM_URL=x\n")
	must(t, os.Symlink(at("site.env"), o.envFile))
	if out, err := importOnce(t, o); err == nil || !strings.Contains(out, "Left out, because the operator has no gateway, token or key helper: ANTHROPIC_MODEL, model.") {
		t.Errorf("a missing gateway must be reported: %v\n%s", err, out)
	}
	settings, _ := os.ReadFile(o.target)
	if strings.Contains(string(settings), "internal-sonnet") || strings.Contains(string(settings), "ANTHROPIC_MODEL") || !strings.Contains(string(settings), ".internal") {
		t.Errorf("settings = %s", settings)
	}
	if info, err := os.Lstat(o.envFile); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v", err)
	}
	if env, _ := os.ReadFile(at("site.env")); !strings.Contains(string(env), "HTTPS_PROXY='http://op-proxy'\n") || !strings.HasPrefix(string(env), "VLLM_URL=x\n") {
		t.Errorf("site.env = %s", env)
	}
	all := o
	all.onlyNew = false
	_, _ = importOnce(t, all)
	if settings, _ := os.ReadFile(o.target); !strings.Contains(string(settings), "internal-sonnet") {
		t.Errorf("--import-claude must add what was left out: %s", settings)
	}
	// A file that an installation could not read must come with the way out, also the next time.
	write(t, o.envFrom[0], "ANTHROPIC_BASE_URL=http://gateway\x00NODE_EXTRA_CA_CERTS=/nope/ca.pem\x00")
	for _, time := range []string{"first", "second"} {
		if out, err := importOnce(t, o); err != nil || !strings.Contains(out, "Check: NODE_EXTRA_CA_CERTS") {
			t.Errorf("%s installation: a certificate out of reach is not named: %v\n%s", time, err, out)
		}
	}
	if os.Geteuid() != 0 {
		must(t, os.Chmod(o.target, 0))
		if _, err := importOnce(t, o); err == nil || !strings.Contains(err.Error(), "Fix: sudo chmod u+rwX "+o.target) {
			t.Errorf("unreadable settings: %v", err)
		}
	}
	write(t, o.settingsFrom, "{broken")
	if _, err := importOnce(t, o); err == nil || !strings.Contains(err.Error(), "the operator's settings") {
		t.Errorf("broken settings must be traced to the operator: %v", err)
	}
}

// A copied token is as private in a file that was there before as in a new one.
func TestClaudeImportStaysPrivate(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	o := importOptions{target: at("settings.json"), settingsFrom: at("op.json"), envFile: at("nightagent.env"), onlyNew: true}
	write(t, o.settingsFrom, operatorSettings)
	write(t, o.target, `{"theme":"dark"}`)
	must(t, os.Chmod(o.target, 0644))
	out, err := importOnce(t, o)
	must(t, err)
	info, err := os.Stat(o.target)
	must(t, err)
	if raw, _ := os.ReadFile(o.target); info.Mode().Perm() != 0600 || !strings.Contains(string(raw), "op-secret") || !strings.Contains(string(raw), "dark") {
		t.Errorf("mode %v, settings %s\n%s", info.Mode().Perm(), raw, out)
	}
}

// A folder that nobody can write must not look like a finished copy.
func TestClaudeImportUnwritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write everywhere")
	}
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	o := importOptions{target: at("claude/settings.json"), settingsFrom: at("op.json"), envFrom: []string{at("terminal")}, envFile: at("nightagent.env"), onlyNew: true}
	write(t, o.settingsFrom, operatorSettings)
	write(t, o.envFrom[0], "HTTPS_PROXY=http://op-proxy\x00")
	must(t, os.Mkdir(at("claude"), 0500))
	out, err := importOnce(t, o)
	if err == nil || !strings.Contains(err.Error(), "cannot write "+o.target) || !strings.Contains(err.Error(), "Fix: sudo chmod u+rwX "+at("claude")) || strings.Contains(out, "Copied") {
		t.Errorf("%v\n%s", err, out)
	}
	// Half a connection would look like one of its own to the next installation.
	if raw, _ := os.ReadFile(o.envFile); len(raw) > 0 {
		t.Errorf("variables were copied without the settings: %s", raw)
	}
}

// The gateway of the operator can hide in the script that starts their Claude.
func TestClaudeImportOperatorWrapper(t *testing.T) {
	const wrapper = "#!/bin/sh\nexport ANTHROPIC_BASE_URL=http://op\nexec claude.real\n"
	for name, test := range map[string]struct {
		script, settings, env string
		warns                 bool
	}{
		"a wrapper and a token":     {wrapper, `{"env":{"ANTHROPIC_AUTH_TOKEN":"op-secret"}}`, "", true},
		"the next installation":     {wrapper, `{"env":{"ANTHROPIC_AUTH_TOKEN":"op-secret"}}`, "ANTHROPIC_AUTH_TOKEN=op-secret\n", true},
		"a gateway in the settings": {wrapper, `{"env":{"ANTHROPIC_AUTH_TOKEN":"op-secret","ANTHROPIC_BASE_URL":"http://op"}}`, "", false},
		"a gateway of the service":  {wrapper, `{"env":{"ANTHROPIC_AUTH_TOKEN":"op-secret"}}`, "ANTHROPIC_BASE_URL=http://night\n", false},
		"a plain script":            {"#!/bin/sh\nexec /opt/claude/claude\n", `{"env":{"ANTHROPIC_AUTH_TOKEN":"op-secret"}}`, "", false},
		"Claude itself":             {"#!/usr/bin/env node\n// (c) Anthropic PBC.\nprocess.env.ANTHROPIC_BASE_URL\n", `{"env":{"ANTHROPIC_AUTH_TOKEN":"op-secret"}}`, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			at := func(name string) string { return filepath.Join(dir, name) }
			o := importOptions{target: at("settings.json"), settingsFrom: at("op.json"), envFrom: []string{at("terminal")}, envFile: at("nightagent.env"), operatorClaude: at("claude"), onlyNew: true}
			write(t, o.settingsFrom, test.settings)
			write(t, o.envFrom[0], "NIGHTAGENT_CLAUDE=/home/op/bin/claude\x00")
			write(t, o.envFile, test.env)
			write(t, o.operatorClaude, test.script)
			out, err := importOnce(t, o)
			must(t, err)
			if warned := strings.Contains(out, "Check: /home/op/bin/claude is a script that can set a gateway"); warned != test.warns {
				t.Errorf("warned = %v:\n%s", warned, out)
			}
		})
	}
}

// Variables of a cloud provider are named until the service has them.
func TestClaudeImportNamesCloudVariables(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	o := importOptions{target: at("settings.json"), settingsFrom: at("op.json"), envFrom: []string{at("terminal")}, envFile: at("nightagent.env"), onlyNew: true}
	write(t, o.settingsFrom, "{}")
	write(t, o.envFrom[0], "CLAUDE_CODE_USE_BEDROCK=1\x00AWS_REGION=eu-west-1\x00AWS_PROFILE=op-secret\x00")
	for _, test := range []struct{ env, names string }{
		{"", ": AWS_PROFILE, AWS_REGION\n"},
		{"CLAUDE_CODE_USE_BEDROCK=1\n", ": AWS_PROFILE, AWS_REGION\n"},
		{"CLAUDE_CODE_USE_BEDROCK=1\nAWS_REGION=x\n", ": AWS_PROFILE\n"},
		{"CLAUDE_CODE_USE_BEDROCK=1\nAWS_REGION=x\nAWS_PROFILE=x\n", ""},
		{"ANTHROPIC_BASE_URL=http://night\n", ""},
	} {
		write(t, o.envFile, test.env)
		out, err := importOnce(t, o)
		must(t, err)
		if test.names == "" && strings.Contains(out, "AWS_") || !strings.Contains(out, test.names) {
			t.Errorf("with %q:\n%s", test.env, out)
		}
	}
}

// --import-claude has nothing to give to another harness either.
func TestClaudeImportOtherHarness(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	o := importOptions{target: at("settings.json"), settingsFrom: at("op.json"), envFile: at("nightagent.env"), commands: [][]string{{"codex", "exec"}}}
	write(t, o.settingsFrom, operatorSettings)
	out, err := importOnce(t, o)
	must(t, err)
	if _, err := os.Stat(o.target); err == nil || !strings.Contains(out, "NightAgent runs codex, not Claude Code") {
		t.Errorf("settings were copied: %v\n%s", err, out)
	}
}

// Advice to change an owner must never name a file that can belong to the operator.
func TestAccessAdvice(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every file")
	}
	home := t.TempDir()
	target := filepath.Join(home, ".claude")
	must(t, os.Symlink("/etc", target))
	for _, path := range []string{filepath.Join(target, "master.passwd"), filepath.Join(target, "shadow"), "/etc/hosts", "/nope/settings.json"} {
		if advice := accessAdvice(path, "night"); strings.Contains(advice, "chown") || !strings.Contains(advice, "--user") {
			t.Errorf("%s: %s", path, advice)
		}
	}
}
