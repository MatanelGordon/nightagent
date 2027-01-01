package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
)

const (
	sftpMaxPromptBytes = s3MaxPromptBytes
	sftpMaxEntries     = 10000
)

var errSFTPReadOnly = errors.New("this source is read only: nothing is written to it")

// sftpList returns the prompts of a folder: its regular .md files with a name
// that is one path element. A link, a folder and a hidden file are left out.
func sftpList(ctx context.Context, conn *sftpConn, base string) ([]sourceEntry, error) {
	infos, err := conn.ReadDirContext(ctx, base)
	if err != nil {
		return nil, fmt.Errorf("the folder cannot be listed: %w", err)
	}
	if len(infos) > sftpMaxEntries {
		return nil, fmt.Errorf("the folder has more than %d entries", sftpMaxEntries)
	}
	entries := make([]sourceEntry, 0, len(infos))
	for _, info := range infos {
		name := info.Name()
		if sftpName(name) != nil || !strings.HasSuffix(name, ".md") || !info.Mode().IsRegular() {
			continue
		}
		entries = append(entries, sourceEntry{Name: name, Version: sftpVersion(info), Size: info.Size(), Changed: info.ModTime()})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, nil
}

func sftpVersion(info os.FileInfo) string {
	return fmt.Sprintf("%d-%d", info.Size(), info.ModTime().UnixNano())
}

// sftpRead reads one prompt of at most limit bytes. The name must be a regular
// file directly in the folder: a link is refused and never followed. SFTP has
// no way to open without following a link, so the file is looked at before and
// after it is opened.
func sftpRead(ctx context.Context, conn *sftpConn, base, name string, limit int64) ([]byte, sourceEntry, error) {
	full, err := sftpRemotePath(base, name)
	if err != nil {
		return nil, sourceEntry{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, sourceEntry{}, err
	}
	before, err := conn.Lstat(full)
	if errors.Is(err, os.ErrNotExist) {
		return nil, sourceEntry{}, fmt.Errorf("%w: %s", errPromptGone, name)
	}
	if err != nil {
		return nil, sourceEntry{}, fmt.Errorf("%s cannot be read: %w", name, err)
	}
	if !before.Mode().IsRegular() {
		return nil, sourceEntry{}, fmt.Errorf("%s is not a regular file", name)
	}
	if before.Size() > limit {
		return nil, sourceEntry{}, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	file, err := conn.Open(full)
	if err != nil {
		return nil, sourceEntry{}, fmt.Errorf("%s cannot be read: %w", name, err)
	}
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, sourceEntry{}, fmt.Errorf("%s cannot be read: %w", name, err)
	}
	if int64(len(body)) > limit {
		return nil, sourceEntry{}, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	after, err := conn.Lstat(full)
	if err != nil || !after.Mode().IsRegular() {
		return nil, sourceEntry{}, fmt.Errorf("%s changed while it was read", name)
	}
	return body, sourceEntry{Name: name, Version: sftpVersion(after), Digest: digest(body), Size: int64(len(body)), Changed: after.ModTime()}, nil
}

// sftpWriteFile writes one file into a folder: first under a temporary name,
// then renamed, so that a reader never sees half a file. A read-only source
// writes nothing.
func sftpWriteFile(ctx context.Context, conn *sftpConn, readOnly bool, dir, name string, from io.Reader) error {
	if readOnly {
		return errSFTPReadOnly
	}
	full, err := sftpRemotePath(dir, name)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if existing, err := conn.Lstat(full); err == nil && !existing.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", name)
	}
	mark, err := randomSourceID()
	if err != nil {
		return err
	}
	temporary := path.Join(path.Clean(dir), ".tmp-"+mark)
	file, err := conn.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return fmt.Errorf("%s cannot be written: %w", name, err)
	}
	_, err = io.Copy(file, from)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = sftpReplace(conn, temporary, full)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("%s cannot be written: %w", name, err), sftpForget(conn, temporary))
	}
	return nil
}

// sftpReplace renames in one step where the server can, and removes the old
// file first where it cannot.
func sftpReplace(conn *sftpConn, from, to string) error {
	if err := conn.PosixRename(from, to); err == nil {
		return nil
	}
	if err := sftpForget(conn, to); err != nil {
		return err
	}
	return conn.Rename(from, to)
}

func sftpForget(conn *sftpConn, name string) error {
	if err := conn.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
