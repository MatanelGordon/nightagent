package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// The state says how many connections a limited class has, also when that is none. A class without
// a limit says nothing of one.
func TestSFTPPoolStateSaysALimitOfNone(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{})
	s.dial.allow(1, errSFTPSignIn)
	release, held := s.hold(t, sftpClassRead)
	if err := s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing); !errors.Is(err, errSFTPSignIn) {
		t.Fatalf("the write past the limit: %v", err)
	}
	state := s.pool.State()
	write, err := json.Marshal(state.Write)
	must(t, err)
	if !strings.Contains(string(write), `"limited_to":0`) {
		t.Errorf("a class that may open nothing: %s", write)
	}
	for _, class := range []sftpPoolClassState{state.Read, state.Health} {
		if text, err := json.Marshal(class); err != nil || strings.Contains(string(text), "limited_to") {
			t.Errorf("a class without a limit: %s, %v", text, err)
		}
	}
	// A caller that keeps or changes its state does not touch the pool.
	if state.Write.LimitedTo == nil {
		t.Fatal("the write class is not limited")
	}
	*state.Write.LimitedTo = 7
	if got := sftpPoolFakeLimit(s.pool.State().Write); got != 0 {
		t.Errorf("the limit of the pool was changed from outside: %d", got)
	}
	close(release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
}
