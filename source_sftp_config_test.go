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

func TestSFTPFieldsHoldNoSecret(t *testing.T) {
	want := []string{"host", "port", "user", "path", "host_key", "key_file", "key_env", "outputs"}
	if len(sftpSourceFields) != len(want) {
		t.Fatalf("fields = %d, want %d", len(sftpSourceFields), len(want))
	}
	for i, field := range sftpSourceFields {
		if field.Key != want[i] {
			t.Errorf("field %d = %q, want %q", i, field.Key, want[i])
		}
		if field.Secret {
			t.Errorf("field %q is marked secret: no field may hold key material", field.Key)
		}
	}
	kind, registered := sourceKindNamed("sftp")
	if !registered || kind.Label != "SFTP" || !kind.Remote || kind.Open == nil || kind.Check == nil || len(kind.Fields) != len(want) {
		t.Fatalf("the kind sftp = %+v, %v", kind, registered)
	}
	for _, field := range kind.Fields {
		if field.Key == "password" || field.Secret {
			t.Errorf("field %q: the kind signs in with a key file or variable only", field.Key)
		}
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
		{"outputs that leaves the folder", "outputs", "../answers", "sources.remote.outputs must be empty"},
		{"absolute outputs", "outputs", "/answers", "sources.remote.outputs must be empty"},
		{"host key that is no key", "host_key", "ssh-ed25519 nothing", "sources.remote.host_key must be one public key line"},
		{"no host key", "host_key", "", "sources.remote.host_key must be one public key line"},
		{"both keys", "key_env", "NIGHT_KEY", "sources.remote.key_file and key_env cannot both be set"},
		{"neither key", "key_file", "", "sources.remote.key_file or key_env must be set"},
		{"an answers folder", "outputs", "answers", "sources.remote.outputs must be empty"},
		{"relative key file", "key_file", "keys/night", "sources.remote.key_file must be a full path"},
		{"key file with dots", "key_file", "/home/night/../key", "sources.remote.key_file must be a full path"},
		{"key file of two lines", "key_file", "/home/night/key\n/etc/other", "sources.remote.key_file must be the path of a file"},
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
	for _, name := range []string{"", ".", "..", "../a.md", "a/../b.md", "a/b.md", "/etc/passwd", "a\\b.md", "..\\a.md", ".hidden.md", "a\x00.md", "a\n.md", "a\x7f.md"} {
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

// TestSFTPOnlyReads: the kind is accepted with read_only alone, and the error
// says what the source does not do yet.
func TestSFTPOnlyReads(t *testing.T) {
	config := sftpTestConfig(t)
	config.ReadOnly = false
	err := checkSFTPSource(config, nil)
	if err == nil || !strings.Contains(err.Error(), "sources.remote.read_only must be true") || !strings.Contains(err.Error(), "writes no answer") {
		t.Fatalf("error = %v", err)
	}
	if _, err := openSFTPSource(config, sourceEnv{}); err == nil {
		t.Fatal("a source that may write was opened")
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
