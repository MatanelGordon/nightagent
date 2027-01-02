package main

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/pkg/sftp"
)

// Each question waits for its answer, so their number decides how many prompts
// a start can claim within the time limit of the source.
func TestSFTPReadAsksFewTimes(t *testing.T) {
	server := startSFTPClaimServer(t)
	for size, most := range map[int]int{0: 1, 10 << 10: 2, 32 << 10: 3, 200 << 10: 8} {
		text := strings.Repeat("x", size)
		server.put(t, "1a-one.md", text)
		asked := 0
		server.onLook(func(method, _ string) error {
			if method == "Read" {
				asked++
			}
			return nil
		})
		body, entry, err := server.source(t, nil).Read(context.Background(), sourceEntry{Name: "1a-one.md"})
		server.onLook(nil)
		if err != nil || string(body) != text || entry.Size != int64(size) || entry.Digest != digest(body) {
			t.Fatalf("%d bytes: read %d, %+v, %v", size, len(body), entry, err)
		}
		if asked > most {
			t.Errorf("a prompt of %d bytes took %d questions, want at most %d", size, asked, most)
		}
	}
}

type sftpSizeLister struct {
	sftp.FileLister
	size int64
}

func (l sftpSizeLister) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	if !strings.HasSuffix(r.Filepath, ".md") {
		return l.FileLister.(sftp.LstatFileLister).Lstat(r)
	}
	return sftpHostileInfos{sftpHostileInfo{name: "1a-one.md", size: l.size, mode: os.FileMode(0644)}}, nil
}

// The size is the server's word. One over the 63 bits of a size is negative here.
func TestSFTPReadRefusesAnImpossibleSize(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1")
	src := server.source(t, nil)
	inner := server.list
	for _, size := range []int64{-1, -2, -1 << 63, 1<<63 - 1} {
		server.mu.Lock()
		server.list = sftpSizeLister{inner, size}
		server.mu.Unlock()
		if body, _, err := src.Read(context.Background(), sourceEntry{Name: "1a-one.md"}); err == nil || !strings.Contains(err.Error(), "is larger than") {
			t.Fatalf("size %d: read %q, %v", size, body, err)
		}
	}
}
