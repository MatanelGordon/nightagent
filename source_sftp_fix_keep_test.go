package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// fixKeepSettings writes a settings file with the SFTP source drop on the
// test server, and the lines of extra as its further fields, and loads it.
func fixKeepSettings(t *testing.T, file string, server *sftpTestServer, keyFile string, extra ...string) *settings {
	t.Helper()
	host, port, err := net.SplitHostPort(server.Address)
	must(t, err)
	lines := []string{
		"sources:", "  - id: drop", "    kind: sftp", "    read_only: true", "    host: " + host, "    port: " + port,
		"    user: night", "    path: /prompts", "    key_file: " + keyFile, "    timeout: 5s",
		"    host_key: " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.HostKey))),
	}
	for _, line := range extra {
		lines = append(lines, "    "+line)
	}
	write(t, file, strings.Join(lines, "\n")+"\n")
	s, err := loadSettings(file)
	must(t, err)
	return s
}

// fixKeepEngine is an engine with the sources of s, which closes them at the
// end of the test.
func fixKeepEngine(t *testing.T, s *settings) *engine {
	t.Helper()
	e := &engine{s: s, sourceStates: map[string]sourceState{}}
	must(t, e.reopenSources(s))
	t.Cleanup(func() {
		if err := e.closeAllSources(); err != nil {
			t.Logf("closing the sources at the end of the test: %v", err)
		}
	})
	return e
}

func fixKeepSource(t *testing.T, e *engine) *sftpSource {
	t.Helper()
	src, ok := baseSource(e.currentSources().byID["drop"]).(*sftpSource)
	if !ok {
		t.Fatal("the engine has no SFTP source drop")
	}
	return src
}

// fixWaitingLister holds the first request for a list or a stat until release
// is closed, and says in entered that it arrived.
type fixWaitingLister struct {
	inner            sftp.FileLister
	entered, release chan struct{}
	once             *sync.Once
}

func (l fixWaitingLister) Filelist(request *sftp.Request) (sftp.ListerAt, error) {
	l.once.Do(func() {
		close(l.entered)
		<-l.release
	})
	return l.inner.Filelist(request)
}

// TestSFTPFixSaveKeepsThePool: a save that changes nothing of the connection
// keeps the connections (none is opened, nobody signs in again) and a call
// that runs during it ends well. A changed pool size closes the old pool and
// opens a new one, twice in a row without a connection left behind, and the
// end of the engine closes everything.
func TestSFTPFixSaveKeepsThePool(t *testing.T) {
	made, server := sftpPooledSource(t, "/prompts", 5*time.Second)
	keyFile := made.target.KeyFile
	lister := fixWaitingLister{inner: server.handlers.FileList, entered: make(chan struct{}), release: make(chan struct{}), once: &sync.Once{}}
	server.handlers.FileList = lister
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	e := fixKeepEngine(t, fixKeepSettings(t, file, server, keyFile, "name: First name"))
	first := fixKeepSource(t, e)
	ctx := context.Background()

	// A list is on its way while the settings are saved.
	running := make(chan error, 1)
	go func() {
		_, err := first.List(ctx)
		running <- err
	}()
	select {
	case <-lister.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the list did not reach the server")
	}
	connections, signIns := sftpPooledMade(server), server.SignIns.Load()
	must(t, e.reopenSources(fixKeepSettings(t, file, server, keyFile, "name: Another name", "priority: 3")))
	second := fixKeepSource(t, e)
	if second == first || second.Config().Name != "Another name" {
		t.Fatalf("the save did not replace the source: name %q", second.Config().Name)
	}
	close(lister.release)
	if err := <-running; err != nil {
		t.Fatalf("the list that ran during the save: %v", err)
	}
	for _, src := range []*sftpSource{second, first} {
		if entries, err := src.List(ctx); err != nil || len(entries) != 2 {
			t.Fatalf("List after the save = %d entries, %v", len(entries), err)
		}
	}
	if now, again := sftpPooledMade(server), server.SignIns.Load(); now != connections || again != signIns || server.Open.Load() == 0 {
		t.Fatalf("the save opened connections: %d then %d, sign-ins %d then %d, %d open", connections, now, signIns, again, server.Open.Load())
	}
	if state := second.PoolState(); state.State != "ok" {
		t.Fatalf("the pool after the save = %+v", state)
	}

	// A changed connection setting: the old pool ends, the new source dials.
	must(t, e.reopenSources(fixKeepSettings(t, file, server, keyFile, "name: Another name", "read_connections: 2")))
	third := fixKeepSource(t, e)
	sftpTestClosed(t, server)
	for _, old := range []*sftpSource{first, second} {
		if _, err := old.List(ctx); !errors.Is(err, errSFTPPoolClosed) {
			t.Fatalf("List of a replaced source = %v", err)
		}
	}
	if entries, err := third.List(ctx); err != nil || len(entries) != 2 {
		t.Fatalf("List with the changed pool = %d entries, %v", len(entries), err)
	}
	if now := sftpPooledMade(server); now <= connections {
		t.Fatal("the changed pool made no connection of its own")
	}

	// Replaced once more: nothing of the pool before it stays open.
	must(t, e.reopenSources(fixKeepSettings(t, file, server, keyFile, "name: Another name", "write_connections: 1")))
	sftpTestClosed(t, server)
	fourth := fixKeepSource(t, e)
	if _, err := fourth.List(ctx); err != nil {
		t.Fatal(err)
	}
	// A source that is switched off is closed.
	must(t, e.reopenSources(fixKeepSettings(t, file, server, keyFile, "name: Another name", "write_connections: 1", "enabled: false")))
	sftpTestClosed(t, server)
	must(t, e.reopenSources(fixKeepSettings(t, file, server, keyFile, "name: Another name", "write_connections: 1")))
	last := fixKeepSource(t, e)
	if _, err := last.List(ctx); err != nil {
		t.Fatal(err)
	}
	must(t, e.closeAllSources())
	sftpTestClosed(t, server)
	if _, err := last.List(ctx); !errors.Is(err, errSFTPPoolClosed) {
		t.Fatalf("List after the end = %v", err)
	}
}

