package main

import (
	"context"
	"path"
	"strings"
	"testing"

	"github.com/pkg/sftp"
)

// sftpProbeResolver is a server that resolves links: RealPath gives the name
// that a path leads to. The server of the tests resolves nothing by itself.
type sftpProbeResolver struct {
	sftp.FileLister
	links map[string]string
}

func (r sftpProbeResolver) RealPath(name string) (string, error) {
	name = path.Clean(name)
	for from, to := range r.links {
		if name == from || strings.HasPrefix(name, from+"/") {
			return to + strings.TrimPrefix(name, from), nil
		}
	}
	return name, nil
}

// sftpProbeResolve must run before the source connects.
func sftpProbeResolve(server *sftpTestServer, links map[string]string) {
	server.handlers.FileList = sftpProbeResolver{FileLister: server.handlers.FileList, links: links}
}

// sftpProbeDenied is a server that refuses one kind of request.
type sftpProbeDenied struct {
	sftp.FileCmder
	method string
}

func (d sftpProbeDenied) Filecmd(request *sftp.Request) error {
	if request.Method == d.method {
		return sftp.ErrSSHFxPermissionDenied
	}
	return d.FileCmder.Filecmd(request)
}

// sftpProbeNoRename makes a server without posix-rename for one test.
func sftpProbeNoRename(t *testing.T) {
	t.Helper()
	must(t, sftp.SetSFTPExtensions("hardlink@openssh.com"))
	t.Cleanup(func() {
		must(t, sftp.SetSFTPExtensions("hardlink@openssh.com", "posix-rename@openssh.com", "statvfs@openssh.com"))
	})
}

func sftpProbeChecks(health sourceHealth) string {
	names := make([]string, 0, len(health.Checks))
	for _, check := range health.Checks {
		name := check.Name
		if !check.OK {
			name += "!"
		}
		names = append(names, name)
	}
	return strings.Join(names, " ")
}

func TestSFTPProbeWritesAndCleansUp(t *testing.T) {
	src, conn, _ := sftpPublishSource(t, nil)
	must(t, conn.Mkdir("/prompts"))
	health := src.Check(context.Background())
	if !health.OK || sftpProbeChecks(health) != "connect host key sign in folder write outputs" || len(health.Warnings) != 0 {
		t.Fatalf("health = %+v, want all checks good without a warning", health)
	}
	for _, dir := range []string{"/prompts/.nightagent/tmp", "/answers/.nightagent/tmp"} {
		if names := sftpTestNames(t, conn, dir); names != "" {
			t.Fatalf("%s holds %q after the check", dir, names)
		}
	}
	// A prompt is never touched and never listed.
	if names := sftpTestNames(t, conn, "/prompts"); names != ".nightagent" {
		t.Fatalf("/prompts holds %q", names)
	}
}

func TestSFTPProbeWithoutAnAnswersFolderChecksWriteOnly(t *testing.T) {
	src, conn, _ := sftpPublishSource(t, func(config *sourceConfig) { config.Fields["outputs"] = "" })
	must(t, conn.Mkdir("/prompts"))
	health := src.Check(context.Background())
	if !health.OK || sftpProbeChecks(health) != "connect host key sign in folder write" {
		t.Fatalf("health = %+v", health)
	}
}

func TestSFTPProbeOfASourceInUseTakesAWriteConnection(t *testing.T) {
	src, conn, _ := sftpPublishSource(t, nil)
	must(t, conn.Mkdir("/prompts"))
	if _, err := src.List(context.Background()); err != nil { // starts the pool
		t.Fatal(err)
	}
	health := src.Check(context.Background())
	if !health.OK || sftpProbeChecks(health) != "connect host key sign in folder write outputs" {
		t.Fatalf("health = %+v", health)
	}
	if state := src.PoolState(); state.Write.Idle != 1 || state.Write.InUse != 0 {
		t.Fatalf("the write connection was not used or not given back: %+v", state.Write)
	}
}

func TestSFTPProbeWarnsAboutAServerWithoutAtomicRename(t *testing.T) {
	sftpProbeNoRename(t)
	src, conn, _ := sftpPublishSource(t, nil)
	must(t, conn.Mkdir("/prompts"))
	health := src.Check(context.Background())
	if !health.OK || len(health.Warnings) != 1 || !strings.Contains(health.Warnings[0], "posix-rename@openssh.com") || !strings.Contains(health.Warnings[0], "one NightAgent only") {
		t.Fatalf("health = %+v, want the warning", health)
	}
}

