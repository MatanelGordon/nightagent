package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

// These tests run the SFTP source against a real OpenSSH server in a
// container (testdata/sftp-e2e). They are skipped unless NIGHTAGENT_SFTP_E2E
// names the server as host:port (the one with MaxSessions 1), and
// NIGHTAGENT_SFTP_E2E_KEYS a folder with client_key and host_key.pub.

// sftpE2EServer is the host and the port of the server under test.
func sftpE2EServer(t *testing.T) (host string, port int, keys string) {
	t.Helper()
	address := os.Getenv("NIGHTAGENT_SFTP_E2E")
	if address == "" {
		t.Skip("NIGHTAGENT_SFTP_E2E is not set: no OpenSSH server to test against")
	}
	host, text, err := net.SplitHostPort(address)
	must(t, err)
	port, err = strconv.Atoi(text)
	must(t, err)
	if keys = os.Getenv("NIGHTAGENT_SFTP_E2E_KEYS"); keys == "" {
		t.Fatal("NIGHTAGENT_SFTP_E2E_KEYS is not set")
	}
	return host, port, keys
}

// sftpE2ESource opens a writable source of the server, at the port that the
// test names, with the answers folder /answers.
func sftpE2ESource(t *testing.T, host string, port int, keys string, change func(*sourceConfig)) *sftpSource {
	t.Helper()
	hostKey, err := os.ReadFile(filepath.Join(keys, "host_key.pub"))
	must(t, err)
	config := sourceConfig{ID: "e2e", Kind: "sftp", Name: "E2E", Enabled: true, Snapshot: "move", Timeout: 30 * time.Second, Fields: map[string]any{
		"host": host, "port": port, "user": "night", "path": "/prompts", "outputs": "/answers",
		"key_file": filepath.Join(keys, "client_key"), "key_env": "", "host_key": strings.TrimSpace(string(hostKey)),
	}}
	if change != nil {
		change(&config)
	}
	opened, err := openSFTPSource(config, sourceEnv{})
	must(t, err)
	return sftpTestEnds(t, opened.(*sftpSource))
}

