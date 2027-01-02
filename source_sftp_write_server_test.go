package main

import (
	"errors"
	"io"
	"maps"
	"os"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// sftpWriteHooks is the in-memory server with a place to step in before and
// after everything that a write asks for. op is the request: Lstat, Mkdir,
// Open, Setstat, Write, Rename, PosixRename, Remove, Rmdir or List.
type sftpWriteHooks struct {
	list sftp.FileLister
	get  sftp.FileReader
	put  sftp.FileWriter
	cmd  sftp.FileCmder

	mu     sync.Mutex
	before func(op, name string) error // an error is the answer, and nothing is done
	after  func(op, name string) error // the same, after it was done
	lie    func(op, name string, info os.FileInfo) os.FileInfo
	asked  map[string]int
	led    map[string]string // folders that swap replaced, and where the links lead
}

// behind is where a name below a swapped folder leads. The server of the tests
// follows no link in the middle of a name when it looks at a file or deletes
// one, and a real one does.
func (h *sftpWriteHooks) behind(name string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for folder, target := range h.led {
		if rest, below := strings.CutPrefix(name, folder+"/"); below {
			return target + "/" + rest
		}
	}
	return name
}

// sftpWriteInfo is a file with another size or time than it has.
type sftpWriteInfo struct {
	os.FileInfo
	size    int64
	changed time.Time
}

func (i sftpWriteInfo) Size() int64        { return i.size }
func (i sftpWriteInfo) ModTime() time.Time { return i.changed }

func (h *sftpWriteHooks) set(before, after func(op, name string) error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.before, h.after = before, after
}

func (h *sftpWriteHooks) lies(lie func(op, name string, info os.FileInfo) os.FileInfo) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lie = lie
}

func (h *sftpWriteHooks) count(op string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.asked[op]
}

func (h *sftpWriteHooks) counts() map[string]int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return maps.Clone(h.asked)
}

// around does one operation between the two hooks, which run without the lock.
func (h *sftpWriteHooks) around(op, name string, do func() error) error {
	h.mu.Lock()
	h.asked[op]++
	before, after := h.before, h.after
	h.mu.Unlock()
	if before != nil {
		if err := before(op, name); err != nil {
			return err
		}
	}
	err := do()
	if after != nil {
		if afterErr := after(op, name); afterErr != nil {
			err = afterErr
		}
	}
	return err
}

