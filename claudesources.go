package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// connection names what decides where Claude connects and who it signs in as.
var connection = []string{
	"ANTHROPIC_BASE_URL", "ANTHROPIC_BEDROCK_BASE_URL", "ANTHROPIC_VERTEX_BASE_URL", "ANTHROPIC_FOUNDRY_BASE_URL",
	"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	"ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", keyHelper,
}

const keyHelper = "apiKeyHelper"

// managedSettings applies to every account on the host. A variable for tests.
var managedSettings = "/etc/claude-code/managed-settings.json"

func isGateway(name string) bool {
	return strings.HasSuffix(name, "_BASE_URL") || isCloudProvider(name)
}

func isCloudProvider(name string) bool { return strings.HasPrefix(name, "CLAUDE_CODE_USE_") }

func isCredential(name string) bool { return slices.Contains(connection, name) && !isGateway(name) }

// claudeSources is everything that configures Claude for one account.
type claudeSources struct {
	settings map[string]any    // settings.json
	env      map[string]string // the process environment
	cloud    []string          // names of cloud variables, which are never copied
	program  string            // where the claude command is, or ""
}

// value looks name up as Claude does: the env block in settings.json wins over the environment.
func (c claudeSources) value(name string) (string, bool) {
	if name == keyHelper {
		helper, ok := c.settings[name].(string)
		return helper, ok
	}
	configured, _ := c.settings["env"].(map[string]any)
	if value, ok := configured[name]; ok {
		return fmt.Sprint(value), true
	}
	value, ok := c.env[name]
	return value, ok
}

// has reports whether the account sets name, for a proxy in either spelling.
// An empty gateway or token counts as missing, as it does for Claude.
func (c claudeSources) has(name string) bool {
	if value, ok := c.value(name); ok && slices.Contains(connection, name) {
		return value != ""
	} else if ok || !proxyVariable.MatchString(name) {
		return ok
	}
	_, upper := c.value(strings.ToUpper(name))
	_, lower := c.value(strings.ToLower(name))
	return upper || lower
}

// connects reports whether c sets a part of the connection that kind accepts.
func (c claudeSources) connects(kind func(string) bool) bool {
	return slices.ContainsFunc(connection, func(name string) bool { return kind(name) && c.has(name) })
}

func anyPart(string) bool { return true }

// ownConnection names what c sets to reach its provider that differs from other.
func (c claudeSources) ownConnection(other claudeSources) []string {
	var names []string
	for _, name := range connection {
		mine, _ := c.value(name)
		theirs, _ := other.value(name)
		if mine != "" && strings.TrimRight(mine, "/") != strings.TrimRight(theirs, "/") {
			names = append(names, name)
		}
	}
	return names
}

// only returns c without the settings and variables that keep refuses.
func (c claudeSources) only(keepSetting, keepVariable func(string) bool) claudeSources {
	kept := claudeSources{settings: map[string]any{}, env: map[string]string{}}
	for name, value := range c.settings {
		if name != "env" && keepSetting(name) {
			kept.settings[name] = value
		}
	}
	block := map[string]any{}
	configured, _ := c.settings["env"].(map[string]any)
	for name, value := range configured {
		if keepVariable(name) {
			block[name] = value
		}
	}
	if len(block) > 0 {
		kept.settings["env"] = block
	}
	for name, value := range c.env {
		if keepVariable(name) {
			kept.env[name] = value
		}
	}
	return kept
}

// gaps names what other sets to connect and c does not.
func (c claudeSources) gaps(other claudeSources) []string {
	var names []string
	for name := range other.settings {
		if name != "env" && c.settings[name] == nil && !slices.Contains(behavior, name) {
			names = append(names, name)
		}
	}
	configured, _ := other.settings["env"].(map[string]any)
	for name := range configured {
		if !c.has(name) {
			names = append(names, name)
		}
	}
	for name := range other.env {
		if !c.has(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// ownText is what a script holds that decides itself where Claude connects: it names a variable for
// that, or it reads another file that can.
var ownText = regexp.MustCompile(`(?m)ANTHROPIC_|CLAUDE_CODE_USE_|CLAUDE_CODE_OAUTH_|CLAUDE_CONFIG_DIR|--settings|\.env\b|(?:^|[;&|({])\s*(?:\.|source)\s|(?:export|env)\s+"?(?:\$\(|\x60)`)

// ownFlag is an argument that names a file with a connection. Any other argument can be a permission
// rule or a prompt, and its words mean nothing here.
var ownFlag = regexp.MustCompile(`^--(?:settings|env-file|env-file-if-exists)(?:=|$)`)

const (
	scriptLimit  = 64 << 10
	claudeHeader = 1 << 10 // the start of Claude's own script, which holds its copyright line
)

// harnessCommands are the commands for a new and for a saved session, with the extra arguments in them.
func harnessCommands(s *settings) [][]string {
	return [][]string{harnessTemplate(s, "", nil, false), harnessTemplate(s, "", nil, true)}
}

// otherHarness reports whether command is a known harness that is not Claude Code.
func otherHarness(command []string) bool {
	return len(command) > 0 && slices.ContainsFunc(harnessPresets(), func(preset harnessPreset) bool {
		return preset.Command[0] != "claude" && preset.Command[0] == filepath.Base(command[0])
	})
}

// isClaudeCode reports whether a script is Claude Code as npm installs it. It names every variable
// that Claude knows, so ownText says nothing about it.
func isClaudeCode(path, text string) bool {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	return strings.Contains(path, "/@anthropic-ai/claude-code/") || strings.Contains(text[:min(len(text), claudeHeader)], "(c) Anthropic PBC")
}

// scriptOf returns the program a command starts, or the script when that program is Node.
func scriptOf(command []string) string {
	program, err := exec.LookPath(command[0])
	if err != nil {
		program = command[0]
	}
	if filepath.Base(program) != "node" {
		return program
	}
	script := slices.IndexFunc(command[1:], func(word string) bool { return !strings.HasPrefix(word, "-") })
	if script < 0 {
		return program
	}
	return command[1+script]
}

// commandConnection names the part of the commands that can set a connection of its own, or returns "".
// Only Claude itself is sure to have none. Another program or script cannot be judged by its text
// alone, because it can start one that sets a gateway.
func commandConnection(commands [][]string) string {
	const setting = "harness.command"
	for _, command := range commands {
		if len(command) == 0 {
			continue
		}
		if slices.ContainsFunc(command, ownFlag.MatchString) {
			return setting
		}
		program := scriptOf(command)
		text := readScript(program)
		switch {
		case isClaudeCode(program, text):
		case ownText.MatchString(text):
			return "connection in " + program
		case filepath.Base(program) != "claude":
			return setting
		}
	}
	return ""
}

// loadManagedSettings reads the managed settings and their drop-ins. A later file wins, variable by variable.
func loadManagedSettings() (map[string]any, error) {
	dropins, err := filepath.Glob(strings.TrimSuffix(managedSettings, ".json") + ".d/*.json")
	problems := []error{err}
	merged, env := map[string]any{}, map[string]any{}
	for _, path := range append([]string{managedSettings}, dropins...) {
		file, err := loadClaudeSettings(path)
		problems = append(problems, err)
		for name, value := range file.tree {
			merged[name] = value
		}
		variables, _ := file.tree["env"].(map[string]any)
		for name, value := range variables {
			env[name] = value
		}
	}
	return withValue(merged, "env", env), errors.Join(problems...)
}

// readScript returns the start of a script, or "" for any other file.
func readScript(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, scriptLimit))
	if err != nil || !strings.HasPrefix(string(raw), "#!") {
		return ""
	}
	return string(raw)
}
