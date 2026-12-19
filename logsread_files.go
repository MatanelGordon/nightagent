package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	atomics "sync/atomic"
	"syscall"
)

// The files of the reader: opened without following a link and only when they
// are regular files, read line by line with the offset of each line, and
// searched by bisection when their lines are in order.

const (
	logReadChunk     = 64 << 10 // read at once, and the window below which a bisection reads on
	logReadHead      = 256      // bytes of a line that a bisection looks at
	logReadMaxRecord = 1 << 20  // a line of NightAgent's own log above this is damaged
	logReadMaxLine   = 32 << 20 // a session line above this is damaged: execute's scanner stops there
)

// logReadBytes counts every byte the reader reads from the disk. The tests of
// Follow use it.
var logReadBytes atomics.Int64

// logReadGone is a 404: the file of a row has gone, is no regular file, or no
// line begins where a ref says.
type logReadGone string

func (e logReadGone) Error() string        { return string(e) }
func (e logReadGone) Is(target error) bool { return target == errLogGone }

// logReadFile is a file opened for reading, with its size and time when it was opened.
type logReadFile struct {
	*os.File
	info os.FileInfo
}

// logReadOpen opens a file without following a link, and only a regular file.
// O_NONBLOCK keeps a pipe in place of the file from blocking the open.
func logReadOpen(path string) (*logReadFile, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, logReadGone("the file of this row is a link, which is not read")
		}
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = logReadGone("the file of this row is not a regular file")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return &logReadFile{File: f, info: info}, nil
}

// logReadMissing reports whether an error of logReadOpen means that the file
// is not there to read: gone, a link or not a regular file.
func logReadMissing(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, errLogGone)
}

// ReadAt counts what it reads.
func (f *logReadFile) ReadAt(p []byte, at int64) (int, error) {
	n, err := f.File.ReadAt(p, at)
	logReadBytes.Add(int64(n))
	return n, err
}

// size is the size of the file when it was opened. A file that grows is read
// up to there, and the rest the next time.
func (f *logReadFile) size() int64 { return f.info.Size() }

// logReadLines reads the whole lines of a part of a file. A line that is longer
// than max is skipped and reported as long.
type logReadLines struct {
	r       *bufio.Reader
	offset  int64 // of the next line
	max     int
	buf     []byte
	partial int // bytes of a last line without its newline
}

func logReadLinesOf(f io.ReaderAt, start, end int64, max int) *logReadLines {
	return &logReadLines{r: bufio.NewReaderSize(io.NewSectionReader(f, start, end-start), logReadChunk), offset: start, max: max}
}

// next gives the next whole line without its newline and its offset. The
// line is valid until the next call. long says that it was longer than max;
// the line is then only its first max bytes. io.EOF comes at the end, also
// after half a line.
func (l *logReadLines) next() (line []byte, at int64, long bool, err error) {
	l.buf = l.buf[:0]
	at = l.offset
	size := 0
	for {
		chunk, err := l.r.ReadSlice('\n')
		size += len(chunk)
		if room := l.max + 1 - len(l.buf); room > 0 {
			l.buf = append(l.buf, chunk[:min(len(chunk), room)]...)
		}
		switch {
		case err == nil:
			l.offset += int64(size)
			if size > l.max+1 {
				return l.buf[:l.max], at, true, nil
			}
			return l.buf[:len(l.buf)-1], at, false, nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF):
			l.partial = size
			return nil, at, false, io.EOF
		default:
			return nil, at, false, err
		}
	}
}

// peek is the start of the next line, at most n bytes, without reading it.
// It is nil when nothing follows yet.
func (l *logReadLines) peek(n int) []byte {
	head, _ := l.r.Peek(n)
	if len(head) == 0 {
		return nil
	}
	return head
}

// logReadLineStart is the offset of the first line that begins at or after at and
// before end, or -1 if none does, and the head of that line.
func logReadLineStart(f io.ReaderAt, at, end int64) (int64, []byte, error) {
	if at > 0 {
		next, err := logReadNewline(f, at-1, end)
		if err != nil || next < 0 {
			return -1, nil, err
		}
		at = next + 1
	}
	if at >= end {
		return -1, nil, nil
	}
	head := make([]byte, min(int64(logReadHead), end-at))
	n, err := f.ReadAt(head, at)
	if err != nil && !errors.Is(err, io.EOF) {
		return -1, nil, err
	}
	return at, head[:n], nil
}

// logReadNewline is the offset of the first newline at or after at and before
// end, or -1.
func logReadNewline(f io.ReaderAt, at, end int64) (int64, error) {
	chunk := make([]byte, 4096)
	for at < end {
		n, err := f.ReadAt(chunk[:min(int64(len(chunk)), end-at)], at)
		if i := bytes.IndexByte(chunk[:n], '\n'); i >= 0 {
			return at + int64(i), nil
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return -1, err
		}
		if n == 0 {
			return -1, nil
		}
		at += int64(n)
	}
	return -1, nil
}

// logReadSeek finds where to start reading a file whose lines are in order:
// a line start at or before the first line for which before is false. before
// sees the head of a line. Whoever reads from there still checks each line.
func logReadSeek(f io.ReaderAt, size int64, before func(head []byte) bool) (int64, error) {
	lo, hi := int64(0), size
	for hi-lo > logReadChunk {
		start, head, err := logReadLineStart(f, lo+(hi-lo)/2, hi)
		if err != nil {
			return 0, err
		}
		if start < 0 {
			break // one long line: read it from lo
		}
		if before(head) {
			lo = start
		} else {
			hi = start
		}
	}
	return lo, nil
}

// logReadLastLine is the offset of the last whole line of a file, or -1 when
// it has none.
func logReadLastLine(f io.ReaderAt, size int64) (int64, error) {
	end, err := wholeLines(f, size)
	if err != nil || end == 0 {
		return -1, err
	}
	chunk := make([]byte, 4096)
	for at := end - 1; at > 0; {
		n := min(int64(len(chunk)), at)
		if _, err := f.ReadAt(chunk[:n], at-n); err != nil && !errors.Is(err, io.EOF) {
			return -1, err
		}
		if i := bytes.LastIndexByte(chunk[:n], '\n'); i >= 0 {
			return at - n + int64(i) + 1, nil
		}
		at -= n
	}
	return 0, nil
}
