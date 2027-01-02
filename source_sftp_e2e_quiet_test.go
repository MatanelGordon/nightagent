package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"
)

// The quiet rule of a start (source_sftp_quiet.go, source_sftp_settle.go) against
// a real OpenSSH server: it gives whole seconds and real times, and keeps a
// handle open across a rename, which the fake server of the other tests does not.

// sftpE2EQuietSource is a source that reads as a start does (it has settings).
func sftpE2EQuietSource(t *testing.T, host string, port int, keys string) *sftpSource {
	t.Helper()
	src := sftpE2ESource(t, host, port, keys, nil)
	src.settings = quietSettings(t, nil)
	return src
}

// sftpE2EUpload is an upload that keeps one handle open on a prompt, as a slow
// client does.
type sftpE2EUpload struct {
	t    *testing.T
	file interface {
		Write([]byte) (int, error)
		Close() error
	}
	text string
}

func sftpE2EOpen(t *testing.T, conn *sftpConn, name string) *sftpE2EUpload {
	t.Helper()
	file, err := conn.Create(name)
	must(t, err)
	up := &sftpE2EUpload{t: t, file: file}
	t.Cleanup(func() { _ = file.Close() })
	return up
}

func (u *sftpE2EUpload) write(text string) {
	u.t.Helper()
	_, err := u.file.Write([]byte(text))
	must(u.t, err)
	u.text += text
}

