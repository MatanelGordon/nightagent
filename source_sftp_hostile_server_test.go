package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// sftpHostileFiles makes folders of the test server hostile:
//
//	/many   a listing of 20 000 names
//	/names  names that try to leave the folder, a hidden one, one with a control character
//	/loop   a.md and b.md, two links that point at each other
//	/lie    small.md says 10 bytes and never ends, large.md says more than a
//	        prompt may have, grows.md has another size once it is open
//	/drip   a.md comes one byte a second
//	/cut    a.md: the server closes the connection in the middle of it
//	/nofstat a.md: the server does not answer the question about an open file
//
// It counts what reached it, so that a test can say what was never asked.
type sftpHostileFiles struct {
	list    sftp.FileLister
	get     sftp.FileReader
	server  *sftpTestServer
	release chan struct{}
	Asked   syncatomic.Int64 // questions that reached the server
	Opened  syncatomic.Int64 // files that were opened
	Sent    syncatomic.Int64 // bytes of files that were handed out
}

const sftpHostileManyNames = 20000

type sftpHostileInfo struct {
	name string
	size int64
	mode os.FileMode
}

func (i sftpHostileInfo) Name() string       { return i.name }
func (i sftpHostileInfo) Size() int64        { return i.size }
func (i sftpHostileInfo) Mode() os.FileMode  { return i.mode }
func (i sftpHostileInfo) ModTime() time.Time { return time.Unix(1, 0) }
func (i sftpHostileInfo) IsDir() bool        { return i.mode.IsDir() }
func (i sftpHostileInfo) Sys() any           { return nil }

// sftpHostileInfos is a listing that ends.
type sftpHostileInfos []os.FileInfo

func (l sftpHostileInfos) ListAt(to []os.FileInfo, at int64) (int, error) {
	if at >= int64(len(l)) {
		return 0, io.EOF
	}
	count := copy(to, l[at:])
	if at+int64(count) >= int64(len(l)) {
		return count, io.EOF
	}
	return count, nil
}

// sftpHostileMany is a listing of that many names, made while it is sent.
type sftpHostileMany int64

func (m sftpHostileMany) ListAt(to []os.FileInfo, at int64) (int, error) {
	count := 0
	for ; count < len(to) && at+int64(count) < int64(m); count++ {
		to[count] = sftpHostileInfo{name: fmt.Sprintf("p%05d.md", at+int64(count)), size: 1, mode: 0644}
	}
	if at+int64(count) >= int64(m) {
		return count, io.EOF
	}
	return count, nil
}

// sftpHostileNames are the names of /names. Only good.md is a prompt.
var sftpHostileNames = []string{"../x.md", "a/b.md", ".hidden.md", "a\x01b.md", "..", "good.md"}

// info is what the server says about a name; opened is the question about an
// open file, which grows.md answers with another size.
func (h *sftpHostileFiles) info(name string, opened bool) (os.FileInfo, bool, error) {
	file := func(size int64) (os.FileInfo, bool, error) {
		return sftpHostileInfo{name: name[strings.LastIndex(name, "/")+1:], size: size, mode: 0644}, true, nil
	}
	switch name {
	case "/many", "/names", "/loop", "/lie", "/drip", "/cut", "/nofstat":
		return sftpHostileInfo{name: name[1:], mode: os.ModeDir | 0755}, true, nil
	case "/names/good.md":
		return file(4)
	case "/nofstat/a.md":
		if opened {
			return nil, true, sftp.ErrSSHFxOpUnsupported
		}
		return file(4)
	case "/lie/small.md", "/drip/a.md":
		return file(10)
	case "/lie/large.md":
		return file(sftpMaxPromptBytes + 1)
	case "/lie/grows.md":
		if opened {
			return file(6)
		}
		return file(5)
	case "/cut/a.md":
		return file(1 << 20)
	case "/loop/a.md", "/loop/b.md":
		if opened {
			return nil, true, errors.New("too many symbolic links")
		}
		return sftpHostileInfo{name: name[len("/loop/"):], size: 4, mode: os.ModeSymlink | 0777}, true, nil
	}
	return nil, false, nil
}

func (h *sftpHostileFiles) Filelist(request *sftp.Request) (sftp.ListerAt, error) {
	h.Asked.Add(1)
	if request.Method == "List" {
		switch request.Filepath {
		case "/many":
			return sftpHostileMany(sftpHostileManyNames), nil
		case "/names":
			var infos sftpHostileInfos
			for _, name := range sftpHostileNames {
				infos = append(infos, sftpHostileInfo{name: name, size: 4, mode: 0644})
			}
			return infos, nil
		case "/loop":
			return sftpHostileInfos{
				sftpHostileInfo{name: "a.md", size: 4, mode: os.ModeSymlink | 0777},
				sftpHostileInfo{name: "b.md", size: 4, mode: os.ModeSymlink | 0777},
			}, nil
		}
	}
	if request.Method == "Stat" {
		if info, ok, err := h.info(request.Filepath, true); ok {
			return sftpHostileInfos{info}, err
		}
	}
	return h.list.Filelist(request)
}

