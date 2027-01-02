package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

const (
	sftpMaxPromptBytes = s3MaxPromptBytes
	sftpMaxEntries     = 10000
	// sftpListBytes is what a server may send for one listing. It is enough
	// for sftpMaxEntries names of usual length, and it ends a listing that
	// never stops while it is read, before it fills the memory.
	sftpListBytes = 4 << 20
)

var errSFTPReadOnly = errors.New("this SFTP source is read only: NightAgent writes nothing to it")

// errSFTPReadChanged is a prompt that somebody writes to while it is read, or of
// which the server sent only a part. Another read can give its text.
var errSFTPReadChanged = errors.New("it changed while it was read")

// sftpList returns the prompts of a folder: its regular .md files with a name
// that is one path element. A link, a folder and a hidden file are left out.
func sftpList(conn *sftpConn, base string) ([]sourceEntry, error) {
	conn.allow(sftpListBytes)
	infos, err := conn.ReadDirContext(conn.ctx, base)
	if err = conn.problem(err); err != nil {
		if errors.Is(err, errSFTPTooMuch) {
			return nil, fmt.Errorf("the folder cannot be listed: its listing is larger than %d bytes: %w", sftpListBytes, errSFTPTooMuch)
		}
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
// no way to open without following a link, so the name is looked at before and
// after, and the open file itself must be the regular file that was seen
// before: the same size and time.
func sftpRead(conn *sftpConn, base, name string, limit int64) ([]byte, sourceEntry, error) {
	full, err := sftpRemotePath(base, name)
	if err != nil {
		return nil, sourceEntry{}, err
	}
	if err := conn.ctx.Err(); err != nil {
		return nil, sourceEntry{}, conn.problem(err)
	}
	unreadable := func(err error) ([]byte, sourceEntry, error) {
		return nil, sourceEntry{}, fmt.Errorf("%s cannot be read: %w", name, conn.problem(err))
	}
	before, err := conn.Lstat(full)
	if errors.Is(err, os.ErrNotExist) {
		return nil, sourceEntry{}, fmt.Errorf("%w: %s", errPromptGone, name)
	}
	if err != nil {
		return unreadable(err)
	}
	if !before.Mode().IsRegular() {
		return nil, sourceEntry{}, fmt.Errorf("%s is not a regular file", name)
	}
	if before.Size() < 0 || before.Size() > limit {
		return nil, sourceEntry{}, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	conn.allow(limit + sftpAnswerBytes)
	file, err := conn.Open(full)
	if errors.Is(err, os.ErrNotExist) { // It went away after the look above.
		return nil, sourceEntry{}, fmt.Errorf("%w: %s", errPromptGone, name)
	}
	if err != nil {
		return unreadable(err)
	}
	opened, err := file.Stat()
	swapped := err == nil && (!opened.Mode().IsRegular() || sftpVersion(opened) != sftpVersion(before))
	var body []byte
	if err == nil && !swapped {
		// One buffer for the whole prompt and one byte more, which shows a file
		// that has more than its size says. A buffer that grows would ask the
		// server for each small part and wait for every answer.
		body = make([]byte, before.Size()+1)
		var count int
		count, err = io.ReadFull(file, body)
		body = body[:count]
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) { // the usual end
			err = nil
		}
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if swapped {
		return nil, sourceEntry{}, fmt.Errorf("%s cannot be read: %w", name, errSFTPReadChanged)
	}
	if err != nil {
		return unreadable(err)
	}
	if int64(len(body)) > before.Size() {
		return nil, sourceEntry{}, fmt.Errorf("%s is larger than the %d bytes that the server named: %w", name, before.Size(), errSFTPReadChanged)
	}
	if int64(len(body)) < before.Size() { // A part must never stand for the text.
		return nil, sourceEntry{}, fmt.Errorf("the server sent %d of the %d bytes of %s: %w", len(body), before.Size(), name, errSFTPReadChanged)
	}
	after, err := conn.Lstat(full)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return unreadable(err)
	}
	if err != nil || !after.Mode().IsRegular() || sftpVersion(after) != sftpVersion(before) {
		return nil, sourceEntry{}, fmt.Errorf("%s cannot be read: %w", name, errSFTPReadChanged)
	}
	return body, sourceEntry{Name: name, Version: sftpVersion(after), Digest: digest(body), Size: int64(len(body)), Changed: after.ModTime()}, nil
}
