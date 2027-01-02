package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// sftpClaimServer is the test server with a folder /prompts, for two and more
// NightAgents that claim there at the same time. It answers one question at a
// time and hands out copies, because the files of the library's test server
// change their names while a listing is sent. A test can look at or refuse a
// command, and answer a listing itself.
type sftpClaimServer struct {
	*sftpTestServer
	keyFile string
	list    sftp.FileLister
	cmd     sftp.FileCmder
	get     sftp.FileReader

	mu sync.Mutex
	// before refuses a command with its error, after comes when it is done and
	// before its answer is sent. Both may be nil. A rename has the method
	// Rename or PosixRename.
	before, after func(method, from, to string) error
	listing       func(folder string) sftp.ListerAt
	// look refuses a question that changes nothing with its error: List, Stat,
	// Lstat, Open (of a file to read) and Read.
	look func(method, name string) error
	// slow comes before each part of a file, without the lock, so it may block.
	slow  func(name string)
	times map[string]sftpClaimTime
}

// sftpClaimTime is a time that the library's test server does not keep: the one
// that a client has set, or the one that a folder gets when a name in it is made,
// moved or deleted. inner is the time of that server when it was set, so it ends
// when the name has another file.
type sftpClaimTime struct{ inner, shown time.Time }

type sftpClaimInfo struct {
	sftpHostileInfo
	changed time.Time
}

func (i sftpClaimInfo) ModTime() time.Time { return i.changed }

func startSFTPClaimServer(t *testing.T) *sftpClaimServer {
	t.Helper()
	public, private := sftpTestKey(t)
	inner := startSFTPTestServer(t, public)
	server := &sftpClaimServer{sftpTestServer: inner, keyFile: sftpTestKeyFile(t, private), list: inner.handlers.FileList, cmd: inner.handlers.FileCmd, get: inner.handlers.FileGet, times: map[string]sftpClaimTime{}}
	inner.handlers.FileList, inner.handlers.FileCmd, inner.handlers.FileGet = server, server, server
	server.do(t, func(conn *sftpConn) { must(t, conn.MkdirAll("/prompts")) })
	return server
}

// hook sets what comes before and after a command.
func (s *sftpClaimServer) hook(before, after func(method, from, to string) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.before, s.after = before, after
}

func (s *sftpClaimServer) answerListing(listing func(folder string) sftp.ListerAt) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listing = listing
}

func (s *sftpClaimServer) command(r *sftp.Request, do func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.before != nil {
		if err := s.before(r.Method, r.Filepath, r.Target); err != nil {
			return err
		}
	}
	if err := do(); err != nil {
		return err
	}
	switch r.Method {
	case "Setstat":
		if r.AttrFlags().Acmodtime {
			s.setTime(r.Filepath, time.Unix(int64(r.Attributes().Mtime), 0))
		}
	case "Rename", "PosixRename":
		if known, ok := s.times[r.Filepath]; ok {
			s.times[r.Target] = known
		} else {
			delete(s.times, r.Target)
		}
		delete(s.times, r.Filepath)
		s.setTime(path.Dir(r.Target), time.Now())
		s.setTime(path.Dir(r.Filepath), time.Now())
	default:
		s.setTime(path.Dir(r.Filepath), time.Now())
	}
	if s.after != nil {
		return s.after(r.Method, r.Filepath, r.Target)
	}
	return nil
}

// setTime gives a file or a folder a time. The caller has the lock.
func (s *sftpClaimServer) setTime(name string, shown time.Time) {
	lister, err := s.list.(sftp.LstatFileLister).Lstat(&sftp.Request{Method: "Lstat", Filepath: name})
	if err != nil {
		return
	}
	infos := make([]os.FileInfo, 1)
	if count, _ := lister.ListAt(infos, 0); count == 1 {
		s.times[name] = sftpClaimTime{inner: infos[0].ModTime(), shown: shown}
	}
}

func (s *sftpClaimServer) looked(method, name string) error {
	if s.look == nil {
		return nil
	}
	return s.look(method, name)
}

func (s *sftpClaimServer) onLook(look func(method, name string) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look = look
}

type sftpClaimReader struct {
	io.ReaderAt
	server *sftpClaimServer
	name   string
}

