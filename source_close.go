package main

import (
	"context"
	"errors"
	"fmt"
	"os"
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

func sameSourceCloser(a, b sourceCloser) bool {
	kind := reflect.TypeOf(a)
	return kind == reflect.TypeOf(b) && kind.Comparable() && a == b
}

// closeSources closes each source within sourceCloseLimit and returns what
// did not close. The text of a failure is the source's own short one.
func closeSources(list []sourceCloser) error {
	var failed []error
	for _, closer := range list {
		ctx, cancel := context.WithTimeout(context.Background(), sourceCloseLimit)
		if err := closer.Close(ctx); err != nil {
			failed = append(failed, err)
		}
		cancel()
	}
	err := errors.Join(failed...)
	if err != nil {
		// There is no log event for it: the run goes on and the sockets are closed.
		_, _ = fmt.Fprintln(os.Stderr, "NightAgent: a source did not close:", oneLine(err.Error()))
	}
	return err
}

// closeAllSources closes every source of the engine, for its end. It takes
// no lock of the engine.
func (e *engine) closeAllSources() error {
	return closeSources(replacedSources(e.currentSources(), &sourceSet{}))
}
