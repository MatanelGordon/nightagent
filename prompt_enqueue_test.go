package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// heldContext waits the first time enqueuePrompt asks it anything, until the
// test lets it go on, so the test can take e.mu in the middle of the storage step.
type heldContext struct {
	context.Context
	once    sync.Once
	reached chan struct{}
	release chan struct{}
}

func newHeldContext() *heldContext {
	return &heldContext{Context: context.Background(), reached: make(chan struct{}), release: make(chan struct{})}
}

func (c *heldContext) hold() { c.once.Do(func() { close(c.reached); <-c.release }) }
func (c *heldContext) Err() error {
	c.hold()
	return c.Context.Err()
}
func (c *heldContext) Done() <-chan struct{} {
	c.hold()
	return c.Context.Done()
}

// TestEnqueuePromptInbox: the contract of enqueuePrompt, as every body must
// keep it, for the inbox.
func TestEnqueuePromptInbox(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	inbox := s.folder("inbox")
	raw := []byte("\uFEFF---\r\nmodel: m\r\n---\r\nBack \x00 in the inbox  \r\n")
	ctx := context.Background()
	noTemporary := func(t *testing.T) {
		t.Helper()
		if left, _ := filepath.Glob(filepath.Join(inbox, ".nightagent-*")); len(left) > 0 {
			t.Errorf("temporary files stayed: %v", left)
		}
	}
	t.Run("puts", func(t *testing.T) {
		must(t, e.enqueuePrompt(ctx, "", "1a-back.md", raw, "", false))
		b, err := os.ReadFile(filepath.Join(inbox, "1a-back.md"))
		must(t, err)
		info, err := os.Stat(filepath.Join(inbox, "1a-back.md"))
		must(t, err)
		if string(b) != string(raw) || info.Mode().Perm() != 0640 {
			t.Errorf("the inbox has %q with mode %v", b, info.Mode())
		}
		items, err := scanPrompts(s, inbox)
		must(t, err)
		if len(items) != 1 || items[0].Name != "1a-back.md" || items[0].Issue != "" {
			t.Errorf("the next start finds %+v", items)
		}
		noTemporary(t)
	})
	t.Run("taken", func(t *testing.T) {
		for name, want := range map[string]error{"1a-back.md": fs.ErrExist, "01a-other.md": errPositionTaken} {
			if err := e.enqueuePrompt(ctx, "", name, []byte("Other"), "", false); !errors.Is(err, want) {
				t.Errorf("%s gave %v, want %v", name, err, want)
			}
		}
		write(t, filepath.Join(inbox, "notes.txt"), "Not a prompt")
		if err := e.enqueuePrompt(ctx, "", "notes.txt", []byte("Other"), "", false); !errors.As(err, &wrongInput{}) {
			t.Errorf("a name that is no prompt gave %v", err)
		}
		if b, _ := os.ReadFile(filepath.Join(inbox, "1a-back.md")); string(b) != string(raw) {
			t.Errorf("a refused prompt replaced the one in the inbox: %q", b)
		}
		must(t, e.enqueuePrompt(ctx, "", "2a-next.md", []byte("Next"), "", false))
		must(t, e.enqueuePrompt(ctx, "", "1b-other.md", []byte("Other chain"), "", false))
		noTemporary(t)
	})
	t.Run("wrong name", func(t *testing.T) {
		for _, name := range []string{"", "../1a-up.md", ".1a-hidden.md", "1a-a/b.md", "1a-x.txt", "a-no-number.md", "99999999999999999999a-big.md"} {
			if err := e.enqueuePrompt(ctx, "", name, raw, "", false); !errors.As(err, &wrongInput{}) {
				t.Errorf("%q gave %v", name, err)
			}
		}
	})
	t.Run("source", func(t *testing.T) {
		if err := e.enqueuePrompt(ctx, "x", "3a-elsewhere.md", raw, "", false); !errors.Is(err, errSourceGone) {
			t.Errorf("an unknown source gave %v", err)
		}
		if _, err := os.Stat(filepath.Join(inbox, "3a-elsewhere.md")); !errors.Is(err, fs.ErrNotExist) {
			t.Error("a prompt for an unknown source went into the inbox")
		}
	})
	t.Run("unlocked", func(t *testing.T) {
		held := newHeldContext()
		done := make(chan error, 1)
		go func() { done <- e.enqueuePrompt(held, "", "4a-unlocked.md", raw, "", false) }()
		select {
		case <-held.reached:
		case <-time.After(5 * time.Second):
			t.Fatal("enqueuePrompt never looked at its context")
		}
		if !e.mu.TryLock() {
			close(held.release)
			t.Fatal("enqueuePrompt holds e.mu during its storage step")
		}
		close(held.release)
		select {
		case err := <-done:
			e.mu.Unlock()
			must(t, err)
		case <-time.After(5 * time.Second):
			e.mu.Unlock()
			t.Fatal("enqueuePrompt waits for e.mu during its storage step")
		}
		if b, err := os.ReadFile(filepath.Join(inbox, "4a-unlocked.md")); err != nil || string(b) != string(raw) {
			t.Errorf("the prompt is %q: %v", b, err)
		}
	})
	t.Run("canceled", func(t *testing.T) {
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if err := e.enqueuePrompt(canceled, "", "5a-late.md", raw, "", false); !errors.Is(err, context.Canceled) {
			t.Errorf("a canceled request gave %v", err)
		}
		if _, err := os.Stat(filepath.Join(inbox, "5a-late.md")); !errors.Is(err, fs.ErrNotExist) {
			t.Error("a canceled request wrote the prompt")
		}
	})
	t.Run("storage", func(t *testing.T) {
		must(t, os.RemoveAll(inbox))
		write(t, inbox, "a file in place of the inbox")
		err := e.enqueuePrompt(ctx, "", "6a-nowhere.md", raw, "", false)
		if err == nil || errors.Is(err, fs.ErrExist) || errors.Is(err, errPositionTaken) || errors.Is(err, errSourceGone) || errors.As(err, &wrongInput{}) {
			t.Errorf("an inbox that is a file gave %v", err)
		}
	})
}

