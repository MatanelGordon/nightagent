package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// startEnviron is the environment the tests began with: that of whoever runs
// them. No test may take its values for secrets, so the log searches only the
// variables that a test set, and Claude's settings only where a test put them.
var startEnviron = map[string]bool{}

func init() {
	for _, entry := range os.Environ() {
		startEnviron[entry] = true
	}
	secretEnviron, rereadEnviron, claudeSecretFiles = testEnviron, true, testClaudeFiles
	events.mu.Lock()
	events.environ, events.reread = testEnviron, true
	events.env = environmentSecrets(testEnviron())
	events.rebuild()
	events.mu.Unlock()
}

// testEnviron is the environment without what it held at the start.
func testEnviron() []string {
	var set []string
	for _, entry := range os.Environ() {
		if !startEnviron[entry] {
			set = append(set, entry)
		}
	}
	return set
}

// testClaudeFiles are the Claude settings that a test chose: in a
// CLAUDE_CONFIG_DIR that it set, and managed ones in a place of its own.
func testClaudeFiles() []string {
	var paths []string
	if managedSettings != "/etc/claude-code/managed-settings.json" {
		paths = append(paths, managedSettings)
	}
	for _, entry := range testEnviron() {
		if dir, ok := strings.CutPrefix(entry, "CLAUDE_CONFIG_DIR="); ok && dir != "" {
			paths = append(paths, filepath.Join(dir, "settings.json"))
		}
	}
	return paths
}

// TestScrubTestEnvironment: the tests never search the environment they began
// with, only what they set.
func TestScrubTestEnvironment(t *testing.T) {
	t.Setenv("NIGHTAGENT_TEST_SET_TOKEN", "set-by-this-test")
	found := map[string]bool{}
	for _, entry := range testEnviron() {
		if startEnviron[entry] {
			t.Errorf("the environment of the start is searched: %.20s…", entry)
		}
		found[entry] = true
	}
	if !found["NIGHTAGENT_TEST_SET_TOKEN=set-by-this-test"] {
		t.Error("what the test set is not searched")
	}
	if got := events.scrubber().line("set-by-this-test"); got != hidden {
		t.Errorf("scrubbed: %q", got)
	}
}

// TestScrubEnvironmentRead: the service reads its environment for secrets at
// open and configure only, and not for every scrubber.
func TestScrubEnvironmentRead(t *testing.T) {
	environ := []string{"FIRST_API_TOKEN=first-secret-1", "PATH=/usr/bin"}
	reads := 0
	l := newTestLog(t, testSettings(t, nil), time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC))
	l.environ = func() []string {
		reads++
		return environ
	}
	l.reread = false
	l.open(l.s)
	for i := 0; i < 3; i++ {
		if got := l.scrubber().line("first-secret-1"); got != hidden {
			t.Fatalf("scrubbed: %q", got)
		}
	}
	if reads != 1 {
		t.Errorf("the environment was read %d times for an open and three scrubbers", reads)
	}
	environ = append(environ, "LATER_API_TOKEN=later-secret-2")
	if got := l.scrubber().line("later-secret-2"); got != "later-secret-2" {
		t.Errorf("read again before configure: %q", got)
	}
	l.configure(l.s)
	if got := l.scrubber().line("first-secret-1 later-secret-2"); got != hidden+" "+hidden || reads != 2 {
		t.Errorf("after configure, read %d times: %q", reads, got)
	}
}