func (r sftpClaimReader) ReadAt(to []byte, at int64) (int, error) {
	r.server.mu.Lock()
	slow := r.server.slow
	r.server.mu.Unlock()
	if slow != nil {
		slow(r.name)
	}
	r.server.mu.Lock()
	defer r.server.mu.Unlock()
	if err := r.server.looked("Read", r.name); err != nil {
		return 0, err
	}
	return r.ReaderAt.ReadAt(to, at)
}

func (s *sftpClaimServer) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.looked("Open", r.Filepath); err != nil {
		return nil, err
	}
	file, err := s.get.Fileread(r)
	if err != nil {
		return nil, err
	}
	return sftpClaimReader{file, s, r.Filepath}, nil
}

func (s *sftpClaimServer) Filecmd(r *sftp.Request) error {
	return s.command(r, func() error { return s.cmd.Filecmd(r) })
}

func (s *sftpClaimServer) PosixRename(r *sftp.Request) error {
	return s.command(r, func() error { return s.cmd.(sftp.PosixRenameFileCmder).PosixRename(r) })
}

func (s *sftpClaimServer) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.looked(r.Method, r.Filepath); err != nil {
		return nil, err
	}
	if r.Method == "List" && s.listing != nil {
		if lister := s.listing(r.Filepath); lister != nil {
			return lister, nil
		}
	}
	return s.copied(r)(s.list.Filelist(r))
}

func (s *sftpClaimServer) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.looked("Lstat", r.Filepath); err != nil {
		return nil, err
	}
	return s.copied(r)(s.list.(sftp.LstatFileLister).Lstat(r))
}

// copied reads a whole answer now and puts the kept times into it.
func (s *sftpClaimServer) copied(r *sftp.Request) func(sftp.ListerAt, error) (sftp.ListerAt, error) {
	return func(lister sftp.ListerAt, err error) (sftp.ListerAt, error) {
		if err != nil {
			return nil, err
		}
		return sftpClaimCopy(lister, func(info os.FileInfo) time.Time {
			name := r.Filepath
			if r.Method == "List" {
				name = path.Join(name, info.Name())
			}
			if known, ok := s.times[name]; ok && known.inner.Equal(info.ModTime()) {
				return known.shown
			}
			return info.ModTime()
		})
	}
}