// sftpE2EConn opens a connection of the test itself, to look at the server.
func sftpE2EConn(t *testing.T, src *sftpSource) *sftpConn {
	t.Helper()
	target := src.target
	target.Timeout = 2 * time.Minute
	conn, err := sftpConnect(context.Background(), target)
	must(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// sftpE2EClean empties the prompts folder. The tests share one server, and a
// start settles what earlier starts left: a claim or a replaced file of another
// test would change what this one sees. So .nightagent goes as well, over a
// connection of its own, because a source neither lists nor removes that folder.
func sftpE2EClean(t *testing.T, src *sftpSource) {
	t.Helper()
	conn := sftpE2EConn(t, src)
	defer func() { _ = conn.Close() }()
	sftpE2EEmpty(t, conn, "/prompts")
}

// sftpE2EEmpty removes everything below a folder, which stays itself.
func sftpE2EEmpty(t *testing.T, conn *sftpConn, dir string) {
	t.Helper()
	conn.allow(1 << 20)
	infos, err := conn.ReadDir(dir)
	must(t, err)
	for _, info := range infos {
		name := dir + "/" + info.Name()
		if info.IsDir() {
			sftpE2EEmpty(t, conn, name)
			must(t, conn.RemoveDirectory(name))
			continue
		}
		must(t, conn.Remove(name))
	}
}

// sftpE2EBig writes a file of random bytes and returns its path and its digest.
func sftpE2EBig(t *testing.T, size int) (string, string) {
	t.Helper()
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "big.bin")
	must(t, os.WriteFile(name, data, 0600))
	sum := sha256.Sum256(data)
	return name, hex.EncodeToString(sum[:])
}

// sftpE2EDigest is the SHA-256 of a file on the server.
func sftpE2EDigest(t *testing.T, conn *sftpConn, name string, size int) string {
	t.Helper()
	conn.allow(int64(size) + sftpAnswerBytes)
	file, err := conn.Open(name)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func TestSFTPE2EWriteAndReadBack(t *testing.T) {
	host, port, keys := sftpE2EServer(t)
	src := sftpE2ESource(t, host, port, keys, nil)
	ctx := context.Background()
	sftpE2EClean(t, src)
	conn := sftpE2EConn(t, src)
	for _, name := range []string{"posix-rename@openssh.com", "fsync@openssh.com"} {
		if version, ok := conn.HasExtension(name); !ok || version != "1" {
			t.Fatalf("the server does not offer %s: this test needs it", name)
		}
	}
	must(t, src.Put(ctx, "hello.md", []byte("first"), false))
	if err := src.Put(ctx, "hello.md", []byte("other"), false); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("a second put without replace = %v, want fs.ErrExist", err)
	}
	entries, err := src.List(ctx)
	must(t, err)
	if len(entries) != 1 || entries[0].Name != "hello.md" {
		t.Fatalf("entries = %+v", entries)
	}
	body, _, err := src.Read(ctx, entries[0])
	if err != nil || string(body) != "first" {
		t.Fatalf("read = %q, %v: the second put changed the file", body, err)
	}
	must(t, src.Put(ctx, "hello.md", []byte("second"), true))
	if body, _, err = src.Read(ctx, entries[0]); err != nil || string(body) != "second" {
		t.Fatalf("read after replace = %q, %v", body, err)
	}
	must(t, src.Remove(ctx, "hello.md"))
	if _, _, err = src.Read(ctx, entries[0]); !errors.Is(err, errPromptGone) {
		t.Fatalf("read of a removed prompt = %v", err)
	}

	// Answers: a file of several segments, read back byte for byte.
	const size = 9<<20 + 123
	local, want := sftpE2EBig(t, size)
	out := outputSet{Run: "run", Step: "step", Files: []outputFile{{Rel: "results/run/big.bin", Path: local}}}
	must(t, src.Publish(ctx, out))
	if got := sftpE2EDigest(t, conn, "/answers/results/run/big.bin", size); got != want {
		t.Fatalf("the answer on the server has the digest %s, want %s", got, want)
	}
}

// TestSFTPE2ESync is the part that the server of the tests in this process
// cannot show: the file is synced, its mode is 0640 and no temp file is left.
func TestSFTPE2ESync(t *testing.T) {
	host, port, keys := sftpE2EServer(t)
	src := sftpE2ESource(t, host, port, keys, nil)
	ctx := context.Background()
	sftpE2EClean(t, src)
	conn := sftpE2EConn(t, src)
	must(t, src.Put(ctx, "mode.md", []byte("text"), true))
	info, err := conn.Lstat("/prompts/mode.md")
	must(t, err)
	if info.Mode().Perm() != sftpFileMode {
		t.Fatalf("mode = %v, want %v", info.Mode().Perm(), os.FileMode(sftpFileMode))
	}
	infos, err := conn.ReadDir("/prompts/.nightagent/tmp")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if len(infos) != 0 {
		t.Fatalf("%d temp files are left", len(infos))
	}
	must(t, src.Remove(ctx, "mode.md"))
	if health := src.Check(ctx); !health.OK || len(health.Warnings) != 0 || sftpProbeChecks(health) != "connect host key sign in folder write outputs" {
		t.Fatalf("health = %+v", health)
	}
}

// TestSFTPE2EClaimRace lets two NightAgent instances claim the same prompts at
// the same moment: each prompt has exactly one owner.
func TestSFTPE2EClaimRace(t *testing.T) {
	host, port, keys := sftpE2EServer(t)
	one := sftpE2ESource(t, host, port, keys, nil)
	two := sftpE2ESource(t, host, port, keys, nil)
	ctx := context.Background()
	sftpE2EClean(t, one)
	const prompts = 20
	for round := range 3 {
		names := map[string]bool{}
		for i := range prompts {
			name := fmt.Sprintf("race-%d-%02d.md", round, i)
			names[name] = true
			must(t, one.Put(ctx, name, []byte("prompt "+name), false))
		}
		entries := func(src *sftpSource) []sourceEntry {
			listed, err := src.List(ctx)
			must(t, err)
			var read []sourceEntry
			for _, entry := range listed {
				_, current, err := src.Read(ctx, entry)
				must(t, err)
				read = append(read, current)
			}
			return read
		}
		type side struct {
			src     *sftpSource
			lease   sourceLease
			entries []sourceEntry
			lost    []sourceEntry
			err     error
		}
		sides := []*side{{src: one}, {src: two}}
		for i, s := range sides {
			var err error
			s.entries = entries(s.src)
			if len(s.entries) != prompts {
				t.Fatalf("round %d: side %d lists %d prompts, want %d", round, i, len(s.entries), prompts)
			}
			s.lease, err = s.src.Begin(ctx, sourceStart{Token: fmt.Sprintf("e2e-%d-%d", round, i), Instance: []string{"one", "two"}[i]})
			must(t, err)
		}
		var ready, done sync.WaitGroup
		start := make(chan struct{})
		for _, s := range sides {
			ready.Add(1)
			done.Add(1)
			go func() {
				defer done.Done()
				ready.Done()
				<-start
				s.lost, s.err = s.src.Claim(ctx, s.lease, s.entries)
			}()
		}
		ready.Wait()
		close(start)
		done.Wait()
		owners := map[string]int{}
		var won [2][]sourceEntry
		for i, s := range sides {
			must(t, s.err)
			lost := map[string]bool{}
			for _, entry := range s.lost {
				lost[entry.Name] = true
			}
			for _, entry := range s.entries {
				if !lost[entry.Name] {
					owners[entry.Name]++
					won[i] = append(won[i], entry)
				}
			}
		}
		for name := range names {
			if owners[name] != 1 {
				t.Errorf("round %d: %s has %d owners, want exactly one", round, name, owners[name])
			}
		}
		for i, s := range sides {
			if left := s.src.Finish(ctx, s.lease, true, won[i]); len(left) != 0 {
				t.Fatalf("round %d: Finish of side %d left %+v", round, i, left)
			}
		}
		for _, src := range []*sftpSource{one, two} {
			if rest, err := src.List(ctx); err != nil || len(rest) != 0 {
				t.Fatalf("round %d: %d prompts are left after Finish: %v", round, len(rest), err)
			}
		}
	}
}

// TestSFTPE2ESessions uses the whole pool against a server that allows one
// session per connection, and meets the server that allows none.
func TestSFTPE2ESessions(t *testing.T) {
	host, port, keys := sftpE2EServer(t)
	src := sftpE2ESource(t, host, port, keys, func(config *sourceConfig) { config.Fields["write_connections"] = 4 })
	ctx := context.Background()
	sftpE2EClean(t, src)
	var group sync.WaitGroup
	errs := make(chan error, 16)
	for i := range 6 {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := src.List(ctx)
			errs <- err
		}()
		group.Add(1)
		go func() {
			defer group.Done()
			errs <- src.Put(ctx, fmt.Sprintf("session-%d.md", i), []byte("text"), true)
		}()
	}
	group.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a call failed with MaxSessions 1: %v", err)
		}
	}
	state := src.PoolState()
	if state.Read.LimitedTo != nil || state.Write.LimitedTo != nil {
		t.Fatalf("the pool was limited by the server: %+v", state)
	}
	sftpE2EClean(t, src)

	none := sftpE2ESource(t, host, port+1, keys, nil)
	if _, err := none.List(ctx); !errors.Is(err, errSFTPSessionLimit) {
		t.Fatalf("List at MaxSessions 0 = %v, want %v", err, errSFTPSessionLimit)
	}
}

