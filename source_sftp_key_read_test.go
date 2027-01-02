package main

import (
	"context"
	"errors"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// sftpKeyReadHook replaces the reader of the key file and the clock for one
// test. It changes them under the lock that the reads use, and puts them back.
func sftpKeyReadHook(t *testing.T, reader func(id, keyFile, keyEnv string) (ssh.Signer, error), clock func() time.Time) {
	t.Helper()
	sftpKeyReads.Lock()
	before, beforeClock := sftpReadSigner, sftpKeyClock
	sftpReadSigner = reader
	if clock != nil {
		sftpKeyClock = clock
	}
	sftpKeyReads.Unlock()
	t.Cleanup(func() {
		sftpKeyReads.Lock()
		sftpReadSigner, sftpKeyClock = before, beforeClock
		sftpKeyReads.Unlock()
	})
}

func sftpKeyReadsUnderWay() int {
	sftpKeyReads.Lock()
	defer sftpKeyReads.Unlock()
	return len(sftpKeyReads.reading)
}

func sftpKeyReadSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, private := sftpTestKey(t)
	signer, err := ssh.ParsePrivateKey(private)
	must(t, err)
	return signer
}

func TestSFTPKeyReadIsSharedWhileItHangs(t *testing.T) {
	signer := sftpKeyReadSigner(t)
	var calls syncatomic.Int32
	release, exited := make(chan struct{}), make(chan struct{})
	sftpKeyReadHook(t, func(string, string, string) (ssh.Signer, error) {
		if calls.Add(1) == 1 {
			defer close(exited)
			<-release // the drive does not answer
		}
		return signer, nil
	}, nil)
	target := sftpTarget{ID: "hung", KeyFile: "/keys/hung"}
	var group sync.WaitGroup
	errs := make(chan error, 100)
	for range 100 {
		group.Add(1)
		go func() {
			defer group.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
			defer cancel()
			_, err := sftpSharedSigner(ctx, target)
			errs <- err
		}()
	}
	group.Wait()
	close(errs)
	for err := range errs {
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("a dial ended with %v, want its own time to end it", err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d reads were started for 100 dials, want one", n)
	}
	close(release)
	<-exited
	deadline := time.Now().Add(5 * time.Second)
	for sftpKeyReadsUnderWay() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the read is still listed after it ended")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// The drive is back: the next dial reads again and gets the key.
	got, err := sftpSharedSigner(context.Background(), target)
	if err != nil || got == nil || calls.Load() != 2 {
		t.Fatalf("after the drive is back: %v, %v, %d reads", got, err, calls.Load())
	}
}

func TestSFTPKeyReadGivesEveryWaiterTheResult(t *testing.T) {
	signer := sftpKeyReadSigner(t)
	var calls syncatomic.Int32
	release := make(chan struct{})
	sftpKeyReadHook(t, func(string, string, string) (ssh.Signer, error) {
		calls.Add(1)
		<-release
		return signer, nil
	}, nil)
	target := sftpTarget{ID: "slow", KeyFile: "/keys/slow"}
	var group sync.WaitGroup
	got := make(chan ssh.Signer, 20)
	for range 20 {
		group.Add(1)
		go func() {
			defer group.Done()
			result, err := sftpSharedSigner(context.Background(), target)
			if err != nil {
				t.Error(err)
			}
			got <- result
		}()
	}
	for calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // the others arrive and wait
	close(release)
	group.Wait()
	close(got)
	for result := range got {
		if result != signer {
			t.Fatal("a waiter got another key than the one that was read")
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d reads for 20 dials, want one", n)
	}
}

func TestSFTPKeyReadDoesNotUseAResultThatIsTooOld(t *testing.T) {
	signer := sftpKeyReadSigner(t)
	var calls syncatomic.Int32
	var offset syncatomic.Int64 // seconds added to the clock
	release := make(chan struct{})
	sftpKeyReadHook(t, func(string, string, string) (ssh.Signer, error) {
		calls.Add(1)
		<-release
		return signer, nil
	}, func() time.Time { return time.Now().Add(time.Duration(offset.Load()) * time.Second) })
	target := sftpTarget{ID: "old", KeyFile: "/keys/old"}
	first := make(chan error, 1)
	go func() { _, err := sftpSharedSigner(context.Background(), target); first <- err }()
	for calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	offset.Store(6) // the second dial arrives 6 s after the read began
	second := make(chan error, 1)
	go func() { _, err := sftpSharedSigner(context.Background(), target); second <- err }()
	time.Sleep(50 * time.Millisecond)
	close(release)
	if err := errors.Join(<-first, <-second); err != nil {
		t.Fatal(err)
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("%d reads, want the late dial to read again (2)", n)
	}
}

func TestSFTPKeyReadOfAVariableStartsNoGoroutine(t *testing.T) {
	_, private := sftpTestKey(t)
	t.Setenv("NIGHTAGENT_TEST_SFTP_KEY", string(private))
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // a read that waited for a goroutine would end with this
	signer, err := sftpSharedSigner(ctx, sftpTarget{ID: "env", KeyEnv: "NIGHTAGENT_TEST_SFTP_KEY"})
	if err != nil || signer == nil {
		t.Fatalf("signer = %v, error = %v", signer, err)
	}
	if n := sftpKeyReadsUnderWay(); n != 0 {
		t.Fatalf("%d reads are listed", n)
	}
}

func TestSFTPKeyReadOfAFileAndItsErrors(t *testing.T) {
	_, private := sftpTestKey(t)
	file := sftpTestKeyFile(t, private)
	signer, err := sftpSharedSigner(context.Background(), sftpTarget{ID: "file", KeyFile: file})
	if err != nil || signer == nil {
		t.Fatalf("signer = %v, error = %v", signer, err)
	}
	_, err = sftpSharedSigner(context.Background(), sftpTarget{ID: "file", KeyFile: file + ".missing"})
	if !errors.Is(err, errSFTPKeyRead) {
		t.Fatalf("a missing key file gave %v, want %v", err, errSFTPKeyRead)
	}
	if _, err = sftpSharedSigner(context.Background(), sftpTarget{ID: "none"}); err == nil {
		t.Fatal("a target without a key was accepted")
	}
}
