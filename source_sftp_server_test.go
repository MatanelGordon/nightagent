package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sftpTestServer is an SFTP server in this process on a loopback port. Its
// keys are made in the test and thrown away with it.
type sftpTestServer struct {
	Address   string
	HostKey   ssh.PublicKey
	SignIns   syncatomic.Int32 // public key offers that reached the server
	NotSFTP   syncatomic.Int32 // channel requests other than the sftp subsystem
	Open      syncatomic.Int32 // connections that have not ended
	NoSFTP    syncatomic.Bool  // the account may sign in, the subsystem is refused
	Connects  syncatomic.Int32 // connections that ever reached the server
	Passwords syncatomic.Int32 // passwords that were tried

	// The hostile modes. A number counts connections from 1, and 0 is off.
	Hang              syncatomic.Bool  // the sign in works, then nothing is answered
	Flood             syncatomic.Bool  // the sign in works, then requests come without end
	Flooded           syncatomic.Int64 // requests of the flood that were sent
	RefuseConnFrom    syncatomic.Int32 // this connection and every later one is closed at once
	RefuseSessionFrom syncatomic.Int32 // on this connection and every later one no session opens
	MaxOpen           syncatomic.Int32 // a connection beyond this many open ones is closed at once
	NewHostKeyAfter   syncatomic.Int32 // later connections are shown OtherHostKey
	OtherHostKey      ssh.PublicKey

	mu        sync.Mutex
	password  string // the one password that signs in; empty: none does
	refusal   string // what the server says when it opens no session
	conns     []net.Conn
	handlers  sftp.Handlers
	config    *ssh.ServerConfig
	other     *ssh.ServerConfig // the same server with OtherHostKey
	listener  net.Listener
	waitGroup sync.WaitGroup
}

// sftpTestKey makes a client key and returns its public half and its PEM text.
func sftpTestKey(t *testing.T) (ssh.PublicKey, []byte) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey(), pem.EncodeToMemory(block)
}

// sftpTestSecrets are the texts of a key that no answer, file or record may
// hold: every line of its body, and every piece of 24 characters of the body
// that another key does not have as well. The start of the body is the same
// for every key of the kind, so a search for it alone would prove nothing.
func sftpTestSecrets(t *testing.T, key []byte) []string {
	t.Helper()
	_, other := sftpTestKey(t)
	body := func(text []byte) (string, []string) {
		lines := strings.Split(strings.TrimSpace(string(text)), "\n")
		if len(lines) < 3 {
			t.Fatal("the key has no body")
		}
		return strings.Join(lines[1:len(lines)-1], ""), lines[1 : len(lines)-1]
	}
	whole, lines := body(key)
	shared, _ := body(other)
	secrets := []string{"PRIVATE KEY"}
	for _, line := range lines {
		if !strings.Contains(shared, line) {
			secrets = append(secrets, line)
		}
	}
	for at := 0; at+24 <= len(whole); at += 4 {
		if piece := whole[at : at+24]; !strings.Contains(shared, piece) {
			secrets = append(secrets, piece)
		}
	}
	if len(secrets) < 20 {
		t.Fatalf("only %d texts to search for", len(secrets))
	}
	return secrets
}

// sftpTestNoKey fails when text holds any part of a key.
func sftpTestNoKey(t *testing.T, what, text string, secrets []string) {
	t.Helper()
	for _, secret := range secrets {
		if strings.Contains(text, secret) {
			t.Fatalf("%s holds key material", what)
		}
	}
}

// sftpTestSource opens the source of a folder on the test server.
func sftpTestSource(t *testing.T, server *sftpTestServer, keyFile, folder string, timeout time.Duration) *sftpSource {
	t.Helper()
	host, port, err := net.SplitHostPort(server.Address)
	if err != nil {
		t.Fatal(err)
	}
	number, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	config := sourceConfig{ID: "drop", Kind: "sftp", Name: "Drop", Enabled: true, ReadOnly: true, Snapshot: "keep", Timeout: timeout, Fields: map[string]any{
		"host": host, "port": number, "user": "night", "path": folder, "key_file": keyFile, "key_env": "", "outputs": "",
		"host_key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.HostKey))),
	}}
	opened, err := openSFTPSource(config, sourceEnv{})
	if err != nil {
		t.Fatal(err)
	}
	return sftpTestEnds(t, opened.(*sftpSource))
}

