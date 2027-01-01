package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	syncatomic "sync/atomic"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// The private key of an SFTP source is read when a connection opens and is
// kept nowhere: not in the settings, not in an error and not in a log.
const (
	sftpKeyFileLimit = 64 << 10
	// sftpAnswerBytes is what a server may send on one connection before an
	// operation asks for more. A connection that sends more is closed.
	sftpAnswerBytes = 1 << 20
)

var sftpKeyEnvPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

var (
	errSFTPHostKey    = errors.New("the server showed another host key than the saved one")
	errSFTPNoHostKey  = errors.New("the server did not show the saved host key")
	errSFTPKeyRead    = errors.New("the private key file cannot be read")
	errSFTPKeyLarge   = errors.New("the private key file is larger than 64 KiB")
	errSFTPKeyUnset   = errors.New("the variable is not set")
	errSFTPKeyInvalid = errors.New("this is not a private key that NightAgent can use")
	errSFTPPassphrase = errors.New("the private key needs a passphrase, which is not supported")
	errSFTPTooMuch    = errors.New("the server sent more than NightAgent accepts")
	errSFTPLate       = errors.New("the server did not answer in time")
)

// The steps of a connection, in their order. A failed connection names the
// step that failed: the health checks go by this and never by an error text,
// because the server can shape the text.
const (
	sftpStepKey     = "key"
	sftpStepConnect = "connect"
	sftpStepHostKey = "host key"
	sftpStepSignIn  = "sign in"
	sftpStepStart   = "start"
)

type sftpConnectError struct {
	step string
	err  error
}

func (e *sftpConnectError) Error() string { return e.err.Error() }
func (e *sftpConnectError) Unwrap() error { return e.err }

// sftpTarget is what one connection needs. It holds where the key is, never the key.
type sftpTarget struct {
	ID      string
	Address string
	User    string
	HostKey ssh.PublicKey
	KeyFile string
	KeyEnv  string
	Timeout time.Duration
}

// sftpConn is one connection for one operation. It closes itself when its
// time is over or when the server sent too much.
type sftpConn struct {
	*sftp.Client
	ctx       context.Context
	cancel    context.CancelFunc
	transport *ssh.Client
	session   *ssh.Session
	answers   *sftpBudget
}

func (c *sftpConn) Close() error {
	// The socket closes first, so that nothing below can wait for a server
	// that stopped reading or answering: the session would send its end, and
	// the client waits for its reader, which ends only with the socket.
	err := c.transport.Close()
	_ = c.session.Close()
	c.cancel()
	_ = c.Client.Close()
	if err == nil || errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// allow says how many bytes the next operation may receive.
func (c *sftpConn) allow(bytes int64) { c.answers.left.Store(bytes) }

// problem names why an operation failed: the end of the time and the byte
// limit count before what the closed connection says.
func (c *sftpConn) problem(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errSFTPTooMuch), errors.Is(err, errSFTPLate):
		return err // named already
	case c.answers.spent.Load():
		return errSFTPTooMuch
	case c.ctx.Err() != nil:
		return fmt.Errorf("%w: %w", errSFTPLate, c.ctx.Err())
	}
	return err
}

// sftpBudget counts what the server sends and closes the connection at the limit.
type sftpBudget struct {
	from  io.Reader
	left  syncatomic.Int64
	spent syncatomic.Bool
	stop  func()
}

func (b *sftpBudget) Read(p []byte) (int, error) {
	n, err := b.from.Read(p)
	if b.left.Add(-int64(n)) < 0 {
		b.spent.Store(true)
		b.stop()
		return 0, errSFTPTooMuch
	}
	return n, err
}

// sftpHostKey parses the saved host key: one public key line and nothing else.
func sftpHostKey(id, line string) (ssh.PublicKey, error) {
	key, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil || len(bytes.TrimSpace(rest)) > 0 {
		return nil, fmt.Errorf("sources.%s.host_key must be one public key line, such as ssh-ed25519 AAAA…", id)
	}
	return key, nil
}

// sftpHostKeyAlgorithms limits the handshake to the type of the saved key, so
// that a server cannot offer a key of another type instead.
func sftpHostKeyAlgorithms(key ssh.PublicKey) []string {
	if key.Type() == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	return []string{key.Type()}
}

