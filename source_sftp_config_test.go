package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func sftpTestConfig(t *testing.T) sourceConfig {
	t.Helper()
	public, _ := sftpTestKey(t)
	fields := map[string]any{"host": "127.0.0.1", "port": 2222, "user": "night", "path": "/prompts", "outputs": ""}
	fields["host_key"] = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public)))
	fields["key_file"] = "/home/night/key"
	fields["key_env"] = ""
	return sourceConfig{ID: "remote", Kind: "sftp", ReadOnly: true, Timeout: 5 * time.Second, Fields: fields}
}

// TestSFTPFieldsHoldNoSecret: password is the only field that holds a secret.
// The key fields say where the private key is and are shown as they are.
func TestSFTPFieldsHoldNoSecret(t *testing.T) {
	want := []string{"host", "port", "user", "path", "host_key", "auth", "key_file", "key_env", "password", "outputs", "claim_mode", "read_connections", "write_connections", "refresh_interval"}
	if len(sftpSourceFields) != len(want) {
		t.Fatalf("fields = %d, want %d", len(sftpSourceFields), len(want))
	}
	for i, field := range sftpSourceFields {
		if field.Key != want[i] {
			t.Errorf("field %d = %q, want %q", i, field.Key, want[i])
		}
		if field.Secret != (field.Key == "password") {
			t.Errorf("field %q: secret = %v; only password holds a secret", field.Key, field.Secret)
		}
	}
	kind, registered := sourceKindNamed("sftp")
	if !registered || kind.Label != "SFTP" || !kind.Remote || kind.Open == nil || kind.Check == nil || len(kind.Fields) != len(want) {
		t.Fatalf("the kind sftp = %+v, %v", kind, registered)
	}
	// What the form is built from: the type, the choices and the default of each new field.
	fields := map[string]sourceField{}
	for _, field := range kind.Fields {
		fields[field.Key] = field
	}
	if auth := fields["auth"]; auth.Type != "choice" || strings.Join(auth.Choices, ",") != "key,password" || auth.Default != "key" || auth.Required {
		t.Errorf("auth = %+v", auth)
	}
	if password := fields["password"]; password.Type != "text" || password.Default != "" || password.Required || !password.Secret {
		t.Errorf("password = %+v", password)
	}
	if read := fields["read_connections"]; read.Type != "number" || read.Default != 3 {
		t.Errorf("read_connections = %+v", read)
	}
	if write := fields["write_connections"]; write.Type != "number" || write.Default != 2 {
		t.Errorf("write_connections = %+v", write)
	}
	if refresh := fields["refresh_interval"]; refresh.Type != "duration" || refresh.Default != "1m" {
		t.Errorf("refresh_interval = %+v", refresh)
	}
}