// sftpTestEnds closes a source at the end of its test, so that the pool of a
// source that was used leaves no goroutine and no connection behind.
func sftpTestEnds(t *testing.T, src *sftpSource) *sftpSource {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := src.Close(ctx); err != nil {
			t.Logf("closing the source at the end of the test: %v", err)
		}
	})
	return src
}

func sftpTestKeyFile(t *testing.T, content []byte) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(name, content, 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func startSFTPTestServer(t *testing.T, allowed ssh.PublicKey) *sftpTestServer {
	t.Helper()
	_, hostPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPrivate)
	if err != nil {
		t.Fatal(err)
	}
	_, otherPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherSigner, err := ssh.NewSignerFromKey(otherPrivate)
	if err != nil {
		t.Fatal(err)
	}
	server := &sftpTestServer{HostKey: hostSigner.PublicKey(), OtherHostKey: otherSigner.PublicKey(), refusal: "no more sessions", handlers: sftp.InMemHandler()}
	configOf := func(host ssh.Signer) *ssh.ServerConfig {
		config := &ssh.ServerConfig{
			PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
				server.SignIns.Add(1)
				if allowed != nil && bytes.Equal(key.Marshal(), allowed.Marshal()) {
					return &ssh.Permissions{}, nil
				}
				return nil, errors.New("unknown key")
			},
			PasswordCallback: func(_ ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
				server.Passwords.Add(1)
				server.mu.Lock()
				want := server.password
				server.mu.Unlock()
				if want != "" && string(password) == want {
					return &ssh.Permissions{}, nil
				}
				return nil, errors.New("wrong password")
			},
		}
		config.AddHostKey(host)
		return config
	}
	server.config, server.other = configOf(hostSigner), configOf(otherSigner)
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

func (s *sftpTestServer) accept() {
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
		go s.serve(raw, s.Connects.Add(1), s.Open.Add(1))
	}
}

// SetPassword makes the server accept this password for every account.
func (s *sftpTestServer) SetPassword(password string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.password = password
}

// SetRefusal chooses what the server says when it opens no session.
func (s *sftpTestServer) SetRefusal(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refusal = text
}

// Drop closes every connection from the side of the server.
func (s *sftpTestServer) Drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, conn := range s.conns {
		_ = conn.Close()
	}
}

// sftpTestFrom says whether a mode that counts connections from 1 holds for this one.
func sftpTestFrom(mode *syncatomic.Int32, number int32) bool {
	from := mode.Load()
	return from > 0 && number >= from
}

func (s *sftpTestServer) serve(raw net.Conn, number, open int32) {
	defer s.waitGroup.Done()
	defer s.Open.Add(-1)
	defer func() { _ = raw.Close() }()
	if limit := s.MaxOpen.Load(); sftpTestFrom(&s.RefuseConnFrom, number) || limit > 0 && open > limit {
		return
	}
	config := s.config
	if after := s.NewHostKeyAfter.Load(); after > 0 && number > after {
		config = s.other
	}
	conn, channels, requests, err := ssh.NewServerConn(raw, config)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	for s.Flood.Load() {
		// No channel is answered either: the client gets only requests.
		if _, _, err := conn.SendRequest("flood@example.com", false, make([]byte, 16<<10)); err != nil {
			return
		}
		s.Flooded.Add(1)
	}
	if s.Hang.Load() {
		_ = conn.Wait() // no channel is answered until the client leaves
		return
	}
	for offered := range channels {
		if offered.ChannelType() != "session" {
			s.NotSFTP.Add(1)
			_ = offered.Reject(ssh.UnknownChannelType, "session only")
			continue
		}
		if sftpTestFrom(&s.RefuseSessionFrom, number) {
			s.mu.Lock()
			text := s.refusal
			s.mu.Unlock()
			_ = offered.Reject(ssh.ResourceShortage, text)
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
				if !isSFTP {
					s.NotSFTP.Add(1)
				}
				if isSFTP && s.NoSFTP.Load() {
					_ = request.Reply(false, nil)
					continue
				}
				_ = request.Reply(isSFTP, nil)
				if isSFTP {
					s.waitGroup.Add(1)
					go func() {
						defer s.waitGroup.Done()
						files := sftp.NewRequestServer(channel, s.handlers)
						_ = files.Serve()
						_ = files.Close()
						_ = channel.Close()
					}()
				}
			}
		}()
	}
}

// startSilentServer accepts connections and never answers them.
func startSilentServer(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range conns {
			_ = conn.Close()
		}
	})
	return listener.Addr().String()
}
