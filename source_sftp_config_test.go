package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func sftpTestConfig(t *testing.T) sourceConfig {
	t.Helper()
	public, _ := sftpTestKey(t)
	fields := map[string]any{"host": "127.0.0.1", "port": 2222, "user": "night", "path": "/prompts", "outputs": "answers"}
	fields["host_key"] = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public)))
	fields["key_file"] = "/home/night/key"
	fields["key_env"] = ""
	return sourceConfig{ID: "remote", Kind: "sftp", Timeout: 5 * time.Second, Fields: fields}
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
	if _, registered := sourceKindNamed("sftp"); registered {
		t.Fatal("the kind sftp is registered: it needs a source that opens first")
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
		{"outputs that leaves the folder", "outputs", "../answers", "sources.remote.outputs"},
		{"absolute outputs", "outputs", "/answers", "sources.remote.outputs"},
		{"host key that is no key", "host_key", "ssh-ed25519 nothing", "sources.remote.host_key must be one public key line"},
		{"no host key", "host_key", "", "sources.remote.host_key must be one public key line"},
		{"both keys", "key_env", "NIGHT_KEY", "set exactly one of key_file and key_env"},
		{"neither key", "key_file", "", "set exactly one of key_file and key_env"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			config := sftpTestConfig(t)
			config.Fields[c.key] = c.value
			err := checkSFTPSource(config, nil)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want one with %q", err, c.want)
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
