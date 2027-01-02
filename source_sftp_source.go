package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

func init() {
	registerSourceKind(sourceKind{
		Name: "sftp", Label: "SFTP", Remote: true,
		Fields: sftpSourceFields,
		Check:  checkSFTPSource,
		Open:   openSFTPSource,
	})
}

// sftpSource reads prompts from a folder on an SFTP server. It only reads:
// the settings accept the kind with read_only alone, so it takes no claim on
// the server, moves no prompt and writes no answer. Its operations share the
// connections of one pool, which starts with the first List or Read and ends
// with Close (source_sftp_pooled.go).
type sftpSource struct {
	config sourceConfig
	target sftpTarget
	folder string

	mu     sync.Mutex // guards pool and closed; never held during I/O
	pool   sftpPooler
	closed bool

	// kept is the source whose pool this one uses instead of its own: the one
	// it replaced at a save of the settings that changed nothing of the
	// connection (source_sftp_keep.go). It is set before the source is used.
	kept *sftpSource
}

// openSFTPSource checks the fields and opens nothing: the key is read and the
// server is reached when the source is used, so a server that is down never
// stops the settings from loading.
func openSFTPSource(config sourceConfig, env sourceEnv) (source, error) {
	if err := checkSFTPSource(config, env.Settings); err != nil {
		return nil, err
	}
	target, err := sftpTargetOf(config)
	if err != nil {
		return nil, err
	}
	return &sftpSource{config: config, target: target, folder: fieldText(config.Fields["path"])}, nil
}

func (s *sftpSource) Config() sourceConfig { return s.config }

// with runs one reading operation on a read connection of the pool. The call
// has a time limit of its own, which covers the wait for a connection, the
// sign in of a new one and the operation.
func (s *sftpSource) with(ctx context.Context, do func(*sftpConn) error) error {
	pool, err := s.startPool()
	if err != nil {
		return s.poolProblem(err)
	}
	ctx, cancel := context.WithTimeout(ctx, s.target.Timeout)
	defer cancel()
	err = pool.Do(ctx, sftpClassRead, func(ctx context.Context, pooled sftpPoolConn) error {
		conn, ok := pooled.(*sftpConn)
		if !ok {
			return errSFTPPoolConn
		}
		defer conn.use(ctx)()
		// The error texts of the server passed conn.problem inside the operation.
		// The name of a prompt is not searched: it is shown in the list as it is.
		return conn.ended(do(conn))
	})
	if err != nil && s.isClosed() && !errors.Is(err, errSFTPPoolClosed) {
		// The call lost its connection to Close: that is why it ended.
		err = fmt.Errorf("%w: %w", errSFTPPoolClosed, err)
	}
	return s.poolProblem(err)
}

// sftpShortError is an error of the source with its text made into what
// sftpDetail shows. The server shapes these texts (a status message can be
// 256 KiB), and they are kept per file in the waiting list, in last_error and
// in log records. What the error is (errors.Is and errors.As) stays.
type sftpShortError struct {
	text string
	err  error
}

func (e *sftpShortError) Error() string { return e.text }
func (e *sftpShortError) Unwrap() error { return e.err }

// sftpShort makes the text of an error that leaves the source one line without
// control characters and cuts it. An error whose text is that already stays as it is.
func sftpShort(err error) error {
	if err == nil {
		return nil
	}
	text := sftpDetail(err)
	if text == err.Error() {
		return err
	}
	return &sftpShortError{text: text, err: err}
}

func (s *sftpSource) List(ctx context.Context) ([]sourceEntry, error) {
	var entries []sourceEntry
	err := s.with(ctx, func(conn *sftpConn) (err error) {
		entries, err = sftpList(conn, s.folder)
		return err
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

func (s *sftpSource) Read(ctx context.Context, entry sourceEntry) ([]byte, sourceEntry, error) {
	// The name is checked before anything is sent to the server.
	if _, err := sftpRemotePath(s.folder, entry.Name); err != nil {
		return nil, sourceEntry{}, err
	}
	var body []byte
	var current sourceEntry
	err := s.with(ctx, func(conn *sftpConn) (err error) {
		body, current, err = sftpRead(conn, s.folder, entry.Name, sftpMaxPromptBytes)
		return err
	})
	if err != nil {
		return nil, sourceEntry{}, err
	}
	return body, current, nil
}

// Begin, Claim and Finish write nothing: a read-only source keeps its prompts
// where they are and marks nothing on the server, so no prompt is ever lost
// to another instance and none is removed after its run.
func (s *sftpSource) Begin(_ context.Context, start sourceStart) (sourceLease, error) {
	return sourceLease{Start: start}, nil
}

func (s *sftpSource) Claim(context.Context, sourceLease, []sourceEntry) ([]sourceEntry, error) {
	return nil, nil
}

func (s *sftpSource) Finish(context.Context, sourceLease, bool, []sourceEntry) []sourceLeft {
	return nil
}

func (s *sftpSource) Put(context.Context, string, []byte, bool) error { return errSFTPReadOnly }

func (s *sftpSource) Remove(context.Context, string) error { return errSFTPReadOnly }

// Publish copies nothing. The settings refuse an answers folder for this kind,
// so a step of this source never waits for a copy.
func (s *sftpSource) Publish(context.Context, outputSet) error { return nil }

// Check reports the health checks. A source that was not used yet makes one
// connection for it and closes it. A source in use asks its health connection:
// the result of its last timed run, or a run now when that is older than the
// time between two runs.
func (s *sftpSource) Check(ctx context.Context) sourceHealth {
	if s.isClosed() {
		return sftpPooledHealth(s.poolProblem(errSFTPPoolClosed), 0)
	}
	pool := s.startedPool()
	if pool == nil {
		return sftpCheck(ctx, s.target, s.folder)
	}
	started := time.Now()
	at, err := pool.LastHealth()
	if at.IsZero() || time.Since(at) > sftpPoolHealthEvery {
		callCtx, cancel := context.WithTimeout(ctx, s.target.Timeout)
		defer cancel()
		err = pool.Do(callCtx, sftpClassHealth, s.checkFolder)
	}
	return sftpPooledHealth(s.poolProblem(err), time.Since(started).Milliseconds())
}

// A prompt of this source has no files folder yet.
func (s *sftpSource) HasFiles(string) bool { return false }

func (s *sftpSource) ListFiles(context.Context, string) ([]fileItem, error) { return nil, nil }

func (s *sftpSource) CopyFiles(context.Context, string, string, filesLimits) (*filesManifest, error) {
	return nil, nil
}

func (s *sftpSource) PutFile(context.Context, string, string, io.Reader, int64) error {
	return errSFTPReadOnly
}

func (s *sftpSource) RemoveFiles(context.Context, string, string) error { return errSFTPReadOnly }

func (s *sftpSource) MoveFiles(context.Context, string, string) error { return errSFTPReadOnly }
