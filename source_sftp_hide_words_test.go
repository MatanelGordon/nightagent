package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// sftpHideTexts is what a source with this password says about a folder that
// is missing, a prompt that is gone, a prompt that cannot be read, a health
// check over the pool and over one connection, and a refused sign-in with the
// state of its pool.
func sftpHideTexts(t *testing.T, password string) map[string]string {
	t.Helper()
	public, _ := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	server.SetPassword(password)
	lister := &sftpEchoLister{inner: server.handlers.FileList}
	lister.say("no luck")
	server.handlers.FileList = lister
	ctx, texts := context.Background(), map[string]string{}
	note := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s worked", what)
		}
		texts[what] = err.Error()
	}
	last := func(health sourceHealth) string { return health.Checks[len(health.Checks)-1].Detail }

	missing := sftpTestPasswordSource(t, server, password, "/none", 5*time.Second)
	_, err := missing.List(ctx)
	note("the listing of a missing folder", err)
	_, _, err = missing.Read(ctx, sourceEntry{Name: password + ".md"})
	note("the read of a prompt that is gone", err)
	texts["the check of the pool"] = last(missing.Check(ctx))
	texts["the check over one connection"] = last(sftpTestPasswordSource(t, server, password, "/none", 5*time.Second).Check(ctx))
	failing := sftpTestPasswordSource(t, server, password, "/echo", 5*time.Second)
	_, err = failing.List(ctx)
	note("a listing that fails", err)
	_, _, err = failing.Read(ctx, sourceEntry{Name: password + ".md"})
	note("a read that fails", err)

	server.SetPassword(sftpTestPassword(t))
	refused := sftpTestPasswordSource(t, server, password, "/none", 5*time.Second)
	_, err = refused.List(ctx)
	note("a refused sign-in", err)
	if !errors.Is(err, errSFTPSignIn) {
		t.Fatalf("the refused sign-in is no such error any more: %v", err)
	}
	texts["the state of the pool"] = refused.PoolState().Read.LastError
	texts["the check after a refused sign-in"] = last(sftpTestPasswordSource(t, server, password, "/none", 5*time.Second).Check(ctx))
	return texts
}

// TestSFTPHideLeavesTheWordsOfNightAgentAlone: a password that is also the ID
// of the source, its user or a word of a sentence of NightAgent changes no
// text in which the server does not repeat it. A mask in such a sentence would
// tell the reader what the password is.
func TestSFTPHideLeavesTheWordsOfNightAgentAlone(t *testing.T) {
	captureEvents(t)
	plain := sftpHideTexts(t, "S1-plain-pass")
	for _, password := range []string{"drop", "night", "folder", "server", "read"} {
		got := sftpHideTexts(t, password)
		for what, want := range plain {
			want = strings.ReplaceAll(want, "S1-plain-pass", password) // the name of the prompt
			if got[what] != want || strings.Contains(got[what], hidden) {
				t.Errorf("password %q, %s: %q, want %q", password, what, got[what], want)
			}
		}
	}
	for what, want := range map[string]string{
		"the listing of a missing folder": "the folder cannot be listed: ",
		"a refused sign-in":               "sources.drop: sign in failed: ",
		"the state of the pool":           "sources.drop: sign in failed: ",
	} {
		if !strings.HasPrefix(plain[what], want) {
			t.Errorf("%s: %q, want it to start with %q", what, plain[what], want)
		}
	}
}