func TestSFTPConfigCheck(t *testing.T) {
	valid := sftpTestConfig(t)
	target, err := sftpTargetOf(valid)
	if err != nil {
		t.Fatalf("valid config: %v", err)
	}
	if target.Address != "127.0.0.1:2222" || target.User != "night" || target.KeyFile != "/home/night/key" || target.Timeout != 5*time.Second || target.HostKey == nil {
		t.Fatalf("target = %+v", target)
	}
	cases := []struct {
		name, key string
		value     any
		want      string
	}{
		{"no host", "host", "", "sources.remote.host"},
		{"host with a path", "host", "example.com/x", "sources.remote.host"},
		{"port zero", "port", 0, "sources.remote.port must be from 1 to 65535"},
		{"port too high", "port", 65536, "sources.remote.port must be from 1 to 65535"},
		{"port as text", "port", "22", "sources.remote.port must be from 1 to 65535"},
		{"no user", "user", "", "sources.remote.user"},
		{"relative path", "path", "prompts", "sources.remote.path must be an absolute folder"},
		{"path with dots", "path", "/prompts/../etc", "sources.remote.path must be an absolute folder"},
		{"path with a slash at the end", "path", "/prompts/", "sources.remote.path must be an absolute folder"},
		{"path with a backslash", "path", "/prompts\\x", "sources.remote.path must be an absolute folder"},
		{"user with a space", "user", "night agent", "sources.remote.user must be one account name"},
		{"user of two lines", "user", "night\nroot", "sources.remote.user must be one account name"},
		{"user that is too long", "user", strings.Repeat("n", 65), "sources.remote.user must be one account name"},
		{"a key as the user", "user", "-----BEGINOPENSSHPRIVATE KEY-----b3BlbnNzaC1rZXktdjEA", "sources.remote.user must be one account name"},
		{"outputs that leaves the folder", "outputs", "../answers", "sources.remote.outputs must be empty while read_only is true"},
		{"absolute outputs", "outputs", "/answers", "sources.remote.outputs must be empty while read_only is true"},
		{"unknown claim mode", "claim_mode", "sometimes", "sources.remote.claim_mode must be auto or atomic"},
		{"host key that is no key", "host_key", "ssh-ed25519 nothing", "sources.remote.host_key must be one public key line"},
		{"no host key", "host_key", "", "sources.remote.host_key must be one public key line"},
		{"both keys", "key_env", "NIGHT_KEY", "sources.remote.key_file and key_env cannot both be set"},
		{"neither key", "key_file", "", "sources.remote.key_file or key_env must be set"},
		{"an answers folder", "outputs", "answers", "sources.remote.outputs must be empty"},
		{"relative key file", "key_file", "keys/night", "sources.remote.key_file must be a full path"},
		{"key file with dots", "key_file", "/home/night/../key", "sources.remote.key_file must be a full path"},
		{"key file of two lines", "key_file", "/home/night/key\n/etc/other", "sources.remote.key_file must be the path of a file"},
		{"unknown sign-in method", "auth", "agent", "sources.remote.auth must be key or password"},
		{"sign-in method that is no text", "auth", 1, "sources.remote.auth must be key or password"},
		{"a password beside the key", "password", "not-used-here", "sources.remote.password must be empty when auth is key"},
		{"password sign-in with a key file", "auth", "password", "sources.remote.key_file and key_env must be empty when auth is password"},
		{"no read connection", "read_connections", 0, "sources.remote.read_connections must be from 1 to 8"},
		{"nine read connections", "read_connections", 9, "sources.remote.read_connections must be from 1 to 8"},
		{"read connections as text", "read_connections", "3", "sources.remote.read_connections must be from 1 to 8"},
		{"no write connection", "write_connections", 0, "sources.remote.write_connections must be from 1 to 4"},
		{"five write connections", "write_connections", 5, "sources.remote.write_connections must be from 1 to 4"},
		{"refresh below ten seconds", "refresh_interval", 10*time.Second - 1, "sources.remote.refresh_interval must be from 10s to 1h"},
		{"refresh above an hour", "refresh_interval", time.Hour + 1, "sources.remote.refresh_interval must be from 10s to 1h"},
		{"refresh that is no duration", "refresh_interval", 60, "sources.remote.refresh_interval must be from 10s to 1h"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			config := sftpTestConfig(t)
			config.Fields[c.key] = c.value
			err := checkSFTPSource(config, nil)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want one with %q", err, c.want)
			}
			// The error of user never repeats what was typed there.
			if text, ok := c.value.(string); ok && c.key == "user" && text != "" && strings.Contains(err.Error(), text) {
				t.Fatalf("the error repeats the value: %v", err)
			}
		})
	}
	t.Run("key_env pattern", func(t *testing.T) {
		config := sftpTestConfig(t)
		config.Fields["key_file"] = ""
		for _, name := range []string{"night_key", "1KEY", "KEY-A", "KEY A", strings.Repeat("K", 65)} {
			config.Fields["key_env"] = name
			err := checkSFTPSource(config, nil)
			if err == nil || !strings.Contains(err.Error(), "sources.remote.key_env must match") {
				t.Errorf("%q: error = %v", name, err)
			}
		}
		config.Fields["key_env"] = "NIGHT_KEY_2"
		if err := checkSFTPSource(config, nil); err != nil {
			t.Fatalf("a valid name: %v", err)
		}
	})
	t.Run("the bounds themselves are allowed", func(t *testing.T) {
		for _, c := range []struct {
			key   string
			value any
		}{
			{"read_connections", 1}, {"read_connections", 8}, {"write_connections", 1}, {"write_connections", 4},
			{"refresh_interval", 10 * time.Second}, {"refresh_interval", time.Hour}, {"refresh_interval", "10s"},
		} {
			config := sftpTestConfig(t)
			config.Fields[c.key] = c.value
			if err := checkSFTPSource(config, nil); err != nil {
				t.Errorf("%s = %v: %v", c.key, c.value, err)
			}
		}
		config := sftpTestConfig(t)
		if read, write := sftpPoolSizesOf(config); read != 3 || write != 2 {
			t.Errorf("default pool sizes = %d and %d, want 3 and 2", read, write)
		}
		config.Fields["read_connections"], config.Fields["write_connections"] = 8, 1
		if read, write := sftpPoolSizesOf(config); read != 8 || write != 1 {
			t.Errorf("pool sizes = %d and %d, want 8 and 1", read, write)
		}
	})
	t.Run("password sign-in", func(t *testing.T) {
		password := sftpAuthTestPassword(t)
		config := sftpTestConfig(t)
		config.Fields["auth"], config.Fields["key_file"], config.Fields["password"] = "password", "", password
		target, err := sftpTargetOf(config)
		if err != nil || target.Auth != sftpAuthPassword || target.Password != password || target.KeyFile != "" || target.KeyEnv != "" {
			t.Fatalf("target = %v, error = %v", target, err)
		}
		must(t, checkSFTPSource(config, nil))
		config.Fields["password"] = strings.Repeat("p", 1024)
		must(t, checkSFTPSource(config, nil))
		for name, wrong := range map[string]any{
			"none": "", "too long": strings.Repeat("p", 1025), "two lines": password + "\nsecond", "with a NUL": password + "\x00", "no text": 12345678,
		} {
			config.Fields["password"] = wrong
			err := checkSFTPSource(config, nil)
			if err == nil || !strings.Contains(err.Error(), "sources.remote.password ") {
				t.Errorf("a password that is %s: error = %v", name, err)
			} else if strings.Contains(err.Error(), password) || strings.Contains(err.Error(), "pppp") {
				t.Errorf("a password that is %s: the error repeats it", name)
			}
		}
		config.Fields["password"], config.Fields["key_env"] = password, "NIGHT_KEY"
		if err := checkSFTPSource(config, nil); err == nil || !strings.Contains(err.Error(), "sources.remote.key_file and key_env must be empty when auth is password") {
			t.Errorf("a key variable beside the password: error = %v", err)
		}
	})
	t.Run("port defaults to 22", func(t *testing.T) {
		config := sftpTestConfig(t)
		delete(config.Fields, "port")
		target, err := sftpTargetOf(config)
		if err != nil || target.Address != "127.0.0.1:22" {
			t.Fatalf("target = %+v, error = %v", target, err)
		}
	})
}

