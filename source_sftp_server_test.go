package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	syncatomic "sync/atomic"
	"testing"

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
	mu        sync.Mutex
	conns     []net.Conn
	handlers  sftp.Handlers
	config    *ssh.ServerConfig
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
	server := &sftpTestServer{HostKey: hostSigner.PublicKey(), handlers: sftp.InMemHandler()}
	server.config = &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			server.SignIns.Add(1)
			if allowed != nil && bytes.Equal(key.Marshal(), allowed.Marshal()) {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("unknown key")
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
		go s.serve(raw)
	}
}

func (s *sftpTestServer) serve(raw net.Conn) {
	defer s.waitGroup.Done()
	defer raw.Close()
	_, channels, requests, err := ssh.NewServerConn(raw, s.config)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	for offered := range channels {
		if offered.ChannelType() != "session" {
			s.NotSFTP.Add(1)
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
				if !isSFTP {
					s.NotSFTP.Add(1)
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