// TestSFTPHideAtTheSignIn: what a server says before or at the sign-in passes
// the same search. The words of the SSH library count as the server's, which
// this test uses: it lists the method "password" that was tried.
func TestSFTPHideAtTheSignIn(t *testing.T) {
	server := startSFTPTestServer(t, nil)
	server.SetPassword(sftpTestPassword(t))
	src := sftpTestPasswordSource(t, server, "PassWord", "/", 5*time.Second)
	_, err := src.List(context.Background())
	if want := "sources.drop: sign in failed: " + sftpHiddenText; !errors.Is(err, errSFTPSignIn) || err.Error() != want {
		t.Errorf("the refused sign-in: %v, want %q", err, want)
	}
	if got := src.PoolState().Read.LastError; got != "sources.drop: sign in failed: "+sftpHiddenText {
		t.Errorf("the state of the pool: %q", got)
	}

	password := sftpTestPassword(t)
	host, _ := sftpTestKey(t)
	target := sftpTarget{
		ID: "drop", Address: startDisconnectingServer(t, "go away, "+strings.ToUpper(password)), User: "night",
		HostKey: host, Auth: sftpAuthPassword, Password: password, Timeout: 5 * time.Second,
	}
	_, err = sftpOpen(context.Background(), target)
	var failure *sftpConnectError
	if !errors.Is(err, errSFTPNoHostKey) || !errors.As(err, &failure) || failure.step != sftpStepHostKey || !strings.HasSuffix(err.Error(), ": "+sftpHiddenText) {
		t.Errorf("a server that disconnects with the password in its text: %v", err)
	}
}