// TestSFTPFixSaveKeepsTheWaitAfterARefusal: after a refused sign-in the pool
// waits before it tries again, and a save of something else does not end that
// wait: no further connection reaches the server. A changed key file does.
func TestSFTPFixSaveKeepsTheWaitAfterARefusal(t *testing.T) {
	server := startSFTPTestServer(t, nil) // no key signs in
	_, private := sftpTestKey(t)
	keyFile := sftpTestKeyFile(t, private)
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	e := fixKeepEngine(t, fixKeepSettings(t, file, server, keyFile))
	ctx := context.Background()
	if _, err := fixKeepSource(t, e).List(ctx); err == nil {
		t.Fatal("the server let an unknown key in")
	}
	connections, signIns := sftpPooledMade(server), server.SignIns.Load()
	if connections == 0 || signIns == 0 {
		t.Fatalf("the first list made %d connections and %d sign-ins", connections, signIns)
	}
	for i := range 10 {
		must(t, e.reopenSources(fixKeepSettings(t, file, server, keyFile, "name: Save "+string(rune('a'+i)))))
		if _, err := fixKeepSource(t, e).List(ctx); err == nil {
			t.Fatal("the server let an unknown key in")
		}
	}
	if now, again := sftpPooledMade(server), server.SignIns.Load(); now != connections || again != signIns {
		t.Fatalf("ten saves made %d more connections and %d more sign-ins, want none", now-connections, again-signIns)
	}
	// The user changed what signs in: that is tried at once.
	_, otherPrivate := sftpTestKey(t)
	must(t, e.reopenSources(fixKeepSettings(t, file, server, sftpTestKeyFile(t, otherPrivate))))
	if _, err := fixKeepSource(t, e).List(ctx); err == nil {
		t.Fatal("the server let an unknown key in")
	}
	if now := sftpPooledMade(server); now == connections {
		t.Fatal("a changed key file was not tried")
	}
}

// TestSFTPFixKeepComparesEveryConnectionSetting: each setting a dial or the
// pool is made of, changed alone, gives the new source a pool of its own.
func TestSFTPFixKeepComparesEveryConnectionSetting(t *testing.T) {
	hostKey := func() ssh.PublicKey {
		public, _, err := ed25519.GenerateKey(rand.Reader)
		must(t, err)
		key, err := ssh.NewPublicKey(public)
		must(t, err)
		return key
	}
	firstKey := hostKey()
	build := func(change func(*sftpSource)) *sftpSource {
		src := &sftpSource{
			config: sourceConfig{ID: "drop", Kind: "sftp", Enabled: true, Fields: map[string]any{"read_connections": 3, "write_connections": 2}},
			target: sftpTarget{ID: "drop", Address: "sftp.example.com:22", User: "night", HostKey: firstKey, Auth: sftpAuthPassword, Password: "one", Timeout: 30 * time.Second},
			folder: "/prompts",
		}
		if change != nil {
			change(src)
		}
		return src
	}
	old := build(nil)
	same := build(func(s *sftpSource) { s.config.Name, s.config.Priority = "Another name", 7 })
	same.keepFrom(old)
	if same.holder() != old || same.closeOwner() != old.closeOwner() {
		t.Fatal("a source with the same connection settings did not keep the pool")
	}
	// One that kept a pool hands the same one on.
	next := build(nil)
	next.keepFrom(same)
	if next.holder() != old {
		t.Fatal("the pool was not handed on over two saves")
	}
	changes := map[string]func(*sftpSource){
		"host or port":      func(s *sftpSource) { s.target.Address = "sftp.example.com:2222" },
		"user":              func(s *sftpSource) { s.target.User = "other" },
		"auth":              func(s *sftpSource) { s.target.Auth = sftpAuthKey },
		"key_file":          func(s *sftpSource) { s.target.KeyFile = "/home/night/key" },
		"key_env":           func(s *sftpSource) { s.target.KeyEnv = "NIGHT_KEY" },
		"password":          func(s *sftpSource) { s.target.Password = "two" },
		"host_key":          func(s *sftpSource) { s.target.HostKey = hostKey() },
		"timeout":           func(s *sftpSource) { s.target.Timeout = time.Minute },
		"path":              func(s *sftpSource) { s.folder = "/other" },
		"read_connections":  func(s *sftpSource) { s.config.Fields["read_connections"] = 4 },
		"write_connections": func(s *sftpSource) { s.config.Fields["write_connections"] = 1 },
		"enabled":           func(s *sftpSource) { s.config.Enabled = false },
	}
	for name, change := range changes {
		changed := build(change)
		changed.keepFrom(old)
		if changed.holder() != changed || sameSourceCloser(changed, old) {
			t.Errorf("a changed %s kept the old pool", name)
		}
	}
	// A closed source hands nothing on.
	must(t, old.Close(context.Background()))
	late := build(nil)
	late.keepFrom(old)
	if late.holder() != late {
		t.Error("a closed source handed its pool on")
	}
}
