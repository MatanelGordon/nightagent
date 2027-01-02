// U1 owns this file: writing and removing prompts of an SFTP source.

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
)

// Put writes one prompt, whole or not at all (writeFile). Without replace, a
// name that is taken gives fs.ErrExist. It can be repeated after any error; a
// repeat without replace after errSFTPUncertain can find its own file there.
func (s *sftpSource) Put(ctx context.Context, name string, raw []byte, replace bool) error {
	if _, err := sftpRemotePath(s.folder, name); err != nil {
		return err
	}
	if len(raw) > sftpMaxPromptBytes {
		return wrongInput{fmt.Errorf("%s is larger than %d bytes", name, sftpMaxPromptBytes)}
	}
	return s.writeFile(ctx, sftpWrite{Root: s.folder, Rel: []string{name}, Content: bytes.NewReader(raw), Size: int64(len(raw)), Replace: replace})
}

// Remove deletes one prompt, or the link that has its name. A missing one gives
// errPromptGone, also when an earlier Remove deleted it and the answer was lost.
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
