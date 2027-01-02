package main

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/crypto/ssh"
)

// sourcePooled is a source that shows the state of its connections on its
// health row. PoolState never waits for the server.
type sourcePooled interface {
	PoolState() sftpPoolState
}

// sourceCleanErrors is a source that takes its secrets out of its errors
// itself, where the text of a server comes in. The scrubber of the log is not
// run over them for the row of the source: it would also mask NightAgent's own
// words that are the same as a secret, and so show what the secret is.
type sourceCleanErrors interface {
	errorsAreClean()
}

func (s *sftpSource) errorsAreClean() {}

// errSFTPPoolConn is a fault of the program: the pool of an SFTP source holds
// only the connections that its own dial opened.
var errSFTPPoolConn = errors.New("the pool handed out a connection of an unknown kind")

// sftpDialError adds what kind of failure a dial was (for the pool's waiting
// times) and leaves the text and the step of the failure as they are.
type sftpDialError struct {
	err  error
	kind error
}

func (e *sftpDialError) Error() string   { return e.err.Error() }
func (e *sftpDialError) Unwrap() []error { return []error{e.err, e.kind} }

// sftpDialer is the dial of a pool. Every connection, the first and each one
// after a lost one, opens through sftpOpen, so the server must show the saved
// host key before every sign in.
func sftpDialer(target sftpTarget) sftpDialFunc {
	return func(ctx context.Context, _ sftpConnClass) (sftpPoolConn, error) {
		conn, err := sftpOpen(ctx, target)
		if err != nil {
			return nil, sftpDialProblem(err)
		}
		return conn, nil
	}
}

// sftpDialProblem names the kind of a failed dial by the step that was reached
// and by the type of the error, never by a text of the server.
func sftpDialProblem(err error) error {
	var failure *sftpConnectError
	var noChannel *ssh.OpenChannelError
	var kind error
	switch {
	case errors.Is(err, errSFTPHostKey), errors.Is(err, errSFTPNoHostKey):
		kind = errSFTPHostKey
	case errors.Is(err, errSFTPLate):
		// A server that is slow is not one that refused.
	case errors.As(err, &noChannel):
		// The account is in and the server opens no further session.
		kind = errSFTPSessionLimit
	case errors.As(err, &failure) && failure.step == sftpStepSignIn:
		kind = errSFTPSignIn
	}
	if kind == nil || errors.Is(err, kind) {
		return err
	}
	return &sftpDialError{err: err, kind: kind}
}

// use binds the connection to one call: its operations go by ctx, and the end
// of ctx closes the transport, because most SFTP operations take no context.
// The returned function ends the binding and leaves an open connection open.
func (c *sftpConn) use(ctx context.Context) (done func()) {
	c.ctx = ctx
	stop := context.AfterFunc(ctx, func() { _ = c.transport.Close() })
	return func() { stop() }
}

// Dead says whether the transport ended or the server sent too much.
func (c *sftpConn) Dead() bool {
	select {
	case <-c.gone:
		return true
	default:
		return c.answers.spent.Load()
	}
}

// Ping is one small question to the server, which also keeps the connection alive.
func (c *sftpConn) Ping(ctx context.Context) error {
	defer c.use(ctx)()
	c.allow(sftpAnswerBytes)
	_, err := c.RealPath(".")
	return c.problem(err)
}

// startPool returns the pool and starts it at the first use.
func (s *sftpSource) startPool() (sftpPooler, error) {
	s = s.holder()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errSFTPPoolClosed
	}
	if s.pool == nil {
		read, write := sftpPoolSizesOf(s.config)
		s.pool = newSFTPPool(sftpPoolOptions{
			Dial: sftpDialer(s.target), Read: read, Write: write,
			CallTimeout: s.target.Timeout, Health: s.checkFolder, Scrub: sftpPoolScrub,
		})
	}
	return s.pool, nil
}

// startedPool returns the pool, or nil when the source was not used yet.
func (s *sftpSource) startedPool() sftpPooler {
	s = s.holder()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pool
}

// isClosed says whether Close was called: such a source opens nothing.
func (s *sftpSource) isClosed() bool {
	s = s.holder()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// checkFolder is the timed health run of the pool: the folder is asked for on
// the health connection, which is one round trip and keeps it alive.
func (s *sftpSource) checkFolder(ctx context.Context, pooled sftpPoolConn) error {
	conn, ok := pooled.(*sftpConn)
	if !ok {
		return errSFTPPoolConn
	}
	defer conn.use(ctx)()
	return sftpFolderCheck(conn, s.folder)
}

// PoolState is the pool for the health row. A source that was not used yet
// has nothing open.
func (s *sftpSource) PoolState() sftpPoolState {
	if pool := s.startedPool(); pool != nil {
		return pool.State()
	}
	read, write := sftpPoolSizesOf(s.config)
	return sftpPoolState{
		State:  "idle",
		Read:   sftpPoolClassState{Size: read},
		Write:  sftpPoolClassState{Size: write},
		Health: sftpPoolClassState{Size: sftpPoolHealthSize},
	}
}

// Close ends the pool and with it every connection of the source. Calls that
// run end with an error, and the source opens nothing afterwards.
func (s *sftpSource) Close(ctx context.Context) error {
	s = s.holder()
	s.mu.Lock()
	pool := s.pool
	s.closed = true
	s.mu.Unlock()
	if pool == nil {
		return nil
	}
	if err := pool.Close(ctx); err != nil {
		return &sftpShortError{text: fmt.Sprintf("sources.%s: the connections did not close in time", s.config.ID), err: err}
	}
	return nil
}

// poolProblem gives the errors of the pool itself one fixed sentence each,
// which names the source, and cuts every other text to what may leave the
// source. What the error is (errors.Is and errors.As) stays.
func (s *sftpSource) poolProblem(err error) error {
	sentence := ""
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errSFTPPoolClosed):
		sentence = "the source is closed, because the settings changed or NightAgent stops"
	case errors.Is(err, errSFTPPoolBusy):
		sentence = "too many calls are waiting for a connection"
	case errors.Is(err, errSFTPPoolWait):
		sentence = "the server did not answer in time: no connection became free"
	case errors.Is(err, errSFTPPoolDown):
		sentence = "the last connection failed, and the next one is tried later"
	case errors.Is(err, errSFTPPoolConn):
		sentence = errSFTPPoolConn.Error()
	default:
		return sftpShort(err)
	}
	return &sftpShortError{text: fmt.Sprintf("sources.%s: %s", s.config.ID, sentence), err: err}
}

// sftpPoolScrub is the text of an error in the state of the pool: one line and
// 300 bytes at most. The text of the server passed sftpHide by now. The scrubber
// of the log is left out here: it would also mask the words of NightAgent that
// are the same as a secret, such as the ID of the source, and so show what the
// secret is. So a password that was replaced during this run is not searched
// for any more. The log itself scrubs every record.
func sftpPoolScrub(err error) string { return sftpDetail(err) }
