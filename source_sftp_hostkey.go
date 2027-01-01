package main

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

// sftpHostKeyFetchTime is the whole time one fetch of a host key may take:
// the lookup of the name, the dial and the start of the handshake. It is a
// variable only so that the tests need not wait ten seconds.
var sftpHostKeyFetchTime = 10 * time.Second

// sftpHostLimit is the longest host a fetch accepts; no name of a server is longer.
const sftpHostLimit = 253

// sftpHostKeyFetching is true while a fetch runs: there is one at a time.
var sftpHostKeyFetching syncatomic.Bool

var (
	// errSFTPHostKeySeen ends the handshake as soon as the key is known.
	errSFTPHostKeySeen  = errors.New("the host key was read")
	errSFTPUnreachable  = errors.New("the server cannot be reached")
	errSFTPHostKeyBusy  = errors.New("another host key is being fetched")
	errSFTPHostKeyInput = errors.New("not a host and a port")
	errSFTPNoKeyShown   = errors.New("the server showed no host key")
)

// sftpFetchedHostKey is what a server showed. Nobody has confirmed it yet:
// it becomes the saved host key only when the user accepts the fingerprint.
type sftpFetchedHostKey struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"`
	HostKey     string `json:"host_key"`
}

// sftpFetchHostKey asks a server for its host key and ends the connection
// inside the host key callback: before any sign-in, so no account name, key or
// password is sent, and none is read. Its errors are fixed sentences; nothing
// the server or the network said is repeated. One fetch runs at a time.
func sftpFetchHostKey(ctx context.Context, host string, port int) (sftpFetchedHostKey, error) {
	if !sftpHostValid(host) || len(host) > sftpHostLimit || !sftpPortValid(port) {
		return sftpFetchedHostKey{}, errSFTPHostKeyInput
	}
	if !sftpHostKeyFetching.CompareAndSwap(false, true) {
		return sftpFetchedHostKey{}, errSFTPHostKeyBusy
	}
	defer sftpHostKeyFetching.Store(false)
	ctx, cancel := context.WithTimeout(ctx, sftpHostKeyFetchTime)
	defer cancel()
	address := net.JoinHostPort(host, strconv.Itoa(port))
	var dialer net.Dialer
	raw, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		if ctx.Err() != nil {
			return sftpFetchedHostKey{}, errSFTPLate
		}
		return sftpFetchedHostKey{}, errSFTPUnreachable
	}
	// The handshake takes no context, so the end of the time closes the socket.
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	defer func() { _ = raw.Close() }()
	var mu sync.Mutex
	var shown ssh.PublicKey
	greeting := &sftpGreeting{Conn: raw}
	conn, _, _, err := ssh.NewClientConn(greeting, address, &ssh.ClientConfig{
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			mu.Lock()
			shown = key
			mu.Unlock()
			return errSFTPHostKeySeen
		},
		Timeout: sftpHostKeyFetchTime,
	})
	if err == nil {
		// The callback refuses every key, so this cannot happen; if it does,
		// nothing of the connection is used.
		_ = conn.Close()
		return sftpFetchedHostKey{}, errSFTPNoKeyShown
	}
	mu.Lock()
	key := shown
	mu.Unlock()
	switch {
	case key != nil:
		return sftpFetchedHostKey{
			Host: host, Port: port, Type: key.Type(), Fingerprint: ssh.FingerprintSHA256(key),
			HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))),
		}, nil
	case ctx.Err() != nil:
		return sftpFetchedHostKey{}, errSFTPLate
	case !greeting.ssh.Load():
		return sftpFetchedHostKey{}, errSFTPNotSSH
	}
	return sftpFetchedHostKey{}, errSFTPNoKeyShown
}
