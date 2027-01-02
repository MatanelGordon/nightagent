package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/pkg/sftp"
)

// Writing one file to an SFTP server.
//
// The text goes to a temp file, <root>/.nightagent/tmp/<32 hex digits>, and the
// complete file is then renamed to its final name. So the final name has the
// old file or the whole new one at every moment, whatever ends first: the
// connection, the time of a call, the server or NightAgent. The steps, and what
// is on the server when NightAgent ends after each:
//
//  1. look at the final name, make the folders: nothing new, or empty folders
//  2. create the temp file and write it, 4 MiB in each call of the pool: a part
//     of a temp file, which sftpSweepTemp deletes a day later
//  3. sync it, close it and compare its size: the same
//  4. rename it: the final file
//
// Without posix-rename@openssh.com a file that is replaced must be deleted
// first. Ending there leaves no file under the final name and the complete new
// one in the temp folder, so nothing deletes temp files on such a server.
//
// When a step fails, settle finds out what is true on the server and tidies up.

// sftpPut is one file on its way.
type sftpPut struct {
	sftpWrite
	folders    []string // below Root
	name       string
	full, temp string
	// before runs on the connection of the last step, right before the temp
	// file takes its final name. It may run twice.
	before func(*sftpConn) error

	written int64  // bytes of the finished segments
	again   bool   // this segment was sent before and its connection was lost
	version string // of the complete temp file; a rename keeps it

	// How far the write came. Each is set before its request is sent, so a
	// lost answer counts as done.
	made      bool // the temp file may exist
	sent      bool // the final name may have changed
	replacing bool // the old file may be deleted and the temp file the only copy
	done      bool
}

// writeFile writes one file. On success the whole file has its final name. On
// an error the final name is as it was before, except with errSFTPUncertain, or
// on a server without atomic rename as the error says.
func (s *sftpSource) writeFile(ctx context.Context, job sftpWrite) error {
	return s.writeAfter(ctx, job, nil)
}

// writeAfter is writeFile with one more step right before the final rename.
func (s *sftpSource) writeAfter(ctx context.Context, job sftpWrite, before func(*sftpConn) error) error {
	put, err := newSFTPPut(job)
	if err != nil {
		return err
	}
	put.before = before
	for !put.done {
		lost, settled := false, false
		err := s.withWrite(ctx, func(conn *sftpConn) error {
			err := put.segment(conn)
			if err == nil {
				return nil
			}
			if !conn.stillAnswers() {
				lost = true
				return err
			}
			var result error
			if result, settled = put.settle(conn, err, true); settled {
				return result
			}
			return err
		})
		switch {
		case settled:
			return sftpShort(err)
		case err == nil:
			continue
		case lost && !put.sent && !put.again && ctx.Err() == nil && !errors.Is(err, errSFTPLate) && !errors.Is(err, errSFTPTooMuch):
			// The final name was not touched, so the segment can be sent again. An
			// idle connection that the server closed long ago ends here too.
			put.again = true
			continue
		}
		return sftpShort(s.settleLater(ctx, put, err, !lost))
	}
	return nil
}

// newSFTPPut checks everything that can be checked before the server is asked.
func newSFTPPut(job sftpWrite) (*sftpPut, error) {
	if len(job.Rel) == 0 {
		return nil, errors.New("a file to write has no name")
	}
	if job.Size < 0 || job.Size > sftpMaxOutputBytes {
		return nil, wrongInput{fmt.Errorf("a file to write must not be larger than %d bytes", sftpMaxOutputBytes)}
	}
	full, err := sftpBelow(job.Root, job.Rel...)
	if err != nil {
		return nil, err
	}
	random := make([]byte, 16)
	if _, err = rand.Read(random); err != nil {
		return nil, fmt.Errorf("no name for a temporary file: %w", err)
	}
	temp, err := sftpBelow(job.Root, sftpOwnFolder, sftpTempFolder, hex.EncodeToString(random))
	if err != nil {
		return nil, err
	}
	last := len(job.Rel) - 1
	return &sftpPut{sftpWrite: job, folders: job.Rel[:last], name: job.Rel[last], full: full, temp: temp}, nil
}

// segment writes the next part of the file and, after the last one, gives the
// file its final name. It is one call of the pool, so it has the time of one.
func (p *sftpPut) segment(conn *sftpConn) error {
	if p.written == 0 {
		if err := p.look(conn); err != nil {
			return err
		}
	}
	// The folders are looked at in every call: a link there would lead away.
	if _, err := sftpMakeFolders(conn, p.Root, sftpOwnFolder, sftpTempFolder); err != nil {
		return err
	}
	conn.allow(sftpAnswerBytes)
	file, err := p.open(conn)
	if err != nil {
		return err
	}
	size := min(p.Size-p.written, sftpSegmentBytes)
	last := p.written+size == p.Size
	count, err := file.ReadFromWithConcurrency(io.NewSectionReader(p.Content, p.written, size), sftpWriteAtOnce)
	if err == nil && count != size {
		err = errors.New("the file became shorter while it was sent")
	}
	if err == nil && last {
		err = sftpSync(conn, file)
	}
	// Some servers say only now that the disk is full.
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("%s cannot be written: %w", p.name, conn.problem(err))
	}
	if last {
		return p.commit(conn)
	}
	p.written, p.again = p.written+size, false
	return nil
}

