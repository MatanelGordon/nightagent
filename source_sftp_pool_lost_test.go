package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/pkg/sftp"
)

// The session of a connection ends a moment before its transport does. A call that
// hears of it in that moment must not leave the connection to the next call.
func TestSFTPPoolDropsAConnectionThatACallFoundLost(t *testing.T) {
	for name, test := range map[string]struct {
		err  error
		kept int
	}{
		"no answer":         {fmt.Errorf("the folder cannot be looked at: %w", sftp.ErrSSHFxConnectionLost), 0},
		"nothing sent":      {fmt.Errorf("failed to send packet: %w", io.EOF), 0},
		"hidden":            {&sftpHiddenError{text: sftpHiddenText, err: sftp.ErrSSHFxConnectionLost}, 0},
		"another problem":   {sftp.ErrSSHFxPermissionDenied, 1},
		"no problem at all": {nil, 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSFTPPoolFake(t, sftpPoolOptions{})
			err := s.pool.Do(context.Background(), sftpClassWrite, func(context.Context, sftpPoolConn) error { return test.err })
			if !errors.Is(err, test.err) {
				t.Fatalf("the call ended with %v", err)
			}
			if idle := s.pool.State().Write.Idle; idle != test.kept || s.dial.openNow(sftpClassWrite) != test.kept {
				t.Fatalf("%d idle and %d open connections, want %d", idle, s.dial.openNow(sftpClassWrite), test.kept)
			}
		})
	}
}
