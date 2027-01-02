package main

import (
	"context"
	"fmt"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// sftpKeyFresh is how old a read of the key file may be, when a dial that came
// later takes its result: a key that was replaced is read again.
const sftpKeyFresh = 5 * time.Second

// sftpReadSigner is what reads the key: sftpSigner, and a hook in the tests.
var sftpReadSigner = sftpSigner

// sftpKeyClock is the clock of the reads; the tests move it.
var sftpKeyClock = time.Now

// sftpKeyRead is one read of a key file that is under way.
type sftpKeyRead struct {
	started time.Time
	done    chan struct{} // closed when the read ended; signer and err are set by then
	signer  ssh.Signer
	err     error
}

// sftpKeyReads are the reads under way, one per source and key file. A file on
// a drive that hangs blocks the goroutine of its read for as long as the drive
// hangs, and Go cannot end it. So a dial that finds a read under way waits for
// it within its own time and starts none: at most one goroutine per source
// and key file is stuck, not one per dial.
var sftpKeyReads = struct {
	sync.Mutex
	reading map[string]*sftpKeyRead
}{reading: map[string]*sftpKeyRead{}}

// sftpSharedSigner reads the key of a target within the time of ctx. A key
// that comes from a variable needs no goroutine. One from a file is read by
// one goroutine at a time, and a dial that arrives meanwhile waits for that
// read. Its result is used when the read began at most sftpKeyFresh before the
// dial arrived; otherwise the dial reads again.
func sftpSharedSigner(ctx context.Context, target sftpTarget) (ssh.Signer, error) {
	if target.KeyFile == "" {
		// The variable is read at once, and the errors are those of the settings.
		sftpKeyReads.Lock()
		read := sftpReadSigner
		sftpKeyReads.Unlock()
		return read(target.ID, target.KeyFile, target.KeyEnv)
	}
	key := target.ID + "\x00" + target.KeyFile
	arrived := sftpKeyClock()
	// A read that is too old to use ends within this loop, because it removes
	// itself from the list when it ends, and the next round starts a new one.
	for range 3 {
		sftpKeyReads.Lock()
		current := sftpKeyReads.reading[key]
		if current == nil {
			current = &sftpKeyRead{started: sftpKeyClock(), done: make(chan struct{})}
			sftpKeyReads.reading[key] = current
			go sftpRunKeyRead(key, current, sftpReadSigner, target)
		}
		sftpKeyReads.Unlock()
		select {
		case <-current.done:
		case <-ctx.Done():
			return nil, fmt.Errorf("sources.%s: the private key was not read in time: %w", target.ID, ctx.Err())
		}
		if !current.started.Before(arrived.Add(-sftpKeyFresh)) {
			return current.signer, current.err
		}
	}
	return nil, fmt.Errorf("sources.%s: the private key file is read again and again", target.ID)
}

// sftpRunKeyRead is the goroutine of one read. It ends when the read ends.
func sftpRunKeyRead(key string, read *sftpKeyRead, reader func(id, keyFile, keyEnv string) (ssh.Signer, error), target sftpTarget) {
	read.signer, read.err = reader(target.ID, target.KeyFile, target.KeyEnv)
	sftpKeyReads.Lock()
	if sftpKeyReads.reading[key] == read {
		delete(sftpKeyReads.reading, key)
	}
	sftpKeyReads.Unlock()
	close(read.done)
}
