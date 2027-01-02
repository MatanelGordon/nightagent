package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// sftpAuthTestYAML is a settings file with one SFTP source, vault, and the
// lines of extra as its further fields.
func sftpAuthTestYAML(t *testing.T, extra ...string) string {
	t.Helper()
	public, _ := sftpTestKey(t)
	lines := []string{
		"sources:", "  - id: vault", "    kind: sftp", "    read_only: true", "    host: sftp.example.com", "    user: night", "    path: /prompts",
		"    host_key: " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public))),
	}
	for _, line := range extra {
		lines = append(lines, "    "+line)
	}
	return strings.Join(lines, "\n") + "\n"
}

func sftpAuthTestLoad(t *testing.T, yaml string) (*settings, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, file, yaml)
	return loadSettings(file)
}

// TestSFTPSettingsFile: the new fields from the settings file, with their
// defaults, their types and both bounds of each number.
func TestSFTPSettingsFile(t *testing.T) {
	password := sftpAuthTestPassword(t)
	s, err := sftpAuthTestLoad(t, sftpAuthTestYAML(t, "key_file: /home/night/key"))
	must(t, err)
	config, _ := s.sourceNamed("vault")
	if read, write := sftpPoolSizesOf(config); read != 3 || write != 2 || config.Fields["auth"] != "key" || sourceRefreshInterval(config) != time.Minute {
		t.Fatalf("defaults: %d and %d connections, fields %v", read, write, config.Fields)
	}
	for _, c := range []struct {
		read, write int
		refresh     time.Duration
	}{{1, 1, 10 * time.Second}, {8, 4, time.Hour}} {
		s, err := sftpAuthTestLoad(t, sftpAuthTestYAML(t, "auth: password", "password: "+password,
			"read_connections: "+strconv.Itoa(c.read), "write_connections: "+strconv.Itoa(c.write), "refresh_interval: "+c.refresh.String()))
		must(t, err)
		config, _ := s.sourceNamed("vault")
		// The pool reads the sizes as int: that is the type the settings must hold.
		if _, isInt := config.Fields["read_connections"].(int); !isInt {
			t.Fatalf("read_connections is %T, want int", config.Fields["read_connections"])
		}
		if read, write := sftpPoolSizesOf(config); read != c.read || write != c.write || sourceRefreshInterval(config) != c.refresh {
			t.Fatalf("%d and %d connections and %s, want %d, %d and %s", read, write, sourceRefreshInterval(config), c.read, c.write, c.refresh)
		}
		target, err := sftpTargetOf(config)
		if err != nil || target.Auth != sftpAuthPassword || target.Password != password {
			t.Fatalf("target = %v, error = %v", target, err)
		}
	}
	key := "key_file: /home/night/key"
	for name, c := range map[string]struct {
		lines []string
		want  string
	}{
		"no read connection":        {[]string{key, "read_connections: 0"}, "sources.vault.read_connections must be from 1 to 8"},
		"nine read connections":     {[]string{key, "read_connections: 9"}, "sources.vault.read_connections must be from 1 to 8"},
		"read connections as text":  {[]string{key, `read_connections: "3"`}, "sources.vault.read_connections: must be a whole number"},
		"no write connection":       {[]string{key, "write_connections: 0"}, "sources.vault.write_connections must be from 1 to 4"},
		"five write connections":    {[]string{key, "write_connections: 5"}, "sources.vault.write_connections must be from 1 to 4"},
		"refresh of nine seconds":   {[]string{key, "refresh_interval: 9s"}, "sources.vault.refresh_interval must be from 10s to 1h"},
		"refresh above an hour":     {[]string{key, "refresh_interval: 61m"}, "sources.vault.refresh_interval must be from 10s to 1h"},
		"unknown sign-in method":    {[]string{key, "auth: agent"}, "sources.vault.auth: must be one of key, password"},
		"password sign-in, no text": {[]string{"auth: password"}, "sources.vault.password is required when auth is password"},
		"password beside a key":     {[]string{key, "password: " + password}, "sources.vault.password must be empty when auth is key"},
		"key beside a password":     {[]string{key, "auth: password", "password: " + password}, "sources.vault.key_file and key_env must be empty when auth is password"},
		"no key and no password":    {nil, "sources.vault.key_file or key_env must be set"},
		"a password file":           {[]string{key, "password_file: /home/night/password"}, "sources.vault.password_file is unknown"},
	} {
		_, err := sftpAuthTestLoad(t, sftpAuthTestYAML(t, c.lines...))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error = %v, want one with %q", name, err, c.want)
		} else if strings.Contains(err.Error(), password) {
			t.Errorf("%s: the error repeats the password", name)
		}
	}
}