// look makes the folders of the final name and refuses a name that cannot be
// used, before the text is sent.
func (p *sftpPut) look(conn *sftpConn) error {
	if _, err := sftpMakeFolders(conn, p.Root, p.folders...); err != nil {
		return err
	}
	conn.allow(sftpAnswerBytes)
	info, err := conn.Lstat(p.full)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return conn.problem(err)
	case !p.Replace:
		return &fs.PathError{Op: "put", Path: p.name, Err: fs.ErrExist}
	case info.IsDir():
		return fmt.Errorf("%s is a folder", p.name)
	}
	return nil // a link is replaced itself and never followed
}

// open opens the temp file at the place where this segment starts. Only the
// first segment creates it, and only if nothing has its name. After a lost
// connection the server may still be writing what it got of this segment: those
// are the same bytes at the same places.
func (p *sftpPut) open(conn *sftpConn) (*sftp.File, error) {
	if p.written == 0 {
		if p.again {
			if err := sftpRemoveFile(conn, p.temp); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
		p.made = true
		file, err := conn.OpenFile(p.temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			// A server that still answers refused it: what has the name, if
			// anything, is not ours and is not removed.
			p.made = !conn.stillAnswers()
			return nil, fmt.Errorf("a temporary file cannot be made: %w", conn.problem(err))
		}
		// Before the text, so that nobody else can read it meanwhile.
		if err = sftpSetMode(conn, file, p.name); err != nil {
			return nil, errors.Join(err, conn.problem(file.Close()))
		}
		return file, nil
	}
	info, err := conn.Lstat(p.temp)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, conn.problem(err)
	}
	most := p.written
	if p.again {
		most = min(p.Size, p.written+sftpSegmentBytes) // a part of this segment arrived
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() < p.written || info.Size() > most {
		return nil, errSFTPShortWrite
	}
	file, err := conn.OpenFile(p.temp, os.O_WRONLY)
	if err != nil {
		return nil, conn.problem(err)
	}
	if _, err = file.Seek(p.written, io.SeekStart); err != nil {
		return nil, errors.Join(conn.problem(err), conn.problem(file.Close()))
	}
	return file, nil
}

// sftpSync asks the server to put the file on its disk, if it offers that.
func sftpSync(conn *sftpConn, file *sftp.File) error {
	if version, ok := conn.HasExtension("fsync@openssh.com"); !ok || version != "1" {
		return nil
	}
	if err := file.Sync(); err != nil && !sftpUnsupported(err) {
		return err
	}
	return nil
}

func sftpUnsupported(err error) bool {
	var status *sftp.StatusError
	return errors.As(err, &status) && status.FxCode() == sftp.ErrSSHFxOpUnsupported
}

// commit gives the complete temp file its final name. Its size is asked for by
// name and after it was closed, so what is renamed is what was written.
func (p *sftpPut) commit(conn *sftpConn) error {
	// The first look at these folders may be minutes ago.
	if _, err := sftpMakeFolders(conn, p.Root, p.folders...); err != nil {
		return err
	}
	conn.allow(sftpAnswerBytes)
	info, err := conn.Lstat(p.temp)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return conn.problem(err)
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() != p.Size {
		return errSFTPShortWrite
	}
	p.version = sftpVersion(info)
	if p.before != nil {
		if err = p.before(conn); err != nil {
			return err
		}
	}
	switch {
	case !p.Replace:
		p.sent = true
		err = sftpMoveNew(conn, p.temp, p.full)
	case conn.renamesAtomically():
		p.sent = true
		err = conn.problem(conn.PosixRename(p.temp, p.full))
	default:
		err = p.replaceInSteps(conn)
	}
	if err != nil {
		return fmt.Errorf("%s cannot be moved to its name: %w", p.name, err)
	}
	p.done = true
	return nil
}

// replaceInSteps is for a server whose rename replaces nothing: the old file is
// deleted, and for a moment there is none.
func (p *sftpPut) replaceInSteps(conn *sftpConn) error {
	info, err := conn.Lstat(p.full)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return conn.problem(err)
	}
	p.sent = true
	if err == nil {
		if info.IsDir() {
			return errors.New("it is a folder")
		}
		p.replacing = true
		if err = sftpRemoveFile(conn, p.full); err != nil && !errors.Is(err, fs.ErrNotExist) {
			// Only when the same old file is still there, nothing was done and the
			// temp file is not needed.
			if now, lookErr := conn.Lstat(p.full); lookErr == nil && now.Mode() == info.Mode() && sftpVersion(now) == sftpVersion(info) {
				p.sent, p.replacing = false, false
			}
			return err
		}
	}
	return sftpMoveNew(conn, p.temp, p.full)
}

// stillAnswers says whether the connection can be used after an error. One that
// cannot is closed, and it is waited for until the pool can see that.
func (c *sftpConn) stillAnswers() bool {
	if c.ctx.Err() == nil && !c.Dead() {
		c.allow(sftpAnswerBytes)
		if _, err := c.RealPath("."); err == nil {
			return true
		}
	}
	_ = c.transport.Close() // it is lost already, or about to be
	select {
	case <-c.gone:
	case <-c.ctx.Done():
	}
	return false
}
