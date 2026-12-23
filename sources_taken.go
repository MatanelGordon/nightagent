package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

type folderTaken struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	ChangedNS int64  `json:"changed_ns"`
	Digest    string `json:"digest"`
}

type folderLedger struct {
	Taken []folderTaken `json:"taken"`
}

type folderLease struct {
	lock   *os.File
	ledger []folderTaken
}

func (f *folderSource) claimsPrompts() bool {
	return f.config.ScheduleByName && !f.config.ReadOnly && sourceSnapshot(f.config, f.s) == "move"
}

func (f *folderSource) begin(ctx context.Context, start sourceStart) (sourceLease, error) {
	lease := sourceLease{Start: start}
	if !f.claimsPrompts() {
		f.setHeld(nil)
		return lease, nil
	}
	if err := ctx.Err(); err != nil {
		return sourceLease{}, err
	}
	lock, err := lockFile(filepath.Join(f.inbox, ".nightagent-claim.lock"))
	if err != nil {
		return sourceLease{}, fmt.Errorf("lock source inbox: %w", err)
	}
	state := &folderLease{lock: lock}
	release := true
	defer func() {
		if release {
			closeFolderLock(lock)
		}
	}()
	if err = os.MkdirAll(f.state, 0750); err != nil {
		return sourceLease{}, err
	}
	if state.ledger, err = f.readLedger(); err != nil {
		return sourceLease{}, err
	}
	kept := make([]folderTaken, 0, len(state.ledger))
	held := map[string]bool{}
	for _, taken := range state.ledger {
		if err = ctx.Err(); err != nil {
			return sourceLease{}, err
		}
		current, readErr := f.currentTaken(ctx, taken.Name)
		switch {
		case errors.Is(readErr, errPromptGone):
			continue
		case readErr != nil:
			kept = append(kept, taken)
			held[taken.Name] = true
		case !sameFolderObject(taken, current):
			continue
		default:
			removeErr := f.removePromptAndFiles(ctx, taken.Name)
			if removeErr != nil && !errors.Is(removeErr, errPromptGone) {
				kept = append(kept, taken)
				held[taken.Name] = true
			}
		}
	}
	state.ledger = kept
	if err = f.writeLedger(kept); err != nil {
		return sourceLease{}, err
	}
	f.setHeld(held)
	lease.state = state
	release = false
	return lease, nil
}

func (f *folderSource) finish(ctx context.Context, lease sourceLease, committed bool, entries []sourceEntry) []sourceLeft {
	state, _ := lease.state.(*folderLease)
	if state == nil {
		return nil
	}
	defer closeFolderLock(state.lock)
	if !committed {
		f.setHeld(nil)
		return nil
	}
	ledger := append([]folderTaken(nil), state.ledger...)
	left := make([]sourceLeft, 0)
	for _, entry := range entries {
		taken := takenFromEntry(entry)
		current, err := f.currentTaken(ctx, entry.Name)
		switch {
		case errors.Is(err, errPromptGone):
			continue
		case err != nil:
			ledger = appendLedger(ledger, taken)
			left = append(left, sourceLeft{Name: entry.Name, Why: "unreadable", Err: err})
		case !sameFolderObject(taken, current):
			left = append(left, sourceLeft{Name: entry.Name, Why: "changed", Err: errors.New("the prompt changed after the run took it")})
		default:
			if err = f.removePromptAndFiles(ctx, entry.Name); err != nil && !errors.Is(err, errPromptGone) {
				ledger = appendLedger(ledger, taken)
				left = append(left, sourceLeft{Name: entry.Name, Why: "not_removed", Err: err})
			}
		}
	}
	if err := f.writeLedger(ledger); err != nil {
		for _, taken := range ledger {
			left = append(left, sourceLeft{Name: taken.Name, Why: "claim_kept", Err: err})
		}
	}
	held := map[string]bool{}
	for _, taken := range ledger {
		held[taken.Name] = true
	}
	f.setHeld(held)
	return left
}

func (f *folderSource) currentTaken(ctx context.Context, name string) (folderTaken, error) {
	_, entry, err := f.Read(ctx, sourceEntry{Name: name})
	if err != nil {
		return folderTaken{}, err
	}
	return takenFromEntry(entry), nil
}

func takenFromEntry(entry sourceEntry) folderTaken {
	return folderTaken{Name: entry.Name, Size: entry.Size, ChangedNS: entry.Changed.UnixNano(), Digest: entry.Digest}
}

func sameFolderObject(want, current folderTaken) bool {
	return want.Name == current.Name && want.Size == current.Size && want.ChangedNS == current.ChangedNS && want.Digest != "" && want.Digest == current.Digest
}

func appendLedger(items []folderTaken, taken folderTaken) []folderTaken {
	for i := range items {
		if items[i].Name == taken.Name {
			items[i] = taken
			return items
		}
	}
	return append(items, taken)
}

func (f *folderSource) ledgerPath() string { return filepath.Join(f.state, "taken.json") }

func (f *folderSource) readLedger() ([]folderTaken, error) {
	raw, err := os.ReadFile(f.ledgerPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ledger folderLedger
	if err = json.Unmarshal(raw, &ledger); err != nil {
		return nil, fmt.Errorf("read source ledger: %w", err)
	}
	for _, taken := range ledger.Taken {
		if !safeName(taken.Name) || taken.Digest == "" {
			return nil, errors.New("read source ledger: invalid taken prompt")
		}
	}
	return ledger.Taken, nil
}

func (f *folderSource) writeLedger(taken []folderTaken) error {
	raw, err := json.MarshalIndent(folderLedger{Taken: taken}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return atomic(f.ledgerPath(), raw, 0600)
}

func (f *folderSource) setHeld(held map[string]bool) {
	if held == nil {
		held = map[string]bool{}
	}
	f.mu.Lock()
	f.held = held
	f.mu.Unlock()
}

func closeFolderLock(lock *os.File) {
	held, heldErr := lock.Stat()
	current, currentErr := os.Stat(lock.Name())
	if heldErr == nil && currentErr == nil && os.SameFile(held, current) {
		_ = os.Remove(lock.Name())
	}
	_ = lock.Close()
}