func TestSFTPRemoteNamesAreOnePathElement(t *testing.T) {
	for _, name := range []string{"", ".", "..", "../a.md", "a/../b.md", "a/b.md", "/etc/passwd", "a\\b.md", "..\\a.md", ".hidden.md", "a\x00.md", "a\n.md", "a\x7f.md", strings.Repeat("n", 256)} {
		got, err := sftpRemotePath("/prompts", name)
		if err == nil {
			t.Errorf("%q gave %q, want an error", name, got)
			continue
		}
		var wrong wrongInput
		if !errors.As(err, &wrong) {
			t.Errorf("%q: error %v is not a wrong input", name, err)
		}
	}
	for base, want := range map[string]string{"/prompts": "/prompts/a..b.md", "/prompts/": "/prompts/a..b.md", "/": "/a..b.md", "/a/b": "/a/b/a..b.md"} {
		got, err := sftpRemotePath(base, "a..b.md")
		if err != nil || got != want {
			t.Errorf("base %q: got %q, %v; want %q", base, got, err, want)
		}
	}
	if _, err := sftpRemotePath("prompts", "a.md"); err == nil {
		t.Error("a relative folder was accepted")
	}
}

// TestSFTPMayWrite: the kind is accepted with read_only off, and only then
// with an answers folder.
func TestSFTPMayWrite(t *testing.T) {
	config := sftpTestConfig(t)
	config.ReadOnly = false
	config.Fields["outputs"], config.Fields["claim_mode"] = "/answers", "atomic"
	must(t, checkSFTPSource(config, nil))
	opened, err := openSFTPSource(config, sourceEnv{})
	must(t, err)
	if src := opened.(*sftpSource); src.outputs != "/answers" || src.claimMode != sftpClaimAtomic {
		t.Fatalf("outputs = %q, claim mode = %q", src.outputs, src.claimMode)
	}
	config.ReadOnly = true
	if err := checkSFTPSource(config, nil); err == nil || !strings.Contains(err.Error(), "sources.remote.outputs must be empty while read_only is true") {
		t.Fatalf("an answers folder of a read-only source: error = %v", err)
	}
}

