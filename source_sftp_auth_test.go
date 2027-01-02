package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sftpAuthTestServer is an SFTP server in this process that lets one account
// in with a password. It counts what reached it: every sign-in attempt of any
// method, and the passwords that were offered.
type sftpAuthTestServer struct {
	Address   string
	HostKey   ssh.PublicKey
	Requests  syncatomic.Int32 // sign-in requests of any method, the first "none" too
	Attempts  syncatomic.Int32 // sign-in attempts of any method but "none"
	Passwords syncatomic.Int32 // passwords that were offered
	Open      syncatomic.Int32 // connections that have not ended
	listener  net.Listener
	config    *ssh.ServerConfig
	mu        sync.Mutex
	conns     []net.Conn
	waitGroup sync.WaitGroup
}

// sftpAuthTestPassword makes a password for one test. It is random, so that a
// search for it in an answer or a record can only find a leak.
func sftpAuthTestPassword(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	return "pw-" + hex.EncodeToString(raw)
}

func startSFTPAuthTestServer(t *testing.T, password string) *sftpAuthTestServer {
	t.Helper()
	_, hostPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPrivate)
	if err != nil {
		t.Fatal(err)
	}
	server := &sftpAuthTestServer{HostKey: hostSigner.PublicKey()}
	server.config = &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, offered []byte) (*ssh.Permissions, error) {
			server.Passwords.Add(1)
			if string(offered) == password {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("wrong password")
		},
		AuthLogCallback: func(_ ssh.ConnMetadata, method string, _ error) {
			server.Requests.Add(1)
			if method != "none" {
				server.Attempts.Add(1)
			}
		},
	}
	server.config.AddHostKey(hostSigner)
	server.listener, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server.Address = server.listener.Addr().String()
	server.waitGroup.Add(1)
	go server.accept()
	t.Cleanup(func() {
		_ = server.listener.Close()
		server.mu.Lock()
		for _, conn := range server.conns {
			_ = conn.Close()
		}
		server.mu.Unlock()
		server.waitGroup.Wait()
	})
	return server
}

func (s *sftpAuthTestServer) accept() {
	defer s.waitGroup.Done()
	for {
		raw, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns = append(s.conns, raw)
		s.mu.Unlock()
		s.waitGroup.Add(1)
		s.Open.Add(1)
		go s.serve(raw)
	}
}

func (s *sftpAuthTestServer) serve(raw net.Conn) {
	defer s.waitGroup.Done()
	defer s.Open.Add(-1)
	defer func() { _ = raw.Close() }()
	_, channels, requests, err := ssh.NewServerConn(raw, s.config)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	for offered := range channels {
		if offered.ChannelType() != "session" {
			_ = offered.Reject(ssh.UnknownChannelType, "session only")
			continue
		}
		channel, channelRequests, err := offered.Accept()
		if err != nil {
			return
		}
		s.waitGroup.Add(1)
		go func() {
			defer s.waitGroup.Done()
			for request := range channelRequests {
				isSFTP := request.Type == "subsystem" && len(request.Payload) > 4 && string(request.Payload[4:]) == "sftp"
				_ = request.Reply(isSFTP, nil)
				if !isSFTP {
					continue
				}
				s.waitGroup.Add(1)
				go func() {
					defer s.waitGroup.Done()
					files := sftp.NewRequestServer(channel, sftp.InMemHandler())
					_ = files.Serve()
					_ = files.Close()
					_ = channel.Close()
				}()
			}
		}()
	}
}

// sftpAuthTestQuiet waits until no connection to the server is left.
func sftpAuthTestQuiet(t *testing.T, server *sftpAuthTestServer) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); server.Open.Load() != 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d connections to the server are still open", server.Open.Load())
		}
	}
}

func sftpAuthTestTarget(server *sftpAuthTestServer, password string) sftpTarget {
	return sftpTarget{ID: "vault", Address: server.Address, User: "night", HostKey: server.HostKey, Auth: sftpAuthPassword, Password: password, Timeout: 5 * time.Second}
}

// TestSFTPPasswordSignIn: the right password opens SFTP with one offer.
func TestSFTPPasswordSignIn(t *testing.T) {
	password := sftpAuthTestPassword(t)
	server := startSFTPAuthTestServer(t, password)
	conn, err := sftpConnect(context.Background(), sftpAuthTestTarget(server, password))
	must(t, err)
	if _, err := conn.Stat("/"); err != nil {
		t.Fatalf("the folder of the signed-in account: %v", err)
	}
	must(t, conn.Close())
	if offers, attempts := server.Passwords.Load(), server.Attempts.Load(); offers != 1 || attempts != 1 {
		t.Fatalf("the server saw %d passwords in %d sign-in attempts, want 1 in 1", offers, attempts)
	}
	health := sftpCheck(context.Background(), sftpAuthTestTarget(server, password), "/")
	if got := sftpTestChecks(health); got != "connect ok, host key ok, sign in ok, folder ok" || !health.OK {
		t.Fatalf("checks = %s", got)
	}
	sftpAuthTestQuiet(t, server)
}