// TestScrubNames: a variable of the environment or of env in Claude's
// settings is secret when a word of its name says so, not when its name only
// contains such letters, as GIT_AUTHOR_NAME and SSH_AUTH_SOCK do.
func TestScrubNames(t *testing.T) {
	secret := []string{
		"TOKEN", "GITHUB_TOKEN", "GH_TOKEN", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "AWS_SESSION_TOKEN", "AUTH_TOKEN",
		"ANTHROPIC_API_KEY", "OPENAI_APIKEY", "AWS_SECRET_ACCESS_KEY", "AWS_ACCESS_KEY_ID", "SSH_PRIVATE_KEY", "SECRET_KEY_BASE",
		"CLIENT_SECRET", "client_secret", "DB_PASSWORD", "PGPASSWORD", "SMTP_PASSWD", "GOOGLE_APPLICATION_CREDENTIALS", "GIT_CREDENTIAL",
		"SESSION_COOKIE", "CLAUDE_SESSION", "my-api-key", "NIGHTAGENT_REPORT_TOKEN",
	}
	plain := []string{
		"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "SSH_AUTH_SOCK", "XAUTHORITY",
		"TOKENIZERS_PARALLELISM", "KEYBOARD_LAYOUT", "SSH_KEY_PATH", "PWD", "OLDPWD", "DBUS_SESSION_BUS_ADDRESS", "AUTHOR", "MONKEY_PATCH", "PATH",
	}
	value := "long-enough-value"
	var claude []string
	for _, c := range []struct {
		names []string
		want  int
	}{{secret, 1}, {plain, 0}} {
		for _, name := range c.names {
			if got := environmentSecrets([]string{name + "=" + value}); len(got) != c.want {
				t.Errorf("%s: %d values", name, len(got))
			}
			claude = append(claude, `"`+name+`":"`+name+"-"+value+`"`)
		}
	}
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	must(t, os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"env":{`+strings.Join(claude, ",")+`}}`), 0600))
	values, _ := readClaude()
	if len(values) != len(secret) {
		t.Errorf("Claude's settings: %d secrets, want %d", len(values), len(secret))
	}
	for _, found := range values {
		for _, name := range plain {
			if found == name+"-"+value {
				t.Errorf("Claude's %s was taken for a secret", name)
			}
		}
	}
	// The pattern of the Claude settings merge stays as it was.
	if !secretKey.MatchString("authorization") {
		t.Error("the merge no longer hides authorization")
	}

	// A neutral author of commits is in no record hidden.
	t.Setenv("GIT_AUTHOR_NAME", "NightAgent")
	t.Setenv("GIT_COMMITTER_EMAIL", "noreply@nightagent.invalid")
	t.Setenv("SSH_AUTH_SOCK", "/run/user/1000/ssh-agent.socket")
	t.Setenv("NIGHTLY_API_TOKEN", "envsec88")
	l := openTestLog(t, time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC), nil)
	l.emit(serviceStarted, where{}, "NightAgent 0.2.0 listening on 127.0.0.1:8080", fields{"version": "0.2.0", "mode": "serve", "address": "127.0.0.1:8080", "previous_stop": "none", "runs": 0})
	l.emit(worktreeCreated, where{Run: "r"}, "Worktree made by NightAgent for envsec88", fields{"chain": "a", "repo": "/srv/repo", "branch": "nightagent/r-a", "path": "/run/user/1000/ssh-agent.socket"})
	text := strings.Join(l.lines(t), "\n")
	if strings.Count(text, hidden) != 1 || !strings.Contains(text, `"NightAgent 0.2.0 listening on 127.0.0.1:8080"`) || !strings.Contains(text, "ssh-agent.socket") {
		t.Errorf("records:\n%s", text)
	}
	if got := l.scrubber().line("NightAgent noreply@nightagent.invalid envsec88"); got != "NightAgent noreply@nightagent.invalid "+hidden {
		t.Errorf("scrubbed: %q", got)
	}
}

// TestScrubClaudeLater: claude-import and claude-setup write Claude's settings
// while the service runs. The next tick reads their secrets again when the
// size or time of the file changed, and the old ones stay hidden.
func TestScrubClaudeLater(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	file := filepath.Join(dir, "settings.json")
	must(t, os.WriteFile(file, []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"old-gateway-token-1111"}}`), 0600))
	noon := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	l := openTestLog(t, noon, nil)
	// The same size as before: only the time of the file tells.
	must(t, os.WriteFile(file, []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"new-gateway-token-2222"}}`), 0600))
	later := time.Now().Add(time.Minute)
	must(t, os.Chtimes(file, later, later))
	l.tick(noon.Add(10 * time.Second))
	if got := l.scrubber().line("old-gateway-token-1111 new-gateway-token-2222"); got != hidden+" "+hidden {
		t.Errorf("scrubbed: %q", got)
	}
	l.emit(stepWaiting, where{}, "Waits for new-gateway-token-2222", fields{"waits": 1, "retry_at": noon, "err": "old-gateway-token-1111"})
	if line := l.lines(t)[0]; strings.Contains(line, "gateway-token") {
		t.Errorf("record: %s", line)
	}
	// Only size and time are compared: a file with both as before is not read.
	must(t, os.WriteFile(file, []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"not-read-token-3333333"}}`), 0600))
	must(t, os.Chtimes(file, later, later))
	l.tick(noon.Add(20 * time.Second))
	if got := l.scrubber().line("new-gateway-token-2222 not-read-token-3333333"); got != hidden+" not-read-token-3333333" {
		t.Errorf("after a tick without a change: %q", got)
	}
}

// TestScrubSFTPPassword: the password of an SFTP source is a secret of the
// settings, from the file and from the environment, so every record, answer,
// report and archive that is scrubbed hides it. Where the key is, is no secret.
func TestScrubSFTPPassword(t *testing.T) {
	password, fromEnvironment := sftpAuthTestPassword(t), sftpAuthTestPassword(t)
	s, err := sftpAuthTestLoad(t, sftpAuthTestYAML(t, "auth: password", "password: "+password))
	must(t, err)
	if !slices.Contains(settingSecrets(s), password) {
		t.Fatal("the password of the source is not among the secrets of the settings")
	}
	if got := newScrubber(settingSecrets(s)).line("sign in as night with " + password + " failed"); got != "sign in as night with "+hidden+" failed" {
		t.Fatalf("scrubbed line = %q", got)
	}
	s, err = sftpAuthTestLoad(t, sftpAuthTestYAML(t, "key_file: /home/night/key"))
	must(t, err)
	if slices.Contains(settingSecrets(s), "/home/night/key") {
		t.Fatal("the path of the key file is taken for a secret")
	}
	t.Setenv("NIGHTAGENT_SOURCE_VAULT_PASSWORD", fromEnvironment)
	s, err = sftpAuthTestLoad(t, sftpAuthTestYAML(t, "auth: password"))
	must(t, err)
	if secrets := settingSecrets(s); !slices.Contains(secrets, fromEnvironment) || slices.Contains(secrets, password) {
		t.Fatal("the password of the environment is not the secret of the settings")
	}
}
