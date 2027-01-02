package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"slices"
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
	errSFTPNotSSH     = errors.New("the server did not answer as an SSH server")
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

// sftpTarget is what one connection needs. It holds where the key is, never
// the key. It does hold the password of a password sign-in, so it prints
// itself without it (source_sftp_auth.go).
type sftpTarget struct {
	ID       string
	Address  string
	User     string
	HostKey  ssh.PublicKey
	Auth     string // sftpAuthKey (also when empty) or sftpAuthPassword
	KeyFile  string
	KeyEnv   string
	Password string
	Timeout  time.Duration
}

// sftpConn is one connection. It closes itself when the time of its call is
// over or when the server sent too much. ctx is the time of the call that
// uses it now: one call at a time uses a connection.
type sftpConn struct {
	*sftp.Client
	ctx       context.Context
	cancel    context.CancelFunc
	transport *ssh.Client
	session   *ssh.Session
	answers   *sftpBudget
	gone      chan struct{} // closed when the transport ended
	// secret is the password of the sign-in. The server knows it and can send
	// it back in the text of a failure, so problem and Close look for it there.
	secret string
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
	return sftpHide(err, c.secret)
}

// allow says how many bytes the next operation may receive.
func (c *sftpConn) allow(bytes int64) { c.answers.left.Store(bytes) }

// problem is the error of one question to the server: why it failed (ended),
// or the text of the server without the password. Every error of the client
// goes through it before NightAgent puts its own words around it.
func (c *sftpConn) problem(err error) error {
	named := c.ended(err)
	if errors.Is(named, errSFTPTooMuch) || errors.Is(named, errSFTPLate) {
		return named
	}
	return sftpHide(named, c.secret)
}