// TestEnqueuePromptFolder: how this body writes into a folder. A start that
// lists the inbox while the prompt is written sees none of it, and a prompt is
// never replaced: a share without hard links refuses the write instead.
func TestEnqueuePromptFolder(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	inbox := s.folder("inbox")
	link := linkPrompt
	t.Cleanup(func() { linkPrompt = link })
	linkPrompt = func(from, to string) error {
		if items, err := scanPrompts(s, inbox); err != nil || len(items) != 0 {
			t.Errorf("a start during the write finds %+v (%v)", items, err)
		}
		return link(from, to)
	}
	must(t, e.enqueuePrompt(context.Background(), "", "1a-linked.md", []byte("Linked"), "", false))
	linkPrompt = func(from, to string) error {
		write(t, to, "Written by hand meanwhile")
		return link(from, to)
	}
	if err := e.enqueuePrompt(context.Background(), "", "1c-raced.md", []byte("Raced"), "", false); !errors.Is(err, fs.ErrExist) {
		t.Errorf("a name taken during the write gave %v", err)
	}
	noLinks := &os.LinkError{Op: "link", Err: syscall.EPERM}
	linkPrompt = func(from, to string) error { return noLinks }
	if err := e.enqueuePrompt(context.Background(), "", "1b-unlinked.md", []byte("Unlinked"), "", false); err == nil || errors.Is(err, fs.ErrExist) || !strings.Contains(err.Error(), "hard links") {
		t.Errorf("a share without hard links gave %v", err)
	}
	linkPrompt = link
	for name, want := range map[string]string{"1a-linked.md": "Linked", "1c-raced.md": "Written by hand meanwhile"} {
		if b, err := os.ReadFile(filepath.Join(inbox, name)); err != nil || string(b) != want {
			t.Errorf("%s holds %q (%v), want %q", name, b, err, want)
		}
	}
	if _, err := os.Lstat(filepath.Join(inbox, "1b-unlinked.md")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a share without hard links got the prompt another way: %v", err)
	}
	entries, err := os.ReadDir(inbox)
	must(t, err)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			t.Errorf("%s stayed in the inbox", entry.Name())
		}
	}
}

func TestEnqueuePromptWaitingNames(t *testing.T) {
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	e := idleEngine(t, s)
	for _, name := range []string{"notes.md", "merge-report.md"} {
		if err := e.enqueuePrompt(context.Background(), "", name, []byte("Waiting"), "", false); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"notes.txt", ".hidden.md", "../outside.md"} {
		if err := e.enqueuePrompt(context.Background(), "", name, []byte("Bad"), "", false); !errors.As(err, &wrongInput{}) {
			t.Errorf("%s gave %v", name, err)
		}
	}
}
