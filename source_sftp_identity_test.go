package main

import (
	"context"
	"testing"
	"time"
)

// What decides about a claimed file is its text, read at the end of the claim,
// and not its name, size or time (source_claim_end.go).

func (s *sftpClaimServer) swap(t *testing.T, name, text string, shown time.Time) {
	t.Helper()
	s.do(t, func(conn *sftpConn) { sftpTestPut(t, conn, name, text) })
	s.showTime(name, shown)
}

func TestSFTPIdentityUnreadOriginalIsClaimed(t *testing.T) {
	ctx := context.Background()
	claim := sftpClaimPath("one", "night", "drop", sftpYoungName)
	for _, test := range []struct{ text, want string }{
		{"the text", ""},
		{"another text", "/prompts/1a-x.md=another text"},
	} {
		t.Run(test.text, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, sftpYoungName, "the text")
			src, lease, entries := sftpQuietBegin(t, server)
			entries[0].Copied, entries[0].Digest = true, ""
			server.swap(t, "/prompts/"+sftpYoungName, test.text, time.Now().Add(-20*time.Minute))
			lost, err := src.Claim(ctx, lease, entries)
			if err != nil || len(lost) != 0 {
				t.Fatalf("Claim lost %+v, %v", lost, err)
			}
			wantLeft(t, src.Finish(ctx, lease, true, entries))
			server.wantFiles(t, claim+"="+test.text)
			_, err = server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", "1a-x.md=the text"))
			must(t, err)
			if test.want == "" {
				server.wantFiles(t)
				return
			}
			server.wantFiles(t, test.want)
		})
	}
}
