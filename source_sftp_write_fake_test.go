// U1 owns this file: the writable SFTP source of the tests.

package main

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// sftpWriteSource opens a source that may write to /prompts on the test
// server. change, when it is not nil, changes the settings first.
func sftpWriteSource(t *testing.T, server *sftpTestServer, keyFile string, change func(*sourceConfig)) *sftpSource {
	t.Helper()
	host, port, err := net.SplitHostPort(server.Address)
	must(t, err)
	number, err := strconv.Atoi(port)
	must(t, err)
	config := sourceConfig{ID: "drop", Kind: "sftp", Name: "Drop", Enabled: true, ReadOnly: false, Snapshot: "move", Timeout: 5 * time.Second, Fields: map[string]any{
		"host": host, "port": number, "user": "night", "path": "/prompts", "key_file": keyFile, "key_env": "", "outputs": "",
		"host_key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.HostKey))),
	}}
	if change != nil {
		change(&config)
	}
	opened, err := openSFTPSource(config, sourceEnv{})
	must(t, err)
	return sftpTestEnds(t, opened.(*sftpSource))
}