// sftpConnect opens one connection for one operation. The server must show the
// saved host key before NightAgent signs in, the only way to sign in is the
// private key, and the only thing opened is the sftp subsystem: no shell and
// no command. Reading the key, the dial, the handshake and the start of the
// subsystem end with the timeout. The open connection lives for one more
// timeout at most, and closes earlier when ctx ends.
func sftpConnect(ctx context.Context, target sftpTarget) (*sftpConn, error) {
	failed := func(step string, err error) (*sftpConn, error) {
		return nil, &sftpConnectError{step: step, err: err}
	}
	if target.HostKey == nil {
		return failed(sftpStepKey, fmt.Errorf("sources.%s.host_key is required", target.ID))
	}
	opening, cancel := context.WithTimeout(ctx, target.Timeout)
	defer cancel()
	late := func() error {
		return fmt.Errorf("sources.%s: %w: %w", target.ID, errSFTPLate, opening.Err())
	}
	signer, err := sftpSignerIn(opening, target)
	if err != nil {
		return failed(sftpStepKey, err)
	}
	pinned := ssh.FixedHostKey(target.HostKey)
	var accepted, refused syncatomic.Bool
	config := &ssh.ClientConfig{
		User: target.User,
		Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			if err := pinned(hostname, remote, key); err != nil {
				refused.Store(true)
				return errSFTPHostKey
			}
			accepted.Store(true)
			return nil
		},
		HostKeyAlgorithms: sftpHostKeyAlgorithms(target.HostKey),
		Timeout:           target.Timeout,
	}
	var dialer net.Dialer
	raw, err := dialer.DialContext(opening, "tcp", target.Address)
	if err != nil {
		return failed(sftpStepConnect, fmt.Errorf("sources.%s: the server cannot be reached: %w", target.ID, err))
	}
	// The handshake takes no context, so the end of the time closes the socket.
	stopOpening := context.AfterFunc(opening, func() { _ = raw.Close() })
	conn, channels, requests, err := ssh.NewClientConn(raw, target.Address, config)
	if err != nil {
		stopOpening()
		_ = raw.Close()
		switch {
		case refused.Load():
			return failed(sftpStepHostKey, fmt.Errorf("sources.%s.host_key: %w", target.ID, errSFTPHostKey))
		case opening.Err() != nil:
			return failed(sftpStepConnect, late())
		case !accepted.Load():
			// The handshake ended before the server proved the saved key, such
			// as a server that has only a key of another type.
			return failed(sftpStepHostKey, fmt.Errorf("sources.%s.host_key: %w: %w", target.ID, errSFTPNoHostKey, err))
		}
		return failed(sftpStepSignIn, fmt.Errorf("sources.%s: sign in failed: %w", target.ID, err))
	}
	transport := ssh.NewClient(conn, channels, requests)
	opened, err := sftpStart(transport)
	if err != nil {
		stopOpening()
		_ = transport.Close()
		if opening.Err() != nil {
			return failed(sftpStepConnect, late())
		}
		return failed(sftpStepStart, fmt.Errorf("sources.%s: the server did not start SFTP: %w", target.ID, err))
	}
	if !stopOpening() {
		opened.ctx, opened.cancel = context.WithCancel(ctx)
		_ = opened.Close()
		return failed(sftpStepConnect, late())
	}
	opened.ctx, opened.cancel = context.WithTimeout(ctx, target.Timeout)
	context.AfterFunc(opened.ctx, func() { _ = transport.Close() })
	return opened, nil
}

// sftpStart asks for the sftp subsystem on one session and for nothing else,
// and counts every byte the server sends on it.
func sftpStart(transport *ssh.Client) (*sftpConn, error) {
	session, err := transport.NewSession()
	if err != nil {
		return nil, err
	}
	if err := session.RequestSubsystem("sftp"); err != nil {
		return nil, errors.Join(err, session.Close())
	}
	toServer, err := session.StdinPipe()
	if err != nil {
		return nil, errors.Join(err, session.Close())
	}
	fromServer, err := session.StdoutPipe()
	if err != nil {
		return nil, errors.Join(err, session.Close())
	}
	answers := &sftpBudget{from: fromServer, stop: func() { _ = transport.Close() }}
	answers.left.Store(sftpAnswerBytes)
	client, err := sftp.NewClientPipe(answers, toServer)
	if err != nil {
		return nil, errors.Join(err, session.Close())
	}
	return &sftpConn{Client: client, transport: transport, session: session, answers: answers}, nil
}