// TestSFTPConfigKeepsAnswersApart: the answers folder is a clean absolute
// path, and neither the same as, inside nor above the prompts folder. A folder
// that only starts with the same letters is fine.
func TestSFTPConfigKeepsAnswersApart(t *testing.T) {
	config := sftpTestConfig(t)
	config.ReadOnly = false
	for _, outputs := range []string{"/prompts", "/prompts/answers", "/", "/prompts/a/b"} {
		config.Fields["outputs"] = outputs
		if err := checkSFTPSource(config, nil); err == nil || !strings.Contains(err.Error(), "sources.remote.outputs must be separate from sources.remote.path") {
			t.Errorf("outputs %q: error = %v", outputs, err)
		}
	}
	for _, outputs := range []string{"answers", "/answers/", "/a/../answers", "/answers\\x", "/answers\n", "/./answers"} {
		config.Fields["outputs"] = outputs
		if err := checkSFTPSource(config, nil); err == nil || !strings.Contains(err.Error(), "sources.remote.outputs must be an absolute folder without . or .. parts") {
			t.Errorf("outputs %q: error = %v", outputs, err)
		}
	}
	for _, outputs := range []string{"/answers", "/prompts-answers", "/prompts2", "/other/prompts"} {
		config.Fields["outputs"] = outputs
		if err := checkSFTPSource(config, nil); err != nil {
			t.Errorf("outputs %q: %v", outputs, err)
		}
	}
	config.Fields["outputs"], config.Fields["path"] = "/srv/answers", "/srv/answers/prompts"
	if err := checkSFTPSource(config, nil); err == nil || !strings.Contains(err.Error(), "must be separate") {
		t.Errorf("prompts inside the answers folder: error = %v", err)
	}
}