// TestSFTPSettingsEnvironment: the same rules hold for values from the
// environment, and the password may come from there alone.
func TestSFTPSettingsEnvironment(t *testing.T) {
	password := sftpAuthTestPassword(t)
	file := sftpAuthTestYAML(t, "auth: password")
	t.Run("password", func(t *testing.T) {
		t.Setenv("NIGHTAGENT_SOURCE_VAULT_PASSWORD", password)
		t.Setenv("NIGHTAGENT_SOURCE_VAULT_READ_CONNECTIONS", "8")
		t.Setenv("NIGHTAGENT_SOURCE_VAULT_WRITE_CONNECTIONS", "4")
		t.Setenv("NIGHTAGENT_SOURCE_VAULT_REFRESH_INTERVAL", "10s")
		s, err := sftpAuthTestLoad(t, file)
		must(t, err)
		config, _ := s.sourceNamed("vault")
		target, err := sftpTargetOf(config)
		if err != nil || target.Password != password || s.sourceEnv["vault.password"] != "NIGHTAGENT_SOURCE_VAULT_PASSWORD" {
			t.Fatalf("target = %v, error = %v, environment = %v", target, err, s.sourceEnv)
		}
		if read, write := sftpPoolSizesOf(config); read != 8 || write != 4 || sourceRefreshInterval(config) != 10*time.Second {
			t.Fatalf("%d and %d connections and %s", read, write, sourceRefreshInterval(config))
		}
		if strings.Contains(string(mustRead(t, s.file)), password) {
			t.Fatal("the settings file holds the password of the environment")
		}
	})
	for name, c := range map[string][2]string{
		"no read connection":      {"NIGHTAGENT_SOURCE_VAULT_READ_CONNECTIONS=0", "sources.vault.read_connections must be from 1 to 8"},
		"nine read connections":   {"NIGHTAGENT_SOURCE_VAULT_READ_CONNECTIONS=9", "sources.vault.read_connections must be from 1 to 8"},
		"no write connection":     {"NIGHTAGENT_SOURCE_VAULT_WRITE_CONNECTIONS=0", "sources.vault.write_connections must be from 1 to 4"},
		"five write connections":  {"NIGHTAGENT_SOURCE_VAULT_WRITE_CONNECTIONS=5", "sources.vault.write_connections must be from 1 to 4"},
		"refresh of nine seconds": {"NIGHTAGENT_SOURCE_VAULT_REFRESH_INTERVAL=9s", "sources.vault.refresh_interval must be from 10s to 1h"},
		"refresh above an hour":   {"NIGHTAGENT_SOURCE_VAULT_REFRESH_INTERVAL=2h", "sources.vault.refresh_interval must be from 10s to 1h"},
		"unknown sign-in method":  {"NIGHTAGENT_SOURCE_VAULT_AUTH=agent", "sources.vault.auth"},
		"a key as well":           {"NIGHTAGENT_SOURCE_VAULT_KEY_ENV=NIGHT_KEY", "sources.vault.key_file and key_env must be empty when auth is password"},
	} {
		t.Run(name, func(t *testing.T) {
			variable, value, _ := strings.Cut(c[0], "=")
			t.Setenv("NIGHTAGENT_SOURCE_VAULT_PASSWORD", password)
			t.Setenv(variable, value)
			_, err := sftpAuthTestLoad(t, file)
			if err == nil || !strings.Contains(err.Error(), c[1]) {
				t.Fatalf("error = %v, want one with %q", err, c[1])
			}
			if strings.Contains(err.Error(), password) {
				t.Fatal("the error repeats the password")
			}
		})
	}
}

// TestSFTPSettingsAPI: the API refuses the same values, names the field and
// repeats no password.
func TestSFTPSettingsAPI(t *testing.T) {
	password := sftpAuthTestPassword(t)
	public, _ := sftpTestKey(t)
	e := sourcesAPIEngine(t, "")
	for name, c := range map[string]struct {
		key   string
		value any
		want  string
	}{
		"no read connection":      {"read_connections", 0, "sources.vault.read_connections must be from 1 to 8"},
		"nine read connections":   {"read_connections", 9, "sources.vault.read_connections must be from 1 to 8"},
		"no write connection":     {"write_connections", 0, "sources.vault.write_connections must be from 1 to 4"},
		"five write connections":  {"write_connections", 5, "sources.vault.write_connections must be from 1 to 4"},
		"refresh of nine seconds": {"refresh_interval", "9s", "sources.vault.refresh_interval must be from 10s to 1h"},
		"refresh above an hour":   {"refresh_interval", "61m", "sources.vault.refresh_interval must be from 10s to 1h"},
		"unknown sign-in method":  {"auth", "agent", "sources.vault.auth"},
		"a key as well":           {"key_env", "NIGHT_KEY", "sources.vault.key_file and key_env must be empty when auth is password"},
		"a password of two lines": {"password", password + "\nsecond", "sources.vault.password must be from 1 to 1024 bytes"},
		"a password that is long": {"password", password + strings.Repeat("p", 1024), "sources.vault.password must be from 1 to 1024 bytes"},
	} {
		fields := map[string]any{
			"host": "sftp.example.com", "user": "night", "path": "/prompts", "auth": "password", "password": password,
			"host_key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public))),
		}
		fields[c.key] = c.value
		body, err := json.Marshal(map[string]any{"id": "vault", "kind": "sftp", "name": "Vault", "read_only": true, "fields": fields})
		must(t, err)
		_, _, list, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
		status, _, _, raw := sourceRequest(t, e, http.MethodPost, "/api/sources/test", string(body), "")
		if status != http.StatusBadRequest || !strings.Contains(raw, c.want) {
			t.Errorf("%s: the test answered %d %s, want 400 with %q", name, status, raw, c.want)
		}
		saved, _, _, answer := sourceRequest(t, e, http.MethodPost, "/api/sources", string(body), list["etag"].(string))
		if saved == http.StatusCreated {
			t.Errorf("%s: the source was saved", name)
		}
		if strings.Contains(raw, password) || strings.Contains(answer, password) {
			t.Errorf("%s: an answer repeats the password", name)
		}
	}
}
