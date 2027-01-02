package main

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

// sftpPoolCalls makes calls of one class at the same moment and waits for all of them.
func sftpPoolCalls(s *sftpPoolFakeSetup, class sftpConnClass, calls int) {
	var group sync.WaitGroup
	for range calls {
		group.Add(1)
		go func() {
			defer group.Done()
			_ = s.pool.Do(context.Background(), class, sftpPoolFakeNothing) // only the sign-ins count here
		}()
	}
	group.Wait()
}

// sftpPoolHour steps through one hour, with a read and a write in every second.
func sftpPoolHour(t *testing.T, s *sftpPoolFakeSetup) {
	t.Helper()
	for range 3600 {
		s.clock.Advance(time.Second)
		s.settle(t)
		for _, class := range []sftpConnClass{sftpClassRead, sftpClassWrite} {
			_ = s.pool.Do(context.Background(), class, sftpPoolFakeNothing) // only the sign-ins count here
		}
	}
}

// With a wrong password a server sees one sign-in for each read connection at the start, then one
// after 30 s, 1, 2, 4 and 8 minutes and one every 10 minutes, however many calls there are. The
// docs quote these numbers, because a server can lock an account or block an address by them.
func TestSFTPPoolSignInsOfAWrongPasswordInTheFirstHours(t *testing.T) {
	for _, read := range []int{sftpPoolReadDefault, sftpPoolReadMax} {
		t.Run(fmt.Sprintf("%d read connections", read), func(t *testing.T) {
			s := newSFTPPoolFake(t, sftpPoolOptions{Read: read})
			noted := s.refuse(nil)
			var held []chan struct{}
			for n := range read {
				held = append(held, s.dial.holdDial(n+1))
			}
			done := make(chan struct{})
			go func() { defer close(done); sftpPoolCalls(s, sftpClassRead, 20) }()
			sftpPoolFakeWait(t, "every read connection is dialled", func() bool { return s.pool.State().Read.Reconnecting == read })
			for _, release := range held {
				close(release)
			}
			<-done
			burst := len(noted.times())
			sftpPoolHour(t, s)
			first := len(noted.times())
			sftpPoolHour(t, s)
			second := len(noted.times()) - first
			if burst != read || first != 9+read || second != 6 {
				t.Errorf("%d sign-ins at the start, %d in the first hour (want %d), %d in the next (want 6): %v", burst, first, 9+read, second, noted.times())
			}
		})
	}
}

// sftpPoolReadsBeside makes more reads while one runs on an open connection, so the class wants to
// grow. dials is how many of them sign in at the same moment; 0 leaves that to the pool.
func sftpPoolReadsBeside(t *testing.T, s *sftpPoolFakeSetup, more, dials int) {
	t.Helper()
	var held []chan struct{}
	for n := range dials {
		held = append(held, s.dial.holdDial(s.dial.count()+n+1))
	}
	err := s.pool.Do(context.Background(), sftpClassRead, func(context.Context, sftpPoolConn) error {
		ended := make(chan struct{})
		go func() { defer close(ended); sftpPoolCalls(s, sftpClassRead, more) }()
		sftpPoolFakeWait(t, "the reads sign in together", func() bool { return s.pool.State().Read.Reconnecting >= dials })
		for _, release := range held {
			close(release)
		}
		sftpPoolFakeWait(t, "the reads wait for this connection", func() bool { return s.pool.State().Read.Waiting == more })
		return nil
	})
	if err != nil {
		t.Fatalf("the read on the open connection: %v", err)
	}
}

// The password changes on the server while connections are open. As long as one of them works, a
// refused sign-in looks like a limit of the server, and each class waits on its own: after 1, 2, 4
// and 8 minutes, then every 10. So each class that wants a connection adds 9 sign-ins to the first
// hour and 6 to a later one. When the server ends them all, the waits of a wrong password count.
func TestSFTPPoolSignInsAfterThePasswordChangedUnderOpenConnections(t *testing.T) {
	read, write, health := sftpClassRead, sftpClassWrite, sftpClassHealth
	for _, test := range []struct {
		name          string
		size          int             // read connections
		ends          []sftpConnClass // whose connections the server ends
		after         int             // when, in steps of ten seconds after the change
		readAfter     int             // when the read connection ends, if not with the others
		writes        bool            // calls of the write class too
		first, second int             // sign-ins in the first hour and in the next
	}{
		{"all stay open", 3, nil, 0, 0, false, 10, 6},
		{"all stay open, 8 read connections", 8, nil, 0, 0, false, 15, 6},
		{"only a read connection stays open", 3, []sftpConnClass{write, health}, 0, 0, false, 19, 12},
		{"only a read connection stays open, 8 of them", 8, []sftpConnClass{write, health}, 0, 0, false, 24, 12},
		{"only a read connection stays open, with writes", 3, []sftpConnClass{write, health}, 0, 0, true, 28, 18},
		{"all end after a quarter of an hour", 3, []sftpConnClass{read, write, health}, 90, 0, false, 13, 6},
		{"the last one ends late in the first hour", 3, []sftpConnClass{write, health}, 0, 334, false, 23, 6},
		{"the last one ends late in the next hour", 3, []sftpConnClass{write, health}, 0, 694, false, 19, 16},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newSFTPPoolFake(t, sftpPoolOptions{Read: test.size})
			for _, class := range []sftpConnClass{read, write, health} {
				if err := s.pool.Do(context.Background(), class, sftpPoolFakeNothing); err != nil {
					t.Fatal(err)
				}
			}
			noted := s.refuse(nil)
			sftpPoolReadsBeside(t, s, test.size-1, test.size-1)
			hour := func(from int) int {
				before := len(noted.times())
				for step := from; step < from+360; step++ {
					for _, conn := range s.dial.made() {
						if step == test.after && slices.Contains(test.ends, conn.class) || test.readAfter > 0 && step == test.readAfter && conn.class == read {
							conn.dead.Store(true)
						}
					}
					if slices.Contains(test.ends, read) && step >= test.after || test.readAfter > 0 && step >= test.readAfter {
						sftpPoolCalls(s, read, 1)
					} else {
						sftpPoolReadsBeside(t, s, 1, 0)
					}
					if test.writes {
						sftpPoolCalls(s, write, 1)
					}
					s.clock.Advance(10 * time.Second)
					s.settle(t)
				}
				return len(noted.times()) - before
			}
			burst := len(noted.times())
			first, second := burst+hour(0), hour(360)
			if first != test.first || second != test.second {
				t.Errorf("%d sign-ins in the first hour, want %d; %d in the next, want %d: %v", first, test.first, second, test.second, noted.times())
			}
		})
	}
}
