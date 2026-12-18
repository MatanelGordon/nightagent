package main

import (
	"path/filepath"
	"reflect"
	"testing"
)

// The installer runs commands with the variables of the service, which systemd would set.
func TestServiceEnvironmentFile(t *testing.T) {
	dir := t.TempDir()
	config, env := filepath.Join(dir, "nightagent.yaml"), filepath.Join(dir, "service")
	write(t, config, "server: {username: op}\nfolders: {share: share}\nharness: {extra_args: [--settings, /etc/site.json]}\n")
	write(t, env, "# comment\nNIGHTAGENT_SERVER_PASSWORD=\"a b$c\"\nNIGHTAGENT_FOLDERS_SHARE=/old\nNIGHTAGENT_FOLDERS_SHARE="+dir+"\n")
	for _, name := range []string{"NIGHTAGENT_SERVER_PASSWORD", "NIGHTAGENT_FOLDERS_SHARE"} {
		t.Setenv(name, "")
	}
	must(t, setEnvironment(env))
	s, err := loadSettings(config)
	must(t, err)
	if s.str("server", "password") != "a b$c" || s.str("folders", "share") != dir {
		t.Fatalf("settings ignore the service environment: %q %q", s.str("server", "password"), s.str("folders", "share"))
	}
	if got := harnessCommands(s); !reflect.DeepEqual(got[0][len(got[0])-4:], []string{"--settings", "/etc/site.json", "--", "{prompt}"}) {
		t.Fatalf("extra_args are not part of the command: %q", got[0])
	}
	if err := setEnvironment(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("a missing file must be reported")
	}
}
