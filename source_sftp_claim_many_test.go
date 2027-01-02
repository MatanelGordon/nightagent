package main

import (
	"context"
	"fmt"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/pkg/sftp"
)

// listed answers the listings of these folders, each with its entries.
func (s *sftpClaimServer) listed(folders map[string][]os.FileInfo) {
	s.answerListing(func(folder string) sftp.ListerAt {
		if infos, ok := folders[folder]; ok {
			return sftpHostileInfos(infos)
		}
		return nil
	})
}

// A server can list a claim folder, or a file in it, many times. Each is looked at
// once, or a few names would take the whole time of a start.
func TestSFTPClaimListedTwiceIsSettledOnce(t *testing.T) {
	ctx := context.Background()
	big := strings.Repeat("b", 2*sftpSettleSmall)
	const instance = "/prompts/.nightagent/claims/one"
	// questions counts what Begin asks about the claim when each is listed so often.
	questions := func(t *testing.T, folders, files int) int {
		t.Helper()
		server := startSFTPClaimServer(t)
		server.put(t, "1a-big.md", big)
		sftpClaimStart(t, server.source(t, nil), "night", "one")
		listed := map[string][]os.FileInfo{}
		for range folders {
			listed[instance] = append(listed[instance], sftpHostileInfo{name: "night.drop", mode: os.ModeDir | 0o755})
		}
		for range files {
			listed[instance+"/night.drop"] = append(listed[instance+"/night.drop"], sftpHostileInfo{name: "1a-big.md", size: int64(len(big)), mode: 0o644})
		}
		server.listed(listed)
		asked := 0
		server.onLook(func(_, name string) error {
			if strings.HasPrefix(name, instance+"/night.drop") {
				asked++
			}
			return nil
		})
		_, err := server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", "1a-big.md="+big))
		server.onLook(nil)
		server.answerListing(nil)
		must(t, err)
		server.wantFiles(t)
		return asked
	}
	once := questions(t, 1, 1)
	if got := questions(t, 5, 1); got != once {
		t.Errorf("a folder that is listed 5 times takes %d questions, want %d", got, once)
	}
	if got := questions(t, 1, 5); got != once {
		t.Errorf("a file that is listed 5 times takes %d questions, want %d", got, once)
	}
}

// One Begin looks at a limited number of claim folders. The next one goes on, so
// a long list of them gets shorter and never fails the source for good.
func TestSFTPClaimBeginLimitsTheFolders(t *testing.T) {
	const more = 3
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	var want []string
	server.do(t, func(conn *sftpConn) {
		for i := range sftpClaimFoldersMost + more {
			name := fmt.Sprintf("1a-%03d.md", i)
			claim := sftpClaimPath("one", fmt.Sprintf("night%03d", i), "drop", name)
			must(t, conn.MkdirAll(path.Dir(claim)))
			sftpTestPut(t, conn, claim, "x")
			want = append(want, "/prompts/"+name+"=x")
		}
	})
	src := server.source(t, nil)
	lease, err := src.Begin(ctx, sourceStart{Token: "next", Instance: "one"})
	must(t, err)
	entries, err := src.List(ctx)
	must(t, err)
	var held []string
	for _, entry := range entries {
		if entry.Held {
			held = append(held, entry.Name+" claim_kept")
		}
	}
	if len(held) != more {
		t.Fatalf("%d claims are left after the first Begin, want %d", len(held), more)
	}
	wantLeft(t, src.Finish(ctx, lease, true, nil), held...)
	_, err = src.Begin(ctx, sourceStart{Token: "later", Instance: "one"})
	must(t, err)
	server.wantFiles(t, want...)
}

// The same for the files, also in the middle of a folder. The large ones that were
// found before the limit are settled all the same.
func TestSFTPClaimBeginLimitsTheFiles(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	big := strings.Repeat("b", 2*sftpSettleSmall)
	claim := func(token, name string) string { return sftpClaimPath("one", token, "drop", name) }
	server.do(t, func(conn *sftpConn) {
		for _, file := range [][2]string{{claim("alpha", "1a-big.md"), big}, {claim("beta", "1b-two.md"), "2"}, {claim("beta", "1c-three.md"), "3"}, {claim("gamma", "1d-four.md"), "4"}} {
			must(t, conn.MkdirAll(path.Dir(file[0])))
			sftpTestPut(t, conn, file[0], file[1])
		}
	})
	folder := func(name string) os.FileInfo { return sftpHostileInfo{name: name, mode: os.ModeDir | 0o755} }
	file := func(name string, size int) os.FileInfo {
		return sftpHostileInfo{name: name, size: int64(size), mode: 0o644}
	}
	alpha := []os.FileInfo{file("1a-big.md", len(big))}
	for len(alpha) < sftpClaimFilesMost-1 { // which leaves room for one more
		alpha = append(alpha, file(fmt.Sprintf(".%05d", len(alpha)), 1))
	}
	server.listed(map[string][]os.FileInfo{
		"/prompts/.nightagent/claims/one":   {folder("alpha.drop"), folder("beta.drop"), folder("gamma.drop")},
		path.Dir(claim("alpha", "1a-x.md")): alpha,
		path.Dir(claim("beta", "1a-x.md")):  {file("1b-two.md", 1), file("1c-three.md", 1)},
	})
	src := server.source(t, nil)
	lease, err := src.Begin(ctx, sftpClaimRan("next", "one", "alpha", "1a-big.md="+big))
	server.answerListing(nil)
	must(t, err)
	server.wantFiles(t, "/prompts/1b-two.md=2", claim("beta", "1c-three.md")+"=3", claim("gamma", "1d-four.md")+"=4")
	sftpClaimWantList(t, src, "1b-two.md 1c-three.md* 1d-four.md*")
	wantLeft(t, src.Finish(ctx, lease, true, nil), "1c-three.md claim_kept", "1d-four.md claim_kept")
	_, err = src.Begin(ctx, sourceStart{Token: "later", Instance: "one"})
	must(t, err)
	server.wantFiles(t, "/prompts/1b-two.md=2", "/prompts/1c-three.md=3", "/prompts/1d-four.md=4")
}