func sftpClaimCopy(lister sftp.ListerAt, changed func(os.FileInfo) time.Time) (sftp.ListerAt, error) {
	var all sftpHostileInfos
	page := make([]os.FileInfo, 100)
	for {
		count, err := lister.ListAt(page, int64(len(all)))
		for _, info := range page[:count] {
			all = append(all, sftpClaimInfo{sftpHostileInfo{name: info.Name(), size: info.Size(), mode: info.Mode()}, changed(info)})
		}
		if errors.Is(err, io.EOF) {
			return all, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// do runs something on the server on a connection of its own.
func (s *sftpClaimServer) do(t *testing.T, do func(*sftpConn)) {
	t.Helper()
	conn, err := sftpConnect(context.Background(), sftpTestTarget(s.sftpTestServer, s.keyFile))
	must(t, err)
	do(conn)
	must(t, conn.Close())
}

// put writes prompts, each with its name and the text after it. A prompt that
// is there is replaced by a new file, as an upload and a rename do it. It is from
// an hour ago, so it is older than what a start does with it.
func (s *sftpClaimServer) put(t *testing.T, namesAndTexts ...string) {
	t.Helper()
	s.do(t, func(conn *sftpConn) {
		for i := 0; i < len(namesAndTexts); i += 2 {
			full := "/prompts/" + namesAndTexts[i]
			if err := conn.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			sftpTestPut(t, conn, full, namesAndTexts[i+1])
			must(t, conn.Chtimes(full, time.Now(), time.Now().Add(-time.Hour)))
		}
	})
}

// files are all files and links below a folder as "path=text", in order.
func (s *sftpClaimServer) files(t *testing.T, folder string) []string {
	t.Helper()
	return slices.DeleteFunc(s.names(t, folder), func(name string) bool { return strings.HasSuffix(name, "/") })
}

// names are the files and also the folders, which end with a slash.
func (s *sftpClaimServer) names(t *testing.T, folder string) []string {
	t.Helper()
	var all []string
	s.do(t, func(conn *sftpConn) {
		walker := conn.Walk(folder)
		for walker.Step() {
			must(t, walker.Err())
			if walker.Stat().IsDir() {
				all = append(all, walker.Path()+"/")
				continue
			}
			file, err := conn.Open(walker.Path())
			must(t, err)
			text, err := io.ReadAll(file)
			must(t, err)
			must(t, file.Close())
			all = append(all, walker.Path()+"="+string(text))
		}
	})
	slices.Sort(all)
	return all
}

func (s *sftpClaimServer) wantFiles(t *testing.T, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := s.files(t, "/prompts"); !slices.Equal(got, want) {
		t.Fatalf("files on the server:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// source opens a source that may write, with the settings of a NightAgent.
func (s *sftpClaimServer) source(t *testing.T, change func(*sourceConfig)) *sftpSource {
	t.Helper()
	src := sftpWriteSource(t, s.sftpTestServer, s.keyFile, change)
	src.settings = quietSettings(t, nil)
	return src
}

// sftpClaimRead lists and reads the free prompts of a source, as a start does.
func sftpClaimRead(t *testing.T, src *sftpSource) []sourceEntry {
	t.Helper()
	ctx := context.Background()
	listed, err := src.List(ctx)
	must(t, err)
	var entries []sourceEntry
	for _, item := range unheldEntries(src.settings, listed) {
		_, entry, err := src.Read(ctx, item)
		must(t, err)
		entries = append(entries, entry)
	}
	return entries
}

// sftpClaimStart begins a start and claims the free prompts, all of them.
func sftpClaimStart(t *testing.T, src *sftpSource, token, instance string) (sourceLease, []sourceEntry) {
	t.Helper()
	ctx := context.Background()
	lease, err := src.Begin(ctx, sourceStart{Token: token, Instance: instance})
	must(t, err)
	entries := sftpClaimRead(t, src)
	lost, err := src.Claim(ctx, lease, entries)
	if err != nil || len(lost) != 0 {
		t.Fatalf("Claim lost %+v, %v", lost, err)
	}
	return lease, entries
}

// sftpClaimNames are the names of entries, with * for a held one.
func sftpClaimNames(entries []sourceEntry) string {
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Held {
			entry.Name += "*"
		}
		names = append(names, entry.Name)
	}
	return strings.Join(names, " ")
}

func sftpClaimWantList(t *testing.T, src *sftpSource, want string) []sourceEntry {
	t.Helper()
	listed, err := src.List(context.Background())
	must(t, err)
	if got := sftpClaimNames(listed); got != want {
		t.Fatalf("listed %q, want %q", got, want)
	}
	return listed
}

func sftpClaimPath(instance, token, source, name string) string {
	return fmt.Sprintf("/prompts/.nightagent/claims/%s/%s.%s/%s", instance, token, source, name)
}

// sftpClaimRan is a start that knows the prompts of one earlier run, each as
// "name=text". A name alone is of a run that did not record the text.
func sftpClaimRan(token, instance, earlier string, prompts ...string) sourceStart {
	took, texts := map[string]bool{}, map[string][]string{}
	for _, prompt := range prompts {
		name, text, known := strings.Cut(prompt, "=")
		sum := ""
		if known {
			sum = digest([]byte(text))
		}
		took[name], texts[name] = true, append(texts[name], sum)
	}
	return sourceStart{Token: token, Instance: instance, Committed: map[string]bool{earlier: true}, Took: map[string]map[string]bool{earlier: took}, Texts: map[string]map[string][]string{earlier: texts}}
}

// The prompts of most tests were written just now. They wait only this long, and
// the files of their claims need no rest.
func init() { sftpQuiet, sftpRest = 50*time.Millisecond, -time.Hour }

// quietFor sets how long a prompt must be quiet in this test.
func quietFor(t *testing.T, quiet time.Duration) {
	t.Helper()
	before := sftpQuiet
	sftpQuiet = quiet
	t.Cleanup(func() { sftpQuiet = before })
}

// restFor sets how long nobody may have written to a claimed file in this test
// before it is deleted.
func restFor(t *testing.T, rest time.Duration) {
	t.Helper()
	before := sftpRest
	sftpRest = rest
	t.Cleanup(func() { sftpRest = before })
}

// showTime gives a file or a folder the time that the server shows for it.
func (s *sftpClaimServer) showTime(name string, shown time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setTime(name, shown)
}

// fresh makes a prompt one that was written just now. Its time is a little
// ahead, because the whole seconds of SFTP could otherwise make it old enough.
func (s *sftpClaimServer) fresh(name string) {
	s.showTime("/prompts/"+name, time.Now().Add(2*time.Second))
}
