package main

import (
	"context"
	"errors"
	"time"
)

// sftpConnClass says what a pooled connection is for; classes never lend to each other.
type sftpConnClass string

const (
	sftpClassRead   sftpConnClass = "read"
	sftpClassWrite  sftpConnClass = "write"
	sftpClassHealth sftpConnClass = "health"
)

// Sizes, bounds and time limits of the pool of one SFTP source.
const (
	sftpPoolReadDefault, sftpPoolReadMin, sftpPoolReadMax    = 3, 1, 8
	sftpPoolWriteDefault, sftpPoolWriteMin, sftpPoolWriteMax = 2, 1, 4
	sftpPoolHealthSize                                       = 1                // static
	sftpPoolQueueLimit                                       = 64               // waiting calls per class
	sftpPoolIdleClose                                        = 2 * time.Minute  // read/write only
	sftpPoolHealthEvery                                      = 30 * time.Second // health check and keep-alive
	sftpPoolBackoffFirst, sftpPoolBackoffMax                 = time.Second, time.Minute
	sftpPoolRefusedFirst, sftpPoolRefusedMax                 = 30 * time.Second, 10 * time.Minute
)

var (
	errSFTPPoolClosed   = errors.New("the SFTP source is closed")
	errSFTPPoolBusy     = errors.New("too many calls are waiting for a connection of the SFTP source")
	errSFTPPoolWait     = errors.New("no connection of the SFTP source became free in time")
	errSFTPPoolDown     = errors.New("the SFTP source is waiting before it connects again")
	errSFTPSessionLimit = errors.New("the server allows no further connection or session")
	errSFTPSignIn       = errors.New("the server refused the sign in")
)

// sftpPoolConn is one pooled connection; the real one is *sftpConn.
type sftpPoolConn interface {
	Close() error
	Dead() bool                     // true once the transport ended; never blocks
	Ping(ctx context.Context) error // one cheap round trip within ctx
}

// sftpDialFunc opens one connection within ctx. It must verify the pinned host key and sign in
// on EVERY call, and wrap errSFTPHostKey, errSFTPSignIn or errSFTPSessionLimit when that is the cause.
type sftpDialFunc func(ctx context.Context, class sftpConnClass) (sftpPoolConn, error)

// sftpClock is the time the pool uses; tests fake it.
type sftpClock interface {
	Now() time.Time
	After(d time.Duration) (fired <-chan time.Time, stop func())
}

// sftpPoolOptions configures a pool. Zero sizes mean the defaults; Scrub shortens and cleans error text.
type sftpPoolOptions struct {
	Dial        sftpDialFunc
	Clock       sftpClock                                          // nil: the real clock
	Read, Write int                                                // connections per class
	CallTimeout time.Duration                                      // wait in the queue + dial + fn, per call
	Health      func(ctx context.Context, conn sftpPoolConn) error // run every sftpPoolHealthEvery; nil: conn.Ping
	Scrub       func(error) string                                 // nil: err.Error() cut to 300 bytes
}

// sftpPooler is what the source uses. Do runs fn on one connection of the class, first come first served.
type sftpPooler interface {
	Do(ctx context.Context, class sftpConnClass, fn func(ctx context.Context, conn sftpPoolConn) error) error
	State() sftpPoolState                  // never blocks on I/O
	LastHealth() (at time.Time, err error) // result of the last timed health run; zero time: none yet
	Close(ctx context.Context) error       // idempotent; returns when every goroutine of the pool ended
}

// sftpPoolState is the pool on the health row: numbers and scrubbed text, never a secret.
type sftpPoolState struct {
	State  string             `json:"state"` // "idle" (nothing open yet), "ok", "limited", "down"
	Read   sftpPoolClassState `json:"read"`
	Write  sftpPoolClassState `json:"write"`
	Health sftpPoolClassState `json:"health"`
}

type sftpPoolClassState struct {
	Size         int       `json:"size"`
	InUse        int       `json:"in_use"`
	Idle         int       `json:"idle"`
	Reconnecting int       `json:"reconnecting"`
	Waiting      int       `json:"waiting"`
	LimitedTo    *int      `json:"limited_to,omitempty"` // below Size while the server refuses more, also 0; nil: not limited
	LastError    string    `json:"last_error,omitempty"`
	LastErrorAt  time.Time `json:"last_error_at,omitzero"`
	RetryAt      time.Time `json:"retry_at,omitzero"`
}

// sftpPoolSizesOf reads the pool sizes of a source; an absent field means the default.
func sftpPoolSizesOf(config sourceConfig) (read, write int) {
	read, write = sftpPoolReadDefault, sftpPoolWriteDefault
	if n, ok := config.Fields["read_connections"].(int); ok {
		read = n
	}
	if n, ok := config.Fields["write_connections"].(int); ok {
		write = n
	}
	return read, write
}