// TestSFTPWrongPasswordIsOneAttempt: a wrong password is offered once per
// connection, fails the check "sign in" as errSFTPSignIn, and is in no text.
func TestSFTPWrongPasswordIsOneAttempt(t *testing.T) {
	password, wrong := sftpAuthTestPassword(t), sftpAuthTestPassword(t)
	server := startSFTPAuthTestServer(t, password)
	_, err := sftpConnect(context.Background(), sftpAuthTestTarget(server, wrong))
	var failure *sftpConnectError
	if !errors.As(err, &failure) || failure.step != sftpStepSignIn || !errors.Is(err, errSFTPSignIn) || errors.Is(err, errSFTPHostKey) {
		t.Fatalf("error = %v, want a refused sign-in", err)
	}
	if offers, attempts := server.Passwords.Load(), server.Attempts.Load(); offers != 1 || attempts != 1 {
		t.Fatalf("the server saw %d passwords in %d sign-in attempts, want 1 in 1", offers, attempts)
	}
	health := sftpCheck(context.Background(), sftpAuthTestTarget(server, wrong), "/")
	if got := sftpTestChecks(health); got != "connect ok, host key ok, sign in failed" || health.OK {
		t.Fatalf("checks = %s", got)
	}
	if offers := server.Passwords.Load(); offers != 2 {
		t.Fatalf("the server saw %d passwords after two connections, want 2", offers)
	}
	for _, text := range []string{err.Error(), fmt.Sprintf("%+v", health), fmt.Sprintf("%#v", err)} {
		if strings.Contains(text, wrong) || strings.Contains(text, password) {
			t.Fatal("a text of the failed sign-in holds a password")
		}
	}
	sftpAuthTestQuiet(t, server)
}

// TestSFTPSignInWithAKeyIsErrSignIn: a refused key is the same error, so that
// the pool waits as long after it as after a refused password.
func TestSFTPSignInWithAKeyIsErrSignIn(t *testing.T) {
	public, _ := sftpTestKey(t)
	_, unknown := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	_, err := sftpConnect(context.Background(), sftpTestTarget(server, sftpTestKeyFile(t, unknown)))
	if !errors.Is(err, errSFTPSignIn) || !strings.Contains(err.Error(), "sign in failed") {
		t.Fatalf("error = %v, want a refused sign-in", err)
	}
}

// TestSFTPAuthMethodsOfferOneThing: a target never offers a key and a password
// together, and an unknown method offers nothing.
func TestSFTPAuthMethodsOfferOneThing(t *testing.T) {
	password := sftpAuthTestPassword(t)
	_, private := sftpTestKey(t)
	keyFile := sftpTestKeyFile(t, private)
	for name, c := range map[string]struct {
		target sftpTarget
		want   string
	}{
		"key":                   {sftpTarget{ID: "vault", KeyFile: keyFile}, ""},
		"key, named":            {sftpTarget{ID: "vault", Auth: sftpAuthKey, KeyFile: keyFile}, ""},
		"password":              {sftpTarget{ID: "vault", Auth: sftpAuthPassword, Password: password}, ""},
		"key with a password":   {sftpTarget{ID: "vault", Auth: sftpAuthKey, KeyFile: keyFile, Password: password}, "sources.vault.password must be empty when auth is key"},
		"password with a key":   {sftpTarget{ID: "vault", Auth: sftpAuthPassword, KeyFile: keyFile, Password: password}, "sources.vault.key_file and key_env must be empty when auth is password"},
		"password that is none": {sftpTarget{ID: "vault", Auth: sftpAuthPassword}, "sources.vault.password is required when auth is password"},
		"unknown method":        {sftpTarget{ID: "vault", Auth: "agent", Password: password}, "sources.vault.auth must be key or password"},
	} {
		methods, err := sftpAuthMethods(context.Background(), c.target)
		switch {
		case c.want == "" && (err != nil || len(methods) != 1):
			t.Errorf("%s: %d methods, error %v; want one method", name, len(methods), err)
		case c.want != "" && (err == nil || len(methods) != 0 || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %d methods, error %v; want %q", name, len(methods), err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), password) {
			t.Errorf("%s: the error holds the password", name)
		}
	}
}

// TestSFTPTargetNeverPrintsThePassword: no verb of fmt shows the password of a target.
func TestSFTPTargetNeverPrintsThePassword(t *testing.T) {
	password := sftpAuthTestPassword(t)
	public, _ := sftpTestKey(t)
	target := sftpTarget{ID: "vault", Address: "sftp.example.com:22", User: "night", HostKey: public, Auth: sftpAuthPassword, Password: password, Timeout: time.Second}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		for _, value := range []any{target, &target, []sftpTarget{target}, map[string]sftpTarget{"a": target}, fmt.Errorf("wrapped: %v", target)} {
			if text := fmt.Sprintf(verb, value); strings.Contains(text, password) {
				t.Errorf("%s of %T shows the password", verb, value)
			}
		}
	}
	if text := fmt.Sprintf("%+v", target); !strings.Contains(text, "sftp.example.com:22") || !strings.Contains(text, "Password:set") {
		t.Errorf("a printed target = %s", text)
	}
	if text := fmt.Sprintf("%v", sftpTarget{ID: "vault"}); !strings.Contains(text, "Password:none") || !strings.Contains(text, "HostKey:none") {
		t.Errorf("an empty target = %s", text)
	}
}