// ended names the end of the time and the byte limit as the reason why an
// operation failed: they count before what the closed connection says. It
// hides nothing, so it is also for an error that holds words of NightAgent.
func (c *sftpConn) ended(err error) error {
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

// sftpHostKey parses the saved host key: one public key line and nothing else,
// of a type that the fetch of a host key asks for too. A certificate ends when
// it is renewed, and no connect asks for the other types.
func sftpHostKey(id, line string) (ssh.PublicKey, error) {
	key, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil || len(bytes.TrimSpace(rest)) > 0 {
		return nil, fmt.Errorf("sources.%s.host_key must be one public key line, such as ssh-ed25519 AAAA…", id)
	}
	for _, algorithm := range sftpHostKeyAlgorithms(key) {
		if !slices.Contains(sftpFetchHostKeyAlgorithms(), algorithm) {
			return nil, fmt.Errorf("sources.%s.host_key must be a plain host key of type Ed25519, ECDSA or RSA, not a certificate", id)
		}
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

// sftpOpen opens one connection: every connection of a source opens here, the
// first and each one after a lost one. The server must show the saved host key
// before NightAgent signs in, and the only thing opened is the sftp subsystem:
// no shell and no command. Reading the key, the dial, the handshake and the
// start of the subsystem end with the timeout. The open connection has no time
// limit of its own: the call that uses it sets one (use).
func sftpOpen(ctx context.Context, target sftpTarget) (*sftpConn, error) {
	failed := func(step string, err error) (*sftpConn, error) {
		return nil, &sftpConnectError{step: step, err: err}
	}
	// The server words its own refusal, and from the sign-in on it has the
	// password. Only its text is searched, not the sentence around it.
	said := func(err error) error { return sftpHide(err, target.Password) }
	if target.HostKey == nil {
		return failed(sftpStepKey, fmt.Errorf("sources.%s.host_key is required", target.ID))
	}
	opening, cancel := context.WithTimeout(ctx, target.Timeout)
	defer cancel()
	late := func() error {
		return fmt.Errorf("sources.%s: %w: %w", target.ID, errSFTPLate, opening.Err())
	}
	methods, err := sftpAuthMethods(opening, target)
	if err != nil {
		return failed(sftpStepKey, err)
	}
	pinned := ssh.FixedHostKey(target.HostKey)
	var accepted, refused syncatomic.Bool
	config := &ssh.ClientConfig{
		User: target.User,
		Auth: methods,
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
	greeting := &sftpGreeting{Conn: raw}
	conn, channels, requests, err := ssh.NewClientConn(greeting, target.Address, config)
	if err != nil {
		stopOpening()
		_ = raw.Close()
		// The step that failed is the one that was reached, by what NightAgent
		// itself saw (the flags), never by the text of the error.
		switch {
		case refused.Load():
			return failed(sftpStepHostKey, fmt.Errorf("sources.%s.host_key: %w", target.ID, errSFTPHostKey))
		case accepted.Load() && opening.Err() != nil:
			// The server proved the saved key and then stopped answering.
			return failed(sftpStepSignIn, late())
		case accepted.Load():
			return failed(sftpStepSignIn, fmt.Errorf("sources.%s: sign in failed: %w", target.ID, sftpSignInError{said(err)}))
		case opening.Err() != nil:
			return failed(sftpStepConnect, late())
		case !greeting.ssh.Load():
			// Something answered on the port, and it is not an SSH server.
			return failed(sftpStepConnect, fmt.Errorf("sources.%s: %w: %w", target.ID, errSFTPNotSSH, said(err)))
		}
		// The handshake ended before the server proved the saved key, such as
		// a server that has only a key of another type.
		return failed(sftpStepHostKey, fmt.Errorf("sources.%s.host_key: %w: %w", target.ID, errSFTPNoHostKey, said(err)))
	}
	transport := ssh.NewClient(conn, channels, requests)
	opened, err := sftpStart(transport)
	if err != nil {
		stopOpening()
		_ = transport.Close()
		// The key and the account were accepted, so the connection is not to
		// blame: the start of SFTP is, also when it ran out of time.
		if opening.Err() != nil {
			return failed(sftpStepStart, late())
		}
		return failed(sftpStepStart, fmt.Errorf("sources.%s: the server did not start SFTP: %w", target.ID, said(err)))
	}
	if !stopOpening() {
		_ = opened.Close()
		return failed(sftpStepStart, late())
	}
	opened.secret = target.Password
	return opened, nil
}

// sftpConnect opens one connection for one operation, outside the pool: a
// health check of a source that was not used yet, and the tests. It lives for
// one timeout at most, and closes earlier when ctx ends.
func sftpConnect(ctx context.Context, target sftpTarget) (*sftpConn, error) {
	opened, err := sftpOpen(ctx, target)
	if err != nil {
		return nil, err
	}
	opened.ctx, opened.cancel = context.WithTimeout(ctx, target.Timeout)
	context.AfterFunc(opened.ctx, func() { _ = opened.transport.Close() })
	return opened, nil
}

// sftpGreeting watches the first bytes a server sends and notes whether a line
// of them starts with "SSH-", which is how every SSH server begins. A port
// that answers with anything else is not an SSH server.
type sftpGreeting struct {
	net.Conn
	ssh  syncatomic.Bool
	line []byte // the start of the line that is being read, at most four bytes
	seen int    // bytes looked at; the greeting is in the first few
}

// sftpGreetingBytes is how far into the answer the greeting is looked for.
const sftpGreetingBytes = 4096

func (g *sftpGreeting) Read(to []byte) (int, error) {
	count, err := g.Conn.Read(to)
	for _, char := range to[:count] {
		if g.seen >= sftpGreetingBytes || g.ssh.Load() {
			break
		}
		g.seen++
		switch {
		case char == '\n':
			g.line = g.line[:0]
		case len(g.line) < 4:
			if g.line = append(g.line, char); string(g.line) == "SSH-" {
				g.ssh.Store(true)
			}
		}
	}
	return count, err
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
	conn := &sftpConn{
		Client: client, transport: transport, session: session, answers: answers,
		ctx: context.Background(), cancel: func() {}, gone: make(chan struct{}),
	}
	go func() {
		// Ends with the transport, which every path closes: Close, the end of
		// a call's time, the byte limit and the server itself.
		_ = transport.Wait()
		close(conn.gone)
	}()
	return conn, nil
}