func TestSFTPProbeInAtomicModeFailsWithoutAtomicRename(t *testing.T) {
	sftpProbeNoRename(t)
	src, conn, _ := sftpPublishSource(t, func(config *sourceConfig) { config.Fields["claim_mode"] = sftpClaimAtomic })
	must(t, conn.Mkdir("/prompts"))
	health := src.Check(context.Background())
	if health.OK || sftpProbeChecks(health) != "connect host key sign in folder write!" || !strings.Contains(health.Checks[4].Detail, "posix-rename@openssh.com") {
		t.Fatalf("health = %+v, want the write check failed", health)
	}
}

func TestSFTPProbeReportsAServerThatRefusesToRename(t *testing.T) {
	src, conn, server := sftpPublishSource(t, nil)
	must(t, conn.Mkdir("/prompts"))
	server.handlers.FileCmd = sftpProbeDenied{FileCmder: server.handlers.FileCmd, method: "Rename"}
	health := src.Check(context.Background())
	if health.OK || sftpProbeChecks(health) != "connect host key sign in folder write!" || !strings.Contains(health.Checks[4].Detail, "renamed") {
		t.Fatalf("health = %+v, want a failed write check that names the rename", health)
	}
	// The test file is removed also after the failure.
	if names := sftpTestNames(t, conn, "/prompts/.nightagent/tmp"); names != "" {
		t.Fatalf("the test folder holds %q", names)
	}
}

func TestSFTPProbeFindsAnAlias(t *testing.T) {
	src, conn, server := sftpPublishSource(t, func(config *sourceConfig) { config.Fields["outputs"] = "/alias" })
	sftpProbeResolve(server, map[string]string{"/alias": "/prompts"})
	must(t, conn.Mkdir("/prompts"))
	must(t, conn.Mkdir("/alias"))
	health := src.Check(context.Background())
	if health.OK || sftpProbeChecks(health) != "connect host key sign in folder write outputs!" || !strings.Contains(health.Checks[5].Detail, "same place") {
		t.Fatalf("health = %+v, want the outputs check failed", health)
	}
}

func TestSFTPProbeOfAReadOnlySourceWritesNothing(t *testing.T) {
	src, conn, _ := sftpPublishSource(t, func(config *sourceConfig) {
		config.ReadOnly, config.Snapshot, config.Fields["outputs"] = true, "keep", ""
	})
	must(t, conn.Mkdir("/prompts"))
	health := src.Check(context.Background())
	if !health.OK || sftpProbeChecks(health) != "connect host key sign in folder" {
		t.Fatalf("health = %+v", health)
	}
	if names := sftpTestNames(t, conn, "/prompts"); names != "" {
		t.Fatalf("/prompts holds %q", names)
	}
}

// The write check and a put go by one rule for the mode of a file: where every
// put fails the check fails too, with the same reason.
func TestSFTPProbeAgreesWithAPutAboutTheMode(t *testing.T) {
	for _, test := range []struct {
		answer error
		good   bool
	}{{sftp.ErrSSHFxOpUnsupported, true}, {sftp.ErrSSHFxPermissionDenied, false}, {sftp.ErrSSHFxFailure, false}} {
		server, keyFile, hooks := startSFTPWriteServer(t)
		src := sftpWriteSource(t, server, keyFile, nil)
		hooks.set(func(op, _ string) error {
			if op == "Setstat" {
				return test.answer
			}
			return nil
		}, nil)
		health := src.Check(context.Background())
		err := src.Put(context.Background(), "a.md", []byte("new"), true)
		if health.OK != test.good || (err == nil) != test.good {
			t.Fatalf("%v: the check is good: %v, the put = %v, want both %v", test.answer, health.OK, err, test.good)
		}
		if !test.good && (!strings.Contains(health.Checks[4].Detail, "cannot be set") || !strings.Contains(err.Error(), "cannot be set")) {
			t.Fatalf("%v: check %q, put %v, want the mode named in both", test.answer, health.Checks[4].Detail, err)
		}
		if left := hooks.temps(t); len(left) != 0 {
			t.Fatalf("%v: temp files are left: %v", test.answer, left)
		}
	}
}
