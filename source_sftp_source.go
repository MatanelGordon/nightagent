package main

import (
	"context"
	"io"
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
// the server, moves no prompt and writes no answer. Each operation opens its
// own connection and closes it.
type sftpSource struct {
	config sourceConfig
	target sftpTarget
	folder string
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

// with runs one operation on a connection of its own. The connection has a
// time limit and is closed when the operation ends, however it ends.
func (s *sftpSource) with(ctx context.Context, do func(*sftpConn) error) error {
	conn, err := sftpConnect(ctx, s.target)
	if err != nil {
		return sftpShort(err)
	}
	err = conn.problem(do(conn))
	if closeErr := conn.Close(); err == nil {
		err = closeErr
	}
	return sftpShort(err)
}

// sftpShortError is an error of the source with its text cut to what
// sftpDetail shows. The server shapes these texts (a status message can be
// 256 KiB), and they are kept per file in the waiting list, in last_error and
// in log records. What the error is (errors.Is and errors.As) stays.
type sftpShortError struct {
	text string
	err  error
}

func (e *sftpShortError) Error() string { return e.text }
func (e *sftpShortError) Unwrap() error { return e.err }

// sftpShort cuts the text of an error that leaves the source.
func sftpShort(err error) error {
	if err == nil || len(err.Error()) <= sftpDetailLimit {
		return err
	}
	return &sftpShortError{text: sftpDetail(err), err: err}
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

func (s *sftpSource) Check(ctx context.Context) sourceHealth {
	return sftpCheck(ctx, s.target, s.folder)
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