func (h *sftpHostileFiles) Lstat(request *sftp.Request) (sftp.ListerAt, error) {
	h.Asked.Add(1)
	if info, ok, err := h.info(request.Filepath, false); ok {
		return sftpHostileInfos{info}, err
	}
	return h.list.(sftp.LstatFileLister).Lstat(request)
}

func (h *sftpHostileFiles) Fileread(request *sftp.Request) (io.ReaderAt, error) {
	h.Asked.Add(1)
	h.Opened.Add(1)
	switch request.Filepath {
	case "/names/good.md", "/nofstat/a.md":
		return strings.NewReader("good"), nil
	case "/lie/small.md":
		return sftpHostileBody{files: h}, nil
	case "/lie/large.md", "/lie/grows.md":
		return strings.NewReader("small"), nil
	case "/drip/a.md":
		return sftpHostileBody{files: h, wait: time.Second}, nil
	case "/cut/a.md":
		return sftpHostileBody{files: h, cutAt: 64 << 10, cut: new(sync.Once)}, nil
	case "/loop/a.md", "/loop/b.md":
		return nil, errors.New("too many symbolic links")
	}
	return h.get.Fileread(request)
}

// sftpHostileBody is a file that never ends. With wait it gives one byte and
// takes that long for it; with cutAt the server closes every connection when
// the reading reaches that place.
type sftpHostileBody struct {
	files *sftpHostileFiles
	wait  time.Duration
	cutAt int64
	cut   *sync.Once
}

func (b sftpHostileBody) ReadAt(to []byte, at int64) (int, error) {
	if b.wait > 0 {
		timer := time.NewTimer(b.wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-b.files.release:
			return 0, io.EOF
		}
		to = to[:1]
	}
	if b.cutAt > 0 && at >= b.cutAt {
		// A client asks for several parts at once. Only the first one cuts: a late
		// one would close the connection that the next call has made by then.
		b.cut.Do(b.files.server.Drop)
		return 0, io.ErrUnexpectedEOF
	}
	for i := range to {
		to[i] = 'x'
	}
	b.files.Sent.Add(int64(len(to)))
	return len(to), nil
}

// startSFTPHostileFiles is the test server with the hostile folders.
func startSFTPHostileFiles(t *testing.T) (*sftpTestServer, string, *sftpHostileFiles) {
	t.Helper()
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	files := &sftpHostileFiles{list: server.handlers.FileList, get: server.handlers.FileGet, server: server, release: make(chan struct{})}
	server.handlers.FileList, server.handlers.FileGet = files, files
	t.Cleanup(func() { close(files.release) }) // before the server waits for its handlers
	return server, sftpTestKeyFile(t, private), files
}

// sftpTestLeft closes the sources, which keep their connections until then,
// and waits until the server has no connection left.
func sftpTestLeft(t *testing.T, server *sftpTestServer, sources ...*sftpSource) {
	t.Helper()
	for _, src := range sources {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := src.Close(ctx)
		cancel()
		if err != nil {
			t.Fatalf("closing the source: %v", err)
		}
	}
	sftpTestClosed(t, server)
}

// sftpTestHeld runs one operation that a hostile server must not get through
// and holds it to what every such case keeps: it fails, it ends within the
// time limit of the source and two seconds, the text of its error is short,
// and the server has no connection left once the source is closed.
func sftpTestHeld(t *testing.T, server *sftpTestServer, src *sftpSource, what string, do func() error) error {
	t.Helper()
	started := time.Now()
	err := do()
	took := time.Since(started)
	if err == nil {
		t.Fatalf("%s worked", what)
	}
	if limit := src.target.Timeout + 2*time.Second; took > limit {
		t.Fatalf("%s took %s, the limit is %s: %v", what, took, limit, err)
	}
	sftpTestShort(t, what, err.Error())
	sftpTestLeft(t, server, src)
	return err
}

// sftpTestShort fails when a text that leaves the source is longer than
// sftpDetail makes it.
func sftpTestShort(t *testing.T, what, text string) {
	t.Helper()
	if size := len(text); size > sftpDetailLimit+len("…") {
		t.Fatalf("the text of %s is %d bytes long", what, size)
	}
}

// sftpTestLate says whether an error is the end of the time limit.
func sftpTestLate(err error) bool {
	return errors.Is(err, errSFTPLate) || errors.Is(err, context.DeadlineExceeded)
}
