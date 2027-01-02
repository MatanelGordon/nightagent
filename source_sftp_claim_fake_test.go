package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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

	mu sync.Mutex
	// before refuses a command with its error, after comes when it is done and
	// before its answer is sent. Both may be nil. A rename has the method
	// Rename or PosixRename.
	before, after func(method, from, to string) error
	listing       func(folder string) sftp.ListerAt
}

type sftpClaimInfo struct {
	sftpHostileInfo
	changed time.Time
}

func (i sftpClaimInfo) ModTime() time.Time { return i.changed }

func startSFTPClaimServer(t *testing.T) *sftpClaimServer {
	t.Helper()
	public, private := sftpTestKey(t)
	inner := startSFTPTestServer(t, public)
	server := &sftpClaimServer{sftpTestServer: inner, keyFile: sftpTestKeyFile(t, private), list: inner.handlers.FileList, cmd: inner.handlers.FileCmd}
	inner.handlers.FileList, inner.handlers.FileCmd = server, server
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
	if s.after != nil {
		return s.after(r.Method, r.Filepath, r.Target)
	}
	return nil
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
	if r.Method == "List" && s.listing != nil {
		if lister := s.listing(r.Filepath); lister != nil {
			return lister, nil
		}
	}
	return sftpClaimCopy(s.list.Filelist(r))
}

func (s *sftpClaimServer) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sftpClaimCopy(s.list.(sftp.LstatFileLister).Lstat(r))
}

// sftpClaimCopy reads a whole listing now.
func sftpClaimCopy(lister sftp.ListerAt, err error) (sftp.ListerAt, error) {
	if err != nil {
		return nil, err
	}
	var all sftpHostileInfos
	page := make([]os.FileInfo, 100)
	for {
		count, err := lister.ListAt(page, int64(len(all)))
		for _, info := range page[:count] {
			all = append(all, sftpClaimInfo{sftpHostileInfo{name: info.Name(), size: info.Size(), mode: info.Mode()}, info.ModTime()})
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
// is there is replaced by a new file, as an upload and a rename do it.
func (s *sftpClaimServer) put(t *testing.T, namesAndTexts ...string) {
	t.Helper()
	s.do(t, func(conn *sftpConn) {
		for i := 0; i < len(namesAndTexts); i += 2 {
			full := "/prompts/" + namesAndTexts[i]
			if err := conn.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			sftpTestPut(t, conn, full, namesAndTexts[i+1])
		}
	})
}

// files are all files and links below a folder as "path=text", in order.
func (s *sftpClaimServer) files(t *testing.T, folder string) []string {
	t.Helper()
	var all []string
	s.do(t, func(conn *sftpConn) {
		walker := conn.Walk(folder)
		for walker.Step() {
			must(t, walker.Err())
			if walker.Stat().IsDir() {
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

// sftpClaimRan is a start that knows the prompts of one earlier run.
func sftpClaimRan(token, instance, earlier string, names ...string) sourceStart {
	took := map[string]bool{}
	for _, name := range names {
		took[name] = true
	}
	return sourceStart{Token: token, Instance: instance, Committed: map[string]bool{earlier: true}, Took: map[string]map[string]bool{earlier: took}}
}
