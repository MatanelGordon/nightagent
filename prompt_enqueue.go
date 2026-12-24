package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Putting a prompt into a source for its next start. History writes through
// enqueuePrompt and nothing else. This body knows one source, folders.inbox;
// the sources feature replaces it with one for every source and keeps the
// contract (binding decision X1 of the history and sources plans).

var (
	errPositionTaken     = errors.New("another prompt has this step number in its chain")
	errSourceGone        = errors.New("this source is no longer configured")
	errSourceUnavailable = errors.New("this source cannot be reached now")
)

// linkPrompt gives the new file its name. Tests stand in for a share without hard links.
var linkPrompt = os.Link

// enqueuePrompt puts raw, unchanged, into a source under name, for its next
// start. files is a local folder copied beside it, or empty. The caller must
// NOT hold e.mu (binding decision X1). The bounded copy is staged first; the
// folder rename and prompt link are committed under e.mu after enqueueMu. It
// never replaces a prompt or a files folder. Errors:
//   - errors.Is(err, fs.ErrExist) when the name is taken;
//   - errors.Is(err, errPositionTaken) when another prompt has the same chain and number;
//   - errors.Is(err, errSourceGone) for a source that is unknown, disabled or read-only;
//   - errors.As(err, &wrongInput{}) for a name that is unsafe or does not match chains.pattern;
//   - errors.Is(err, errSourceUnavailable) when a remote source cannot be reached;
//   - anything else is a storage failure.
//
// It returns once the file is durable. The content is not validated here; the
// caller validates it first, and records prompt.enqueued or prompt.enqueue_failed.
// This body knows only "", folders.inbox.
func (e *engine) enqueuePrompt(ctx context.Context, sourceID, name string, raw []byte, files string) error {
	if sourceID != "" {
		return fmt.Errorf("%w: %q", errSourceGone, sourceID)
	}
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	pattern := regexp.MustCompile(s.str("chains", "pattern"))
	byName := s.flag("folders", "schedule_by_name")
	chain, order, err := inboxPosition(pattern, name, byName)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	dir := s.folder("inbox")
	stagedFiles := ""
	if files != "" {
		staging, err := os.MkdirTemp(dir, ".nightagent-enqueue-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(staging)
		stagedFiles = filepath.Join(staging, "files")
		manifest, err := filesWalk(files, stagedFiles, limitsOf(s))
		if err != nil {
			return err
		}
		if manifest == nil {
			return &filesError{Why: "unreadable", Path: filepath.Base(files)}
		}
	}

	e.enqueueMu.Lock()
	defer e.enqueueMu.Unlock()
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = inboxFree(dir, pattern, name, chain, order, byName); err != nil {
		return err
	}
	tmp, err := stageInboxPrompt(dir, raw)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	if err = ctx.Err(); err != nil {
		return err
	}
	// A plain prompt needs only the atomic link. Keep its write independent
	// of the engine, as before. A folder and prompt must appear together.
	if stagedFiles != "" {
		e.mu.Lock()
		defer e.mu.Unlock()
	}
	targetFiles := filepath.Join(dir, filesFolder(name))
	if _, statErr := os.Lstat(targetFiles); statErr == nil {
		return &fs.PathError{Op: "enqueue", Path: targetFiles, Err: fs.ErrExist}
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		return statErr
	}
	// Files never go to a folder that another waiting file maps to as well.
	if stagedFiles != "" {
		if other, err := filesSharer(dir, name); err != nil || other != "" {
			if err != nil {
				return err
			}
			return &fs.PathError{Op: "enqueue", Path: targetFiles, Err: fs.ErrExist}
		}
	}
	if stagedFiles != "" {
		if err = os.Rename(stagedFiles, targetFiles); err != nil {
			return err
		}
	}
	if err = linkPrompt(tmp, filepath.Join(dir, name)); err != nil {
		if stagedFiles != "" {
			err = errors.Join(err, os.RemoveAll(targetFiles))
		}
		if errors.Is(err, fs.ErrExist) {
			return err
		}
		return fmt.Errorf("%w; the inbox folder must support hard links, so that a prompt put back never replaces a file", err)
	}
	// A failed sync after the link must leave the visible pair intact.
	return syncFolder(dir)
}

// inboxPosition is the chain and number that a prompt name gives, or a
// wrongInput when the name cannot be a prompt.
func inboxPosition(pattern *regexp.Regexp, name string, byName bool) (string, int, error) {
	if !safeName(name) || !strings.HasSuffix(strings.ToLower(name), ".md") {
		return "", 0, wrongInput{fmt.Errorf("%q is not a file name for the inbox", name)}
	}
	if !byName {
		return "", 0, nil
	}
	m := pattern.FindStringSubmatch(name)
	if m == nil {
		return "", 0, wrongInput{fmt.Errorf("%s does not match chains.pattern", name)}
	}
	order, err := strconv.Atoi(m[1])
	if err != nil {
		return "", 0, wrongInput{fmt.Errorf("%s has no valid step number", name)}
	}
	chain := m[2]
	if chain == "" {
		chain = "default"
	}
	return chain, order, nil
}

// inboxFree checks that no file has the name and no prompt has its chain and
// number, as scanPrompts would find them.
func inboxFree(dir string, pattern *regexp.Regexp, name, chain string, order int, byName bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		other := entry.Name()
		if other == name {
			return &fs.PathError{Op: "enqueue", Path: filepath.Join(dir, name), Err: fs.ErrExist}
		}
		if !byName {
			continue
		}
		if !safeName(other) || !entry.Type().IsRegular() {
			continue
		}
		if otherChain, otherOrder, err := inboxPosition(pattern, other, true); err == nil && otherChain == chain && otherOrder == order {
			return fmt.Errorf("%w: %s is step %d of chain %s", errPositionTaken, other, order, chain)
		}
	}
	return nil
}

// stageInboxPrompt writes and syncs the bytes before the short commit.
func stageInboxPrompt(dir string, raw []byte) (string, error) {
	f, err := os.CreateTemp(dir, ".nightagent-enqueue-*.tmp")
	if err != nil {
		return "", err
	}
	err = f.Chmod(0640)
	if err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// syncFolder makes a new name in dir durable.
func syncFolder(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
