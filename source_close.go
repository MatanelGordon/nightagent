package main

import (
	"context"
	"errors"
	"reflect"
	"time"
)

// sourceCloser is a source that keeps something open between its calls, such
// as the connections of an SFTP source. The engine closes it when the settings
// replace or remove the source, and when it stops.
type sourceCloser interface {
	Close(context.Context) error
}

// sourceCloseLimit is how long the end of one source may take. A server that
// hangs cannot make it longer: what is still open then is left to the closed
// sockets.
const sourceCloseLimit = 5 * time.Second

// replacedSources returns the sources of previous that next no longer uses and
// that have something to close.
func replacedSources(previous, next *sourceSet) []sourceCloser {
	var replaced []sourceCloser
	for _, old := range previous.list {
		closer, ok := baseSource(old).(sourceCloser)
		if !ok {
			continue
		}
		kept := false
		for _, current := range next.list {
			if other, ok := baseSource(current).(sourceCloser); ok && sameSourceCloser(closer, other) {
				kept = true
				break
			}
		}
		if !kept {
			replaced = append(replaced, closer)
		}
	}
	return replaced
}

// sourceCloseSharer is a source that may share what its Close ends with the
// source it replaced: two with the same closeOwner close the same thing.
type sourceCloseSharer interface {
	closeOwner() any
}

func sameSourceCloser(a, b sourceCloser) bool {
	if first, ok := a.(sourceCloseSharer); ok {
		if second, ok := b.(sourceCloseSharer); ok {
			return first.closeOwner() == second.closeOwner()
		}
	}
	kind := reflect.TypeOf(a)
	return kind == reflect.TypeOf(b) && kind.Comparable() && a == b
}

// closeSources closes each source within sourceCloseLimit and returns what
// did not close. The text of a failure is the source's own short one. It
// writes nothing itself: the caller reports the error.
func closeSources(list []sourceCloser) error {
	var failed []error
	for _, closer := range list {
		ctx, cancel := context.WithTimeout(context.Background(), sourceCloseLimit)
		if err := closer.Close(ctx); err != nil {
			failed = append(failed, err)
		}
		cancel()
	}
	return errors.Join(failed...)
}

// stoppedMessage is the message of the last record of a clean stop. It names
// a source that did not close, as one line without what the log scrubs and
// cut like the state of a pool.
func stoppedMessage(closeErr error) string {
	if closeErr == nil {
		return "NightAgent stopped"
	}
	return "NightAgent stopped; a source did not close: " + sftpPoolScrub(closeErr)
}

// closeAllSources closes every source of the engine, for its end. It takes
// no lock of the engine.
func (e *engine) closeAllSources() error {
	return closeSources(replacedSources(e.currentSources(), &sourceSet{}))
}