// TestSFTPHideFindsAPasswordQuotedMoreThanOnce: a server may quote its text
// before the SFTP library quotes it again. A password of backslashes alone is
// found as it is and hides no other text.
func TestSFTPHideFindsAPasswordQuotedMoreThanOnce(t *testing.T) {
	password := `S1 "q\u/ö+?~`
	text := "no entry for " + password
	for depth := range 4 {
		if err := sftpHide(errors.New(text), password); err.Error() != sftpHiddenText {
			t.Errorf("quoted %d times: the text is not left out", depth)
		}
		text = strconv.Quote(text)
	}
	for _, test := range []struct {
		text, password string
		hides          bool
	}{
		{`C:\\share is gone`, `\\`, true},
		{"no such file", `\\`, false},
		{"no such file", `S1-other\`, false},
	} {
		if got := sftpHide(errors.New(test.text), test.password).Error() == sftpHiddenText; got != test.hides {
			t.Errorf("%q with the password %q: hidden %v, want %v", test.text, test.password, got, test.hides)
		}
	}
}

// TestSFTPHideOnTheRowOfTheSource: the last error that the engine keeps for the
// row and the Prompts page has the words of NightAgent as they are, also when
// the log knows one of them as a secret.
func TestSFTPHideOnTheRowOfTheSource(t *testing.T) {
	previous := events
	t.Cleanup(func() { events = previous })
	events = newEventLog(io.Discard)
	events.secrets["drop"] = true
	server := startSFTPTestServer(t, nil)
	server.SetPassword(sftpTestPassword(t))
	e := fixKeepEngine(t, fixKeepSettings(t, filepath.Join(t.TempDir(), "nightagent.yaml"), server, `""`, "auth: password", "password: drop"))
	src := fixKeepSource(t, e)
	_, err := src.List(context.Background())
	if !errors.Is(err, errSFTPSignIn) {
		t.Fatalf("the refused sign-in: %v", err)
	}
	e.recordSourceUse(src, time.Now(), err)
	if got := e.sourceStates["drop"].LastError; got != err.Error() || !strings.HasPrefix(got, "sources.drop: sign in failed: ") {
		t.Fatalf("the last error of the row: %q, want %q", got, err)
	}
}

// TestSFTPHideInNames: a name alone can be the server's choice, whatever it is,
// so it is hidden. In the path of a claim only what the server chose is hidden:
// a mask over the claims folder would tell the password, and a person could not
// find a claim any more.
func TestSFTPHideInNames(t *testing.T) {
	const claims = "/prompts/.nightagent/claims"
	const encoded = "/prompts/claims%2Fone/.nightagent/claims"
	const nested = "/srv/.nightagent/claims/in/.nightagent/claims"
	for _, test := range []struct{ name, password, want string }{
		{sftpOwnFolder, "night", "an entry"},
		{sftpClaimsFolder, "claims", "an entry"},
		{sftpReplacedFolder, "replaced", "an entry"},
		{sftpTempFolder, "tmp", "an entry"},
		{sftpTempFolder, "night", sftpTempFolder},
		{claims, "night", claims},
		{claims + "/one/t1.drop", "night", claims + "/one/t1.drop"},
		{claims + "/one/t1.drop", "prompts", claims + "/one/t1.drop"},
		{claims + "/one/t1.drop", "other", claims + "/one/t1.drop"},
		{claims + "/one/t1.drop", "", claims + "/one/t1.drop"},
		{claims + "/S1-pass/t1.drop", "S1-pass", claims + "/an entry"},
		{claims + "/one/S1-pass.drop", "S1-pass", claims + "/an entry"},
		{claims + "/one/night.drop", "night", claims + "/an entry"},
		{claims + "/one/t1.drop", "claims/one", claims + "/an entry"},
		{encoded + "/one/t1.drop", "claims/one", encoded + "/an entry"},
		{encoded + "/two/t1.drop", "claims/one", encoded + "/two/t1.drop"},
		{encoded, "claims/one", encoded},
		{nested + "/one/t1.drop", "srv", nested + "/one/t1.drop"},
		{nested + "/one/t1.drop", "claims/in", nested + "/one/t1.drop"},
		{nested + "/one/t1.drop", "one", nested + "/an entry"},
		{"/prompts/.nightagent/claims-S1-pass/x", "S1-pass", "an entry"},
		{"1a-S1-pass.md", "S1-pass", "an entry"},
		{"1a-one.md", "S1-pass", "1a-one.md"},
		{"1a-one.md", "", "1a-one.md"},
	} {
		if got := sftpNamed(test.name, test.password); got != test.want {
			t.Errorf("%q with the password %q is named %q, want %q", test.name, test.password, got, test.want)
		}
	}
}

// A server can name the folder of an instance like an own folder of NightAgent.
func TestSFTPHideInTheHolder(t *testing.T) {
	claim := sftpClaimed{instance: "tmp", source: "drop", folder: "/prompts/.nightagent/claims/tmp/t1.drop", named: (&sftpConn{secret: "tmp"}).named}
	if got, want := claim.holder("one", sourceConfig{ID: "drop"}), "NightAgent an entry, claim /prompts/.nightagent/claims/an entry"; got != want {
		t.Errorf("held by %q, want %q", got, want)
	}
}

// TestSFTPHideInTheLookAtFolders: an own folder of NightAgent is named where it
// has its place. The same name anywhere else can be the server's choice.
func TestSFTPHideInTheLookAtFolders(t *testing.T) {
	server := startSFTPClaimServer(t)
	for number, test := range []struct{ password, folder, want string }{
		{"night", ".nightagent", ".nightagent"},
		{"claims", ".nightagent/claims", "claims"},
		{"replaced", ".nightagent/replaced", "replaced"},
		{"tmp", ".nightagent/tmp", "tmp"},
		{"night", ".nightagent/night", "an entry"},
		{"tmp", ".nightagent/claims/tmp", "an entry"},
		{"claims", ".nightagent/claims/claims", "an entry"},
		{"claims", ".nightagent/claims/one/claims", "an entry"},
		{"tmp", "tmp", "an entry"},
		{"claims", "results/claims", "an entry"},
		{"night", "results/.nightagent", "an entry"},
		{"other", ".nightagent/claims/tmp", "tmp"},
	} {
		root := fmt.Sprintf("/prompts/%d", number)
		names, full := strings.Split(test.folder, "/"), path.Join(root, test.folder)
		server.do(t, func(conn *sftpConn) {
			must(t, conn.MkdirAll(path.Dir(full)))
			sftpTestPut(t, conn, full, "a file")
			conn.secret = test.password
			look := func(answer error, text string) {
				t.Helper()
				server.onLook(func(method, name string) error {
					if method == "Lstat" && name == full {
						return answer
					}
					return nil
				})
				_, err := sftpLookFolders(conn, root, names...)
				for what, err := range map[string]error{"sftpLookFolders": err, "sftpCheckFolders": sftpCheckFolders(conn, root, names...)} {
					if err == nil || !strings.HasPrefix(err.Error(), text) {
						t.Errorf("%s of %s with the password %q: %v, want %q", what, test.folder, test.password, err, text)
					}
					if err != nil && test.want == "an entry" && sftpHolds(err.Error(), test.password) {
						t.Errorf("%s of %s tells the password %q: %v", what, test.folder, test.password, err)
					}
				}
			}
			look(nil, test.want+": ")
			look(sftp.ErrSSHFxPermissionDenied, "the folder "+test.want+" cannot be looked at: ")
			server.onLook(nil)
		})
	}
}
