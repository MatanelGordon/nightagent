// U1 owns this file: writing and removing prompts of an SFTP source.

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"
)

// Put writes one prompt. Without replace, a name that is taken gives fs.ErrExist.
func (s *sftpSource) Put(ctx context.Context, name string, raw []byte, replace bool) error {
	if _, err := sftpRemotePath(s.folder, name); err != nil {
		return err
	}
	if len(raw) > sftpMaxPromptBytes {
		return wrongInput{fmt.Errorf("%s is larger than %d bytes", name, sftpMaxPromptBytes)}
	}
	return s.writeFile(ctx, sftpWrite{Root: s.folder, Rel: []string{name}, Content: bytes.NewReader(raw), Size: int64(len(raw)), Replace: replace})
}

// Remove deletes one prompt. A missing one gives errPromptGone.
func (s *sftpSource) Remove(ctx context.Context, name string) error {
	full, err := sftpRemotePath(s.folder, name)
	if err != nil {
		return err
	}
	return s.withWrite(ctx, func(conn *sftpConn) error {
		err := sftpRemoveFile(conn, full)
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: %s", errPromptGone, name)
		}
		return err
	})
}

// writeFile is a stub that is not atomic: it writes straight to the final
// name, so a lost connection leaves a half-written file there. The real one
// writes a temp file and renames it.
func (s *sftpSource) writeFile(ctx context.Context, job sftpWrite) error {
	if len(job.Rel) == 0 {
		return errors.New("a file to write has no name")
	}
	full, err := sftpBelow(job.Root, job.Rel...)
	if err != nil {
		return err
	}
	folders, name := job.Rel[:len(job.Rel)-1], job.Rel[len(job.Rel)-1]
	return s.withWrite(ctx, func(conn *sftpConn) error {
		if _, err := sftpMakeFolders(conn, job.Root, folders...); err != nil {
			return err
		}
		conn.allow(sftpAnswerBytes)
		info, err := conn.Lstat(full)
		switch {
		case err == nil && !job.Replace:
			return &fs.PathError{Op: "put", Path: name, Err: fs.ErrExist}
		case err == nil && !info.Mode().IsRegular():
			return fmt.Errorf("%s is not a regular file", name)
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return conn.problem(err)
		}
		file, err := conn.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
		if err != nil {
			return conn.problem(err)
		}
		_, err = io.Copy(file, io.NewSectionReader(job.Content, 0, job.Size))
		return conn.problem(errors.Join(err, file.Close()))
	})
}

// sftpSweepTemp is a stub that deletes nothing.
func sftpSweepTemp(_ *sftpConn, _ string, _ time.Time) (removed int, err error) { return 0, nil }

// A prompt of this source has no files folder, so there is none to change.
func (s *sftpSource) PutFile(context.Context, string, string, io.Reader, int64) error {
	return s.noFiles()
}

func (s *sftpSource) RemoveFiles(context.Context, string, string) error { return s.noFiles() }

func (s *sftpSource) MoveFiles(context.Context, string, string) error { return s.noFiles() }

func (s *sftpSource) noFiles() error {
	if s.config.ReadOnly {
		return errSFTPReadOnly
	}
	return wrongInput{errSFTPNoFiles}
}