func (h *sftpWriteHooks) told(op, folder string, lister sftp.ListerAt) (sftp.ListerAt, error) {
	h.mu.Lock()
	lie := h.lie
	h.mu.Unlock()
	if lie == nil {
		return lister, nil
	}
	infos := make([]os.FileInfo, 20000)
	count, err := lister.ListAt(infos, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	told := make(sftpHostileInfos, 0, count)
	for _, info := range infos[:count] {
		name := folder
		if op == "List" {
			name = path.Join(folder, info.Name())
		}
		told = append(told, lie(op, name, info))
	}
	return told, nil
}

func (h *sftpWriteHooks) Filelist(request *sftp.Request) (lister sftp.ListerAt, err error) {
	err = h.around(request.Method, request.Filepath, func() (err error) {
		if lister, err = h.list.Filelist(request); err == nil {
			lister, err = h.told(request.Method, request.Filepath, lister)
		}
		return err
	})
	return lister, err
}

func (h *sftpWriteHooks) Lstat(request *sftp.Request) (lister sftp.ListerAt, err error) {
	err = h.around("Lstat", request.Filepath, func() (err error) {
		name := request.Filepath
		request.Filepath = h.behind(name)
		defer func() { request.Filepath = name }()
		if lister, err = h.list.(sftp.LstatFileLister).Lstat(request); err == nil {
			lister, err = h.told("Lstat", request.Filepath, lister)
		}
		return err
	})
	return lister, err
}

func (h *sftpWriteHooks) Filewrite(request *sftp.Request) (writer io.WriterAt, err error) {
	err = h.around("Open", request.Filepath, func() (err error) {
		writer, err = h.put.Filewrite(request)
		return err
	})
	if err != nil {
		return nil, err
	}
	return sftpWriteHooked{hooks: h, name: request.Filepath, to: writer}, nil
}

func (h *sftpWriteHooks) Filecmd(request *sftp.Request) error {
	return h.around(request.Method, request.Filepath, func() error {
		if request.Method == "Remove" || request.Method == "Rmdir" {
			request.Filepath = h.behind(request.Filepath)
		}
		return h.cmd.Filecmd(request)
	})
}

func (h *sftpWriteHooks) PosixRename(request *sftp.Request) error {
	return h.around("PosixRename", request.Filepath, func() error {
		return h.cmd.(sftp.PosixRenameFileCmder).PosixRename(request)
	})
}

type sftpWriteHooked struct {
	hooks *sftpWriteHooks
	name  string
	to    io.WriterAt
}

func (w sftpWriteHooked) WriteAt(part []byte, at int64) (count int, err error) {
	err = w.hooks.around("Write", w.name, func() (err error) {
		count, err = w.to.WriteAt(part, at)
		return err
	})
	return count, err
}

// startSFTPWriteServer is a test server with an empty folder /prompts.
func startSFTPWriteServer(t *testing.T) (*sftpTestServer, string, *sftpWriteHooks) {
	t.Helper()
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	inner := server.handlers
	hooks := &sftpWriteHooks{list: inner.FileList, get: inner.FileGet, put: inner.FilePut, cmd: inner.FileCmd, asked: map[string]int{}}
	server.handlers.FileList, server.handlers.FilePut, server.handlers.FileCmd = hooks, hooks, hooks
	hooks.folder(t, "/prompts")
	return server, sftpTestKeyFile(t, private), hooks
}

// The functions below reach the files without a connection, so they say what
// is on the server whatever happened to the connections.

func (h *sftpWriteHooks) folder(t *testing.T, name string) {
	t.Helper()
	must(t, h.cmd.Filecmd(sftp.NewRequest("Mkdir", name)))
}

// link makes a link at name that leads to target.
func (h *sftpWriteHooks) link(t *testing.T, name, target string) {
	t.Helper()
	request := sftp.NewRequest("Symlink", target)
	request.Target = name
	must(t, h.cmd.Filecmd(request))
}

func (h *sftpWriteHooks) file(t *testing.T, name, content string) {
	t.Helper()
	request := sftp.NewRequest("Put", name)
	request.Flags = 0x2 | 0x8 | 0x10 // write, create, cut
	writer, err := h.put.Filewrite(request)
	must(t, err)
	_, err = writer.WriteAt([]byte(content), 0)
	must(t, err)
}

// swap moves a folder away and puts a link to another one in its place.
func (h *sftpWriteHooks) swap(t *testing.T, folder, target string) {
	t.Helper()
	request := sftp.NewRequest("Rename", folder)
	request.Target = "/moved-away"
	must(t, h.cmd.Filecmd(request))
	h.link(t, folder, target)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.led = map[string]string{folder: target}
}

func (h *sftpWriteHooks) remove(t *testing.T, name string) {
	t.Helper()
	must(t, h.cmd.Filecmd(sftp.NewRequest("Remove", name)))
}

// files is everything below /: the text of a file, "-> target" of a link and
// "folder" of a folder, by full name.
func (h *sftpWriteHooks) files(t *testing.T) map[string]string {
	t.Helper()
	found := map[string]string{}
	h.walk(t, "/", found)
	return found
}

func (h *sftpWriteHooks) walk(t *testing.T, folder string, found map[string]string) {
	t.Helper()
	lister, err := h.list.Filelist(sftp.NewRequest("List", folder))
	must(t, err)
	infos := make([]os.FileInfo, 1000)
	count, err := lister.ListAt(infos, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	for _, info := range infos[:count] {
		name := path.Join(folder, info.Name())
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := h.list.(interface{ Readlink(string) (string, error) }).Readlink(name)
			must(t, err)
			found[name] = "-> " + target
		case info.IsDir():
			found[name] = "folder"
			h.walk(t, name, found)
		default:
			found[name] = h.text(t, name)
		}
	}
}

// text is what a reader of the full name gets.
func (h *sftpWriteHooks) text(t *testing.T, name string) string {
	t.Helper()
	request := sftp.NewRequest("Get", name)
	request.Flags = 0x1 // read
	reader, err := h.get.Fileread(request)
	must(t, err)
	content, err := io.ReadAll(io.NewSectionReader(reader, 0, 1<<40))
	must(t, err)
	return string(content)
}

// temps are the temp files that are on the server.
func (h *sftpWriteHooks) temps(t *testing.T) (names []string) {
	t.Helper()
	for name := range h.files(t) {
		if strings.Contains(name, "/"+sftpOwnFolder+"/"+sftpTempFolder+"/") {
			names = append(names, name)
		}
	}
	return names
}

// holds fails unless name has exactly this text and no temp file is left.
func (h *sftpWriteHooks) holds(t *testing.T, name, want string) {
	t.Helper()
	if got, ok := h.files(t)[name]; !ok || got != want {
		t.Fatalf("%s holds %.60q (there: %v), want %.60q", name, got, ok, want)
	}
	if left := h.temps(t); len(left) != 0 {
		t.Fatalf("temp files are left: %v", left)
	}
}

// sftpWriteCutAt makes the server close every connection at the operation with
// this number, counted from 1 and from now: before it is done, or after it and
// before its answer. With more, every later operation is cut too.
func (h *sftpWriteHooks) cutAt(server *sftpTestServer, number int, done, more bool) (fired func() bool) {
	var mu sync.Mutex
	seen, hit := 0, false
	cut := func(count bool) error {
		mu.Lock()
		if count {
			seen++
		}
		now := seen == number || more && seen > number
		hit = hit || now
		mu.Unlock()
		if !now {
			return nil
		}
		server.Drop()
		return errors.New("cut")
	}
	if done {
		h.set(func(string, string) error { mu.Lock(); seen++; mu.Unlock(); return nil }, func(string, string) error { return cut(false) })
	} else {
		h.set(func(string, string) error { return cut(true) }, nil)
	}
	return func() bool { mu.Lock(); defer mu.Unlock(); return hit }
}