// sftpE2EForwarder forwards TCP to the server and cuts connections in the middle
// of a put. Each connection counts the bytes that it got from the client; once
// that is at least after bytes (0: never), the forwarder cuts it, as long as
// cuts says that there are cuts left. A connection with little traffic (the
// sign-in, a clean-up) never gets there, so it is let through.
type sftpE2EForwarder struct {
	Address string
	after   syncatomic.Int64 // bytes of one connection before it may be cut
	cuts    syncatomic.Int64 // connections that may still be cut
	mu      sync.Mutex
	conns   []net.Conn
	cutAt   []int64 // the bytes that each cut connection had sent
}

// sftpE2EEvery is a number of cuts that the test never uses up.
const sftpE2EEvery = 1 << 30

// takeCut uses up one cut, if there is one.
func (f *sftpE2EForwarder) takeCut() bool {
	for {
		left := f.cuts.Load()
		if left <= 0 {
			return false
		}
		if f.cuts.CompareAndSwap(left, left-1) {
			return true
		}
	}
}

// pipeUp copies what the client sends and ends, closing both sides, when the
// connection is cut.
func (f *sftpE2EForwarder) pipeUp(server, client net.Conn) {
	buf := make([]byte, 32<<10)
	var sent int64
	for {
		if after := f.after.Load(); after > 0 && sent >= after && f.takeCut() {
			f.mu.Lock()
			f.cutAt = append(f.cutAt, sent)
			f.mu.Unlock()
			return
		}
		n, err := client.Read(buf)
		if n > 0 {
			if _, werr := server.Write(buf[:n]); werr != nil {
				return
			}
			sent += int64(n)
		}
		if err != nil {
			return
		}
	}
}