// TestSFTPConfigReadOnly: a read-only source needs no write setting, takes the
// defaults, and refuses only an answers folder.
func TestSFTPConfigReadOnly(t *testing.T) {
	config := sftpTestConfig(t)
	must(t, checkSFTPSource(config, nil))
	outputs, mode, err := sftpWriteOf(config)
	if err != nil || outputs != "" || mode != sftpClaimAuto {
		t.Fatalf("sftpWriteOf = %q, %q, %v", outputs, mode, err)
	}
	// A blank claim mode, as an older settings file has it, means auto.
	delete(config.Fields, "claim_mode")
	config.ReadOnly = false
	must(t, checkSFTPSource(config, nil))
	if _, mode, _ := sftpWriteOf(config); mode != sftpClaimAuto {
		t.Fatalf("claim mode = %q, want auto", mode)
	}
	for _, mode := range []string{sftpClaimAuto, sftpClaimAtomic} {
		config.Fields["claim_mode"] = mode
		must(t, checkSFTPSource(config, nil))
	}
	config.Fields["claim_mode"] = "ATOMIC"
	if err := checkSFTPSource(config, nil); err == nil || !strings.Contains(err.Error(), "claim_mode must be auto or atomic") {
		t.Errorf("claim mode in capitals: error = %v", err)
	}
	// A read-only source opens, and gives the write side no answers folder.
	config.Fields["claim_mode"] = "auto"
	config.ReadOnly = true
	opened, err := openSFTPSource(config, sourceEnv{})
	must(t, err)
	if src := opened.(*sftpSource); src.outputs != "" || src.claimMode != sftpClaimAuto {
		t.Fatalf("outputs = %q, claim mode = %q", src.outputs, src.claimMode)
	}
}

// TestSFTPKeyFileFieldIsNoKey: a key pasted into key_file is refused, and the
// error does not repeat it. A key file in a folder of NightAgent is refused too.
func TestSFTPKeyFileFieldIsNoKey(t *testing.T) {
	_, private := sftpTestKey(t)
	secrets := sftpTestSecrets(t, private)
	for _, pasted := range []string{string(private), strings.ReplaceAll(strings.TrimSpace(string(private)), "\n", " "), "/home/night/-----BEGIN OPENSSH PRIVATE KEY-----"} {
		config := sftpTestConfig(t)
		config.Fields["key_file"] = pasted
		err := checkSFTPSource(config, nil)
		if err == nil || !strings.Contains(err.Error(), "sources.remote.key_file must be") {
			t.Fatalf("a pasted key: error = %v", err)
		}
		sftpTestNoKey(t, "the error of a pasted key", err.Error(), secrets)
		if _, err := sftpSigner("remote", pasted, ""); err == nil {
			t.Fatal("a pasted key was used as a path")
		} else {
			sftpTestNoKey(t, "the error of the signer", err.Error(), secrets)
		}
	}

	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, file, "")
	s, err := loadSettings(file)
	must(t, err)
	must(t, s.dirs())
	config := sftpTestConfig(t)
	config.Fields["key_file"] = filepath.Join(s.folder("inbox"), "key")
	if err := checkSFTPSource(config, s); err == nil || !strings.Contains(err.Error(), "sources.remote.key_file must not be in folders.") {
		t.Fatalf("a key file in the inbox: error = %v", err)
	}
	config.Fields["key_file"] = filepath.Join(t.TempDir(), "key")
	if err := checkSFTPSource(config, s); err != nil {
		t.Fatalf("a key file elsewhere: %v", err)
	}
}

// A server shapes the text of its errors and can make each 250 KiB long. What
// leaves the source is cut, and it stays the same error for errors.Is.
func TestSFTPErrorsThatLeaveTheSourceAreShort(t *testing.T) {
	long := fmt.Errorf("sftp: %q (SSH_FX_FAILURE): %w", strings.Repeat("x", 250<<10), context.DeadlineExceeded)
	short := sftpShort(long)
	if len(short.Error()) > sftpDetailLimit+len("…") {
		t.Fatalf("the error is %d bytes long", len(short.Error()))
	}
	if !errors.Is(short, context.DeadlineExceeded) {
		t.Fatalf("the cut error is no longer what it was: %v", short)
	}
	if wrapped := fmt.Errorf("sources.remote: %w", short); len(wrapped.Error()) > sftpDetailLimit+64 {
		t.Fatalf("a caller that wraps the error gets %d bytes", len(wrapped.Error()))
	}
	brief := errors.New("the folder is missing")
	if sftpShort(brief) != brief || sftpShort(nil) != nil {
		t.Fatal("a short error and no error must stay as they are")
	}
}
