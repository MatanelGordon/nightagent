package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

// startTestListener serves every connection with serve and waits for all of
// them when the test ends.
func startTestListener(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	var serving sync.WaitGroup
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			serving.Add(1)
			go func() {
				defer serving.Done()
				serve(conn)
				_ = conn.Close()
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
		serving.Wait()
	})
	return listener.Addr().String()
}

// TestSFTPChecksBlameTheStepThatWasReached: a port that is not SSH fails
// "connect" and not "host key", which would read like an attack, and a server
// that proves its key and then stalls during sign in fails "sign in".
func TestSFTPChecksBlameTheStepThatWasReached(t *testing.T) {
	host, hostPrivate := sftpTestKey(t)
	_, private := sftpTestKey(t)
	keyFile := sftpTestKeyFile(t, private)

	t.Run("a port that is not SSH", func(t *testing.T) {
		address := startTestListener(t, func(conn net.Conn) {
			_, _ = conn.Write([]byte("HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n"))
			_, _ = conn.Read(make([]byte, 64)) // until the client has sent its greeting or left
		})
		target := sftpTarget{ID: "web", Address: address, User: "night", HostKey: host, KeyFile: keyFile, Timeout: 5 * time.Second}
		health := sftpCheck(context.Background(), target, "/prompts")
		if got := sftpTestChecks(health); got != "connect failed" || health.OK {
			t.Fatalf("checks = %q (%+v)", got, health.Checks)
		}
		if detail := health.Checks[0].Detail; !strings.Contains(detail, errSFTPNotSSH.Error()) {
			t.Fatalf("the connect check says %q", detail)
		}
	})

	t.Run("a stall during sign in", func(t *testing.T) {
		signer, err := ssh.ParsePrivateKey(hostPrivate)
		must(t, err)
		release := make(chan struct{})
		config := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
			<-release // the host key is proven by now, and no answer comes
			return nil, errors.New("no")
		}}
		config.AddHostKey(signer)
		address := startTestListener(t, func(conn net.Conn) {
			if opened, _, _, err := ssh.NewServerConn(conn, config); err == nil {
				_ = opened.Close()
			}
		})
		t.Cleanup(func() { close(release) })
		target := sftpTarget{ID: "slow", Address: address, User: "night", HostKey: host, KeyFile: keyFile, Timeout: time.Second}
		started := time.Now()
		health := sftpCheck(context.Background(), target, "/prompts")
		if took := time.Since(started); took > 5*time.Second {
			t.Fatalf("the check took %s", took)
		}
		if got := sftpTestChecks(health); got != "connect ok, host key ok, sign in failed" || health.OK {
			t.Fatalf("checks = %q (%+v)", got, health.Checks)
		}
		if detail := health.Checks[2].Detail; !strings.Contains(detail, errSFTPLate.Error()) {
			t.Fatalf("the sign in check says %q", detail)
		}
	})
}