func sftpE2EForward(t *testing.T, target string) *sftpE2EForwarder {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	f := &sftpE2EForwarder{Address: listener.Addr().String()}
	var group sync.WaitGroup
	group.Add(1)
	go func() {
		defer group.Done()
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := net.DialTimeout("tcp", target, 10*time.Second)
			if err != nil {
				_ = client.Close()
				continue
			}
			f.mu.Lock()
			f.conns = append(f.conns, client, server)
			f.mu.Unlock()
			group.Add(2)
			go func() {
				defer group.Done()
				defer func() { _ = client.Close(); _ = server.Close() }()
				f.pipeUp(server, client)
			}()
			go func() {
				defer group.Done()
				defer func() { _ = client.Close(); _ = server.Close() }()
				_, _ = io.Copy(client, server)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		f.mu.Lock()
		for _, conn := range f.conns {
			_ = conn.Close()
		}
		f.mu.Unlock()
		group.Wait()
	})
	return f
}

// sftpE2ETemp lists what is in the temp folder of the answers folder, and
// checks that every name is one that the put makes: 32 hex digits.
func sftpE2ETemp(t *testing.T, conn *sftpConn) []string {
	t.Helper()
	infos, err := conn.ReadDir("/answers/.nightagent/tmp")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	must(t, err)
	var names []string
	for _, info := range infos {
		name := info.Name()
		if raw, err := hex.DecodeString(name); err != nil || len(raw) != 16 {
			t.Errorf("the temp folder holds %q, which is not a name that the put makes", name)
		}
		names = append(names, name)
	}
	return names
}

