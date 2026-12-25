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
	"time"
)

// Putting a prompt into a source for its next start. History writes through
// enqueuePrompt and nothing else. This body knows one source, folders.inbox;
// the sources feature replaces it with one for every source and keeps the
// contract (binding decision X1 of the history and sources plans).

var (
	errPositionTaken = errors.New("another prompt has this step number in its chain")
)

// linkPrompt gives the new file its name. Tests stand in for a share without hard links.
var linkPrompt = os.Link

// enqueuePrompt puts raw, unchanged, into a source under name, for its next
// start. files is a local folder copied beside it, or empty. The caller must
// NOT hold e.mu (binding decision X1). The bounded copy is staged first; the
// folder rename and prompt link are committed while enqueueMu is held. It
// never replaces a prompt or a files folder. A draft needs a name that no start
// takes; any other prompt needs one that its start takes. Errors:
//   - errors.Is(err, fs.ErrExist) when the name is taken;
//   - errors.Is(err, errPositionTaken) when another prompt has the same chain and number;
//   - errors.Is(err, errSourceGone) for a source that is unknown, disabled or read-only;
//   - errors.As(err, &wrongInput{}) for a name that is unsafe or does not match chains.pattern, or of a draft that does;
//   - errors.Is(err, errSourceUnavailable) when a remote source cannot be reached;
//   - anything else is a storage failure.
//
// It returns once the file is durable. The content is not validated here; the
// caller validates it first, and records what came of it.
// Source selection is copied under e.mu; no source I/O is done while it is held.
func (e *engine) enqueuePrompt(ctx context.Context, sourceID, name string, raw []byte, files string, draft bool) error {
	return e.enqueueTracked(ctx, sourceID, name, raw, files, draft, nil)
}

// enqueueTracked can keep the identity of a new Inbox file for rollback.
func (e *engine) enqueueTracked(ctx context.Context, sourceID, name string, raw []byte, files string, draft bool, created *folderTaken) error {
	if sourceID == "" {
		sourceID = defaultSourceID
	}
	e.mu.Lock()
	s := e.s
	src, ok := e.sourceNamed(sourceID)
	e.mu.Unlock()
	if !ok || src.Config().ReadOnly {
		return fmt.Errorf("%w: %q", errSourceGone, sourceID)
	}
	pattern := regexp.MustCompile(s.str("chains", "pattern"))
	config := src.Config()
	byName := config.ScheduleByName && !draft
	chain, order, err := inboxPosition(pattern, name, byName)
	if err == nil && draft {
		err = checkDraftName(pattern, config.ScheduleByName, name)
	}
	if err != nil {
		return err
	}
	requestCtx := ctx
	if err = requestCtx.Err(); err != nil {
		return err
	}
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err = ctx.Err(); err != nil {
		return err
	}

	e.enqueueMu.Lock()
	defer e.enqueueMu.Unlock()
	entries, err := src.List(ctx)
	if err == nil {
		err = sourceFree(src, entries, pattern, name, chain, order, byName, files != "")
	}
	if err == nil {
		if folder, ok := src.(*folderSource); ok {
			err = folder.putPrompt(ctx, name, raw, files, created)
		} else {
			err = putSourcePrompt(ctx, src, s, name, raw, files)
		}
	}
	return sourceStorageError(requestCtx, src, err)
}

func sourceFree(src source, entries []sourceEntry, pattern *regexp.Regexp, name, chain string, order int, byName, withFiles bool) error {
	if src.HasFiles(name) {
		return &fs.PathError{Op: "enqueue", Path: name, Err: fs.ErrExist}
	}
	for _, entry := range entries {
		if entry.Name == name {
			return &fs.PathError{Op: "enqueue", Path: name, Err: fs.ErrExist}
		}
		if withFiles && foldedName(filesFolder(entry.Name)) == foldedName(filesFolder(name)) {
			return &fs.PathError{Op: "enqueue", Path: filesFolder(name), Err: fs.ErrExist}
		}
		if !byName {
			continue
		}
		if otherChain, otherOrder, err := inboxPosition(pattern, entry.Name, true); err == nil && otherChain == chain && otherOrder == order {
			return fmt.Errorf("%w: %s is step %d of chain %s", errPositionTaken, entry.Name, order, chain)
		}
	}
	return nil
}

// waitingNameTaken tells a person that a waiting file has this name already.
func waitingNameTaken(name string) string {
	return "A waiting file named " + name + " already exists. Choose another name."
}

// newPromptPutter is a source that can put a new prompt with its files while
// another NightAgent does the same with the same name.
type newPromptPutter interface {
	putNewPrompt(ctx context.Context, name string, raw []byte, dir string, items []fileItem, limit int64) error
}

func putSourcePrompt(ctx context.Context, src source, s *settings, name string, raw []byte, files string) error {
	if files != "" {
		staging, err := os.MkdirTemp(s.folder("results"), ".nightagent-enqueue-files-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(staging)
		limits := limitsOf(s)
		stagedFiles := filepath.Join(staging, "files")
		manifest, err := filesWalk(files, stagedFiles, limits)
		if err != nil {
			return err
		}
		if manifest == nil {
			return &filesError{Why: "unreadable", Path: filepath.Base(files)}
		}
		items, _, err := filesList(stagedFiles, limits)
		if err != nil {
			return err
		}
		if shared, ok := src.(newPromptPutter); ok {
			return shared.putNewPrompt(ctx, name, raw, stagedFiles, items, limits.MaxBytes)
		}
		for _, item := range items {
			path, err := filesResolve(stagedFiles, item.Path)
			if err != nil {
				_ = src.RemoveFiles(ctx, name, "")
				return err
			}
			file, _, err := openRegular(path)
			if err == nil {
				err = src.PutFile(ctx, name, item.Path, file, limits.MaxBytes)
				err = errors.Join(err, file.Close())
			}
			if err != nil {
				_ = src.RemoveFiles(ctx, name, "")
				return err
			}
		}
	}
	if err := src.Put(ctx, name, raw, false); err != nil {
		if files != "" {
			_ = src.RemoveFiles(ctx, name, "")
		}
		return err
	}
	return nil
}

func sourceStorageError(requestCtx context.Context, src source, err error) error {
	if err == nil || requestCtx.Err() != nil {
		return err
	}
	var input wrongInput
	var files *filesError
	if errors.Is(err, fs.ErrExist) || errors.Is(err, errPositionTaken) || errors.Is(err, errSourceGone) || errors.As(err, &input) || errors.As(err, &files) {
		return err
	}
	kind, _ := sourceKindNamed(src.Config().Kind)
	if kind.Remote {
		return fmt.Errorf("%w: %v", errSourceUnavailable, err)
	}
	return err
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
