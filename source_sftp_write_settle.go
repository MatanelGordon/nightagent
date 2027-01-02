package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
)

// settle ends a write that failed with cause: it finds out whether the file has
// its final name all the same, and removes the temp file. settled is false when
// the server did not say enough; then the result means nothing.
//
// answered says that the server itself refused the step, on a connection that
// still works, so nothing of this write is on its way any more. After a lost
// connection that is not so: the server may still do the rename that it got
// before. What decides is the removal of the temp file. Once that worked, the
// rename has nothing left to move and can never happen. If the temp file is
// gone already, the rename took it: no other program knows its random name, and
// a sweep takes only files that are a day old. That counts for a refusal too: a
// server whose disk is behind a network can do a rename, lose the answer, try
// again and then say "no such file".
func (p *sftpPut) settle(conn *sftpConn, cause error, answered bool) (result error, settled bool) {
	if !p.made {
		return cause, true
	}
	// This can be another connection, some time later. A link in the place of the
	// temp folder would lead the removal away. A missing folder holds no temp file.
	if err := sftpCheckFolders(conn, p.Root, sftpOwnFolder, sftpTempFolder); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	if p.replacing {
		return p.settleReplacing(conn, cause, answered)
	}
	err := sftpRemoveFile(conn, p.temp)
	gone := errors.Is(err, fs.ErrNotExist)
	if err != nil && !gone {
		return nil, false
	}
	if !p.sent || !gone && (answered || p.Replace) {
		return cause, true
	}
	// A server may do a rename that never replaces as a second name and then
	// the removal of the first (OpenSSH does), so the final name can be there
	// although the temp file was too.
	there, err := p.arrived(conn)
	switch {
	case err != nil:
		return nil, false
	case gone && there:
		return nil, true
	case gone:
		return sftpUncertain(cause), true // it was renamed, and then replaced or removed by another
	case !there:
		return cause, true
	case p.Size > sftpSegmentBytes:
		// Both names were there, and another program can have taken the final one
		// in the same second with a file of the same size. The text is too long
		// to compare.
		return sftpUncertain(cause), true
	}
	return nil, true
}

// settleReplacing is settle once the old file may be deleted: the temp file may
// be the only copy, so it goes only when the final name certainly has its text.
// Something else there, such as a folder that another program made meanwhile, is
// no reason to delete it.
func (p *sftpPut) settleReplacing(conn *sftpConn, cause error, answered bool) (result error, settled bool) {
	conn.allow(sftpAnswerBytes)
	_, err := conn.Lstat(p.temp)
	gone := errors.Is(err, fs.ErrNotExist)
	if err != nil && !gone {
		return nil, false
	}
	if !gone && !answered {
		return p.keep(conn, cause), true
	}
	there, err := p.arrived(conn)
	switch {
	case err != nil:
		return nil, false
	case gone && there:
		return nil, true
	case gone:
		return sftpUncertain(cause), true
	case !there || p.Size > sftpSegmentBytes:
		return p.keep(conn, cause), true
	}
	return nil, sftpRemoveFile(conn, p.temp) == nil
}

// keep leaves the temp file as the only copy, under a name that sftpSweepTemp
// never takes, also when the server learns to rename atomically one day. If the
// new name cannot be given, the file stays under the old one.
func (p *sftpPut) keep(conn *sftpConn, cause error) error {
	if kept := p.temp + sftpKeptEnd; sftpMoveNew(conn, p.temp, kept) == nil {
		p.temp = kept
	}
	return p.keeps(cause)
}

// arrived says whether the final name has the file of this write: a rename
// keeps the size and the time. Another file can have both as well, so the text
// is compared too, unless it is longer than one segment.
func (p *sftpPut) arrived(conn *sftpConn) (bool, error) {
	conn.allow(sftpAnswerBytes)
	info, err := conn.Lstat(p.full)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, conn.problem(err)
	}
	if !info.Mode().IsRegular() || sftpVersion(info) != p.version {
		return false, nil
	}
	if p.Size > sftpSegmentBytes {
		return true, nil
	}
	return p.holdsText(conn)
}

// holdsText says whether the final name has the text of this write, which is at
// most one segment long.
func (p *sftpPut) holdsText(conn *sftpConn) (bool, error) {
	want, err := io.ReadAll(io.NewSectionReader(p.Content, 0, p.Size))
	if err != nil {
		return false, err
	}
	conn.allow(p.Size + sftpAnswerBytes)
	file, err := conn.Open(p.full)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // taken since the look
	}
	if err != nil {
		return false, conn.problem(err)
	}
	got, err := io.ReadAll(io.LimitReader(file, p.Size+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return false, conn.problem(err)
	}
	return bytes.Equal(got, want), nil
}

// settleLater settles a write on another connection. It has time of its own,
// because the time of the call may be over. Without an answer the write ends
// with what is known.
func (s *sftpSource) settleLater(ctx context.Context, put *sftpPut, cause error, answered bool) error {
	if !put.made {
		return cause
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sftpSettleTime)
	defer cancel()
	var result error
	settled := false
	err := s.withWrite(ctx, func(conn *sftpConn) error {
		if result, settled = put.settle(conn, cause, answered); !settled {
			return errors.New("the server did not say what became of the file")
		}
		return nil
	})
	switch {
	case err == nil && settled:
		return result
	case put.replacing:
		return put.keeps(cause)
	case put.sent:
		return sftpUncertain(cause)
	}
	// The final name is as it was. The reason why the temp file could not be
	// removed is most often the cause itself, so only the file is named.
	return fmt.Errorf("%w; the temporary file %s may be left", cause, put.tempName())
}

func sftpUncertain(cause error) error { return fmt.Errorf("%w: %w", errSFTPUncertain, cause) }

// keeps is the error of a replacement that stopped between its two steps. The
// name comes first, since a long text is cut.
func (p *sftpPut) keeps(cause error) error {
	return fmt.Errorf("the server cannot replace a file in one step: the old %s may be gone, and the new one is complete in %s: %w", sftpCut(p.name, 80), p.tempName(), cause)
}

func (p *sftpPut) tempName() string {
	return sftpOwnFolder + "/" + sftpTempFolder + "/" + path.Base(p.temp)
}

// sftpCut shortens a name inside a sentence.
func sftpCut(name string, most int) string {
	if runes := []rune(name); len(runes) > most {
		return string(runes[:most]) + "…"
	}
	return name
}