// TestSFTPE2ECutPut cuts connections in the middle of the upload of an answer.
// A put sends a file in segments of 4 MiB, each in a call of its own, and sends
// a segment again on a new connection when its connection was lost before the
// final rename. So one cut is survived, and a connection that is cut every time
// ends with an error that leaves the final name as it was.
func TestSFTPE2ECutPut(t *testing.T) {
	host, port, keys := sftpE2EServer(t)
	direct := sftpE2ESource(t, host, port, keys, nil)
	forwarder := sftpE2EForward(t, net.JoinHostPort(host, strconv.Itoa(port)))
	forwardHost, forwardPort, err := net.SplitHostPort(forwarder.Address)
	must(t, err)
	number, err := strconv.Atoi(forwardPort)
	must(t, err)
	// A source of its own for each half: a connection that the pool kept from
	// the first half has sent many bytes already, and would be cut at once.
	newSource := func() *sftpSource {
		return sftpE2ESource(t, forwardHost, number, keys, func(config *sourceConfig) { config.Timeout = 10 * time.Second })
	}
	src := newSource()
	conn := sftpE2EConn(t, direct)
	ctx := context.Background()

	const size = 12 << 20
	local, want := sftpE2EBig(t, size)
	// publish makes the final name hold "old", through the direct connection.
	publishOld := func(rel string) {
		t.Helper()
		must(t, direct.Publish(ctx, outputSet{Run: "run", Step: "cut", Files: []outputFile{{Rel: rel, Path: sftpE2EOld(t)}}}))
	}
	// retry publishes until it works: the pool waits a little after a lost connection.
	retry := func(out outputSet) {
		t.Helper()
		var last error
		for range 40 {
			if last = src.Publish(ctx, out); last == nil {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
		must(t, last)
	}

	// One cut: the first connection that has sent 5 MiB dies in the middle of the
	// second segment, and the segment goes again on a new connection.
	once := outputSet{Run: "run", Step: "cut", Files: []outputFile{{Rel: "results/once/cut.bin", Path: local}}}
	publishOld("results/once/cut.bin")
	forwarder.after.Store(5 << 20)
	forwarder.cuts.Store(1)
	if err := src.Publish(ctx, once); err != nil {
		t.Fatalf("a copy with one connection cut failed: %v", err)
	}
	if left := forwarder.cuts.Load(); left != 0 {
		t.Fatalf("the connection was not cut (%d cuts left): the test proves nothing", left)
	}
	forwarder.after.Store(0)
	forwarder.mu.Lock()
	t.Logf("the one cut came after %v bytes", forwarder.cutAt)
	forwarder.cutAt = nil
	forwarder.mu.Unlock()
	if got := sftpE2EDigest(t, conn, "/answers/results/once/cut.bin", size); got != want {
		t.Fatalf("after one cut the file has the digest %s, want %s", got, want)
	}
	if names := sftpTestNames(t, conn, "/answers/results/once"); names != "cut.bin" {
		t.Fatalf("the folder holds %q, want only cut.bin", names)
	}
	if left := sftpE2ETemp(t, conn); len(left) != 0 {
		t.Fatalf("%d temp files are left after the copy that survived a cut: %v", len(left), left)
	}

	// Every connection is cut after 1 MiB, in the first segment, each time: the
	// second try fails as well, and the copy ends with an error.
	every := outputSet{Run: "run", Step: "cut", Files: []outputFile{{Rel: "results/every/cut.bin", Path: local}}}
	publishOld("results/every/cut.bin")
	src = newSource()
	forwarder.after.Store(1 << 20)
	forwarder.cuts.Store(sftpE2EEvery)
	failed := src.Publish(ctx, every)
	forwarder.cuts.Store(0)
	forwarder.after.Store(0)
	forwarder.mu.Lock()
	cutAt := slices.Clone(forwarder.cutAt)
	forwarder.mu.Unlock()
	t.Logf("the copy over connections that are all cut ended with: %v; the cuts came after %v bytes", failed, cutAt)
	if failed == nil {
		t.Fatal("a copy over connections that are all cut succeeded")
	}
	if len(cutAt) < 2 {
		t.Fatalf("%d connections were cut, want the first try and its second try: the test proves nothing", len(cutAt))
	}
	conn.allow(32 << 20) // a file that was cut is read whole, and must not close the connection
	if got := sftpPublishRead(t, conn, "/answers/results/every/cut.bin"); got != "old" {
		t.Fatalf("the final name holds %d bytes after the cuts, want the old 3", len(got))
	}
	if names := sftpTestNames(t, conn, "/answers/results/every"); names != "cut.bin" {
		t.Fatalf("the folder holds %q, want only cut.bin", names)
	}
	// The clean-up is a small exchange, which the forwarder lets through, and the
	// server still answers: the put removes its temp file at once. Only when the
	// server could not be asked would the file stay, for the sweep that deletes
	// temp files a day old, and then the error says so ("may be left").
	left := sftpE2ETemp(t, conn)
	if len(left) != 0 {
		t.Fatalf("%d temp files are left after a copy that failed, %v: %v", len(left), failed, left)
	}

	// The connection is whole again: the same copy works (an idempotent retry).
	retry(every)
	if got := sftpE2EDigest(t, conn, "/answers/results/every/cut.bin", size); got != want {
		t.Fatalf("after the retry the file has the digest %s, want %s", got, want)
	}
	if names := sftpTestNames(t, conn, "/answers/results/every"); names != "cut.bin" {
		t.Fatalf("the folder holds %q after the retry, want only cut.bin", names)
	}
	if left := sftpE2ETemp(t, conn); len(left) != 0 {
		t.Fatalf("%d temp files are left after the retry: %v", len(left), left)
	}
}

// sftpE2EOld makes a local file with the text "old".
func sftpE2EOld(t *testing.T) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "old.txt")
	must(t, os.WriteFile(name, []byte("old"), 0600))
	return name
}