func TestSFTPE2EQuiet(t *testing.T) {
	host, port, keys := sftpE2EServer(t)
	quietFor(t, 3*time.Second)
	restFor(t, 10*time.Minute)
	ctx := context.Background()
	const name = "quiet.md"
	// fresh starts on an empty server, and empties it when the subtest ends: each
	// one leaves a claim on purpose, which the next start would settle and report.
	fresh := func(t *testing.T) (*sftpSource, *sftpConn) {
		t.Helper()
		src := sftpE2EQuietSource(t, host, port, keys)
		sftpE2EClean(t, src)
		t.Cleanup(func() { sftpE2EClean(t, src) })
		return src, sftpE2EConn(t, src)
	}
	// take begins a start and claims what it lists.
	take := func(t *testing.T, src *sftpSource, start sourceStart) (sourceLease, []sourceEntry, error) {
		t.Helper()
		lease, err := src.Begin(ctx, start)
		must(t, err)
		entries := sftpClaimRead(t, src)
		lost, err := src.Claim(ctx, lease, entries)
		if err == nil && len(lost) != 0 {
			t.Fatalf("Claim lost %+v", lost)
		}
		return lease, entries, err
	}
	onServer := func(t *testing.T, conn *sftpConn, path string) string {
		t.Helper()
		conn.allow(1 << 20)
		return sftpPublishRead(t, conn, path)
	}

	t.Run("an upload that writes all the time is not taken", func(t *testing.T) {
		src, conn := fresh(t)
		up := sftpE2EOpen(t, conn, "/prompts/"+name)
		up.write("part 0\n")
		stop, stopped := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(stopped)
			for i := 1; ; i++ {
				select {
				case <-stop:
					return
				case <-time.After(300 * time.Millisecond):
					part := fmt.Sprintf("part %d\n", i)
					if _, err := up.file.Write([]byte(part)); err != nil {
						return
					}
					up.text += part
				}
			}
		}()
		_, _, err := take(t, src, sourceStart{Token: "q1", Instance: "one"})
		close(stop)
		<-stopped
		if !errors.Is(err, errSFTPBeingWritten) {
			t.Fatalf("Claim = %v, want %v", err, errSFTPBeingWritten)
		}
		must(t, up.file.Close())
		if got := onServer(t, conn, "/prompts/"+name); got != up.text || !strings.HasPrefix(up.text, "part 0\npart 1\n") {
			t.Fatalf("the prompt holds %q after the upload, want %q", got, up.text)
		}
		if names := sftpE2EQuietNames(t, conn, sftpClaimPath("one", "q1", "e2e", "")); names != "" {
			t.Fatalf("the claim of q1 holds %q: a prompt that was written to was moved", names)
		}
		// Quiet for longer than sftpQuiet and a second: the next start takes all of it.
		time.Sleep(sftpQuiet + 2*time.Second)
		_, entries, err := take(t, src, sourceStart{Token: "q2", Instance: "one"})
		must(t, err)
		if len(entries) != 1 || onServer(t, conn, sftpClaimPath("one", "q2", "e2e", name)) != up.text {
			t.Fatalf("the next start took %+v, want the whole text %q", entries, up.text)
		}
	})

	t.Run("a complete upload from just now is taken after the wait", func(t *testing.T) {
		src, conn := fresh(t)
		up := sftpE2EOpen(t, conn, "/prompts/"+name)
		up.write("all of it\n")
		must(t, up.file.Close())
		began := time.Now()
		_, entries, err := take(t, src, sourceStart{Token: "q3", Instance: "one"})
		must(t, err)
		if waited := time.Since(began); waited < sftpQuiet {
			t.Fatalf("the start took the prompt after %s, before it had waited %s", waited, sftpQuiet)
		}
		if len(entries) != 1 || onServer(t, conn, sftpClaimPath("one", "q3", "e2e", name)) != "all of it\n" {
			t.Fatalf("took %+v", entries)
		}
	})

	// stalled makes the claim of an upload that stopped for longer than
	// sftpQuiet, with its handle open. Its first part ran, and the file has not
	// rested, so its Finish marks it, and the next Begin keeps it without a report.
	stalled := func(t *testing.T) (*sftpSource, *sftpConn, *sftpE2EUpload, sourceStart) {
		src, conn := fresh(t)
		up := sftpE2EOpen(t, conn, "/prompts/"+name)
		up.write("first part\n")
		time.Sleep(sftpQuiet + 2*time.Second)
		lease, entries, err := take(t, src, sourceStart{Token: "s1", Instance: "one"})
		must(t, err)
		if len(entries) != 1 || onServer(t, conn, sftpClaimPath("one", "s1", "e2e", name)) != "first part\n" {
			t.Fatalf("took %+v: the part was not claimed", entries)
		}
		wantLeft(t, src.Finish(ctx, lease, true, entries))
		start := sftpClaimRanAt(0, "s2", "one", "s1", name+"="+up.text)
		lease, err = src.Begin(ctx, start)
		must(t, err)
		sftpClaimWantList(t, src, "")
		wantLeft(t, src.Finish(ctx, lease, false, nil))
		if got := onServer(t, conn, sftpClaimPath("one", "s1", "e2e", name+sftpRanMark)); got != "first part\n" {
			t.Fatalf("the claim of s1 holds %q after its start, want the first part", got)
		}
		return src, conn, up, start
	}
	// settle is the next Begin, and what it must have done with the claim of s1.
	settle := func(t *testing.T, src *sftpSource, conn *sftpConn, start sourceStart, want string) {
		t.Helper()
		_, err := src.Begin(ctx, start)
		must(t, err)
		if got := onServer(t, conn, "/prompts/"+name); got != want {
			t.Fatalf("the prompts folder holds %q, want %q", got, want)
		}
		if names := sftpE2EQuietNames(t, conn, sftpClaimPath("one", "s1", "e2e", "")); names != "" {
			t.Fatalf("the claim of s1 still holds %q", names)
		}
		if names := sftpE2EQuietNames(t, conn, "/prompts/.nightagent/replaced/s1"); names != "" {
			t.Fatalf("something was kept aside: %q", names)
		}
	}

	t.Run("the rest of a stalled upload goes back with its whole text", func(t *testing.T) {
		src, conn, up, start := stalled(t)
		up.write("the rest\n")
		// put -p: the time of the file says that nothing happened lately.
		must(t, conn.Chtimes(sftpClaimPath("one", "s1", "e2e", name+sftpRanMark), time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)))
		must(t, up.file.Close())
		settle(t, src, conn, start, "first part\nthe rest\n")
	})

	t.Run("a newer text of a name that ran goes back", func(t *testing.T) {
		src, conn, _, start := stalled(t)
		// The claimed file is now another text than the one that ran, and the time is old.
		newer := "a newer and longer text of the same prompt\n"
		claim := sftpClaimPath("one", "s1", "e2e", name+sftpRanMark)
		file, err := conn.Create(claim)
		must(t, err)
		_, err = file.Write([]byte(newer))
		must(t, err)
		must(t, file.Close())
		must(t, conn.Chtimes(claim, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)))
		settle(t, src, conn, start, newer)
	})
}

// sftpE2EQuietNames lists a folder that may not exist: then nothing is in it.
func sftpE2EQuietNames(t *testing.T, conn *sftpConn, dir string) string {
	t.Helper()
	infos, err := conn.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	must(t, err)
	names := make([]string, 0, len(infos))
	for _, info := range infos {
		names = append(names, info.Name())
	}
	return strings.Join(names, " ")
}
