package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func sftpTestChecks(health sourceHealth) string {
	parts := make([]string, 0, len(health.Checks))
	for _, check := range health.Checks {
		state := "failed"
		if check.OK {
			state = "ok"
		}
		parts = append(parts, check.Name+" "+state)
	}
	return strings.Join(parts, ", ")
}

func TestSFTPHealthChecks(t *testing.T) {
	ctx := context.Background()
	public, private := sftpTestKey(t)
	keyFile := sftpTestKeyFile(t, private)
	server := startSFTPTestServer(t, public)
	setup, err := sftpConnect(ctx, sftpTestTarget(server, keyFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := setup.Mkdir("/prompts"); err != nil {
		t.Fatal(err)
	}
	sftpTestPut(t, setup, "/file.md", "no folder")
	if err := setup.Close(); err != nil {
		t.Fatal(err)
	}

	otherHost, _ := sftpTestKey(t)
	curve, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherType, err := ssh.NewPublicKey(&curve.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	_, unknownKey := sftpTestKey(t)
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	noServer := closed.Addr().String()
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}

	secrets := append(sftpTestSecrets(t, private), sftpTestSecrets(t, unknownKey)...)
	cases := []struct {
		name   string
		change func(*sftpTarget)
		folder string
		want   string
	}{
		{"all pass", func(*sftpTarget) {}, "/prompts", "connect ok, host key ok, sign in ok, folder ok"},
		{"no folder", func(*sftpTarget) {}, "/missing", "connect ok, host key ok, sign in ok, folder failed"},
		{"a file", func(*sftpTarget) {}, "/file.md", "connect ok, host key ok, sign in ok, folder failed"},
		{"no server", func(target *sftpTarget) { target.Address = noServer }, "/prompts", "connect failed"},
		{"another host key", func(target *sftpTarget) { target.HostKey = otherHost }, "/prompts", "connect ok, host key failed"},
		{"another key type", func(target *sftpTarget) { target.HostKey = otherType }, "/prompts", "connect ok, host key failed"},
		{"unknown client key", func(target *sftpTarget) { target.KeyFile = sftpTestKeyFile(t, unknownKey) }, "/prompts", "connect ok, host key ok, sign in failed"},
		{"no key file", func(target *sftpTarget) { target.KeyFile = filepath.Join(t.TempDir(), "missing-key") }, "/prompts", "sign in failed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			target := sftpTestTarget(server, keyFile)
			c.change(&target)
			before := server.SignIns.Load()
			health := sftpCheck(ctx, target, c.folder)
			if got := sftpTestChecks(health); got != c.want {
				t.Fatalf("checks = %q, want %q (%+v)", got, c.want, health.Checks)
			}
			if health.OK != (c.name == "all pass") {
				t.Fatalf("ok = %v", health.OK)
			}
			if strings.Contains(c.name, "host key") || strings.Contains(c.name, "key type") {
				if server.SignIns.Load() != before {
					t.Fatal("a key was offered to a server with another host key")
				}
			}
			for _, check := range health.Checks {
				sftpTestNoKey(t, "the detail of "+check.Name, check.Detail, secrets)
			}
		})
	}
}
