package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

type folderTaken struct {
	Name      string         `json:"name"`
	Size      int64          `json:"size"`
	ChangedNS int64          `json:"changed_ns"`
	Digest    string         `json:"digest"`
	Token     string         `json:"token,omitempty"`
	Files     *filesManifest `json:"files,omitempty"`
}

type folderLedger struct {
	Taken []folderTaken `json:"taken"`
}

type folderLease struct {
	lock   *os.File
	ledger []folderTaken
}

var removeTakenPromptAndFiles = func(f *folderSource, ctx context.Context, name string) error {
	return f.removePromptAndFiles(ctx, name)
}

type collectedClaimer interface {
	claimCollected(context.Context, sourceLease, []sourceEntry) ([]sourceEntry, error)
}

type collectedClaimRefresher interface {
	refreshCollected(context.Context, sourceLease, []sourceEntry) error
}

func claimCollectedSource(ctx context.Context, src source, lease sourceLease, entries []sourceEntry) ([]sourceEntry, error) {
	if durable, ok := src.(collectedClaimer); ok {
		return durable.claimCollected(ctx, lease, entries)
	}
	return src.Claim(ctx, lease, entries)
}

func refreshCollectedClaim(ctx context.Context, src source, lease sourceLease, entries []sourceEntry) error {
	if durable, ok := src.(collectedClaimRefresher); ok {
		return durable.refreshCollected(ctx, lease, entries)
	}
	return nil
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
		if !errors.Is(err, syscall.EWOULDBLOCK) { // Another NightAgent holds it: the folder is fine.
			err = f.explain("write to", err)
		}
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
		if taken.Token != "" && !start.ran(taken.Token, taken.Name) {
			continue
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
			removeErr := removeTakenPromptAndFiles(f, ctx, taken.Name)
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

func (f *folderSource) claimCollected(ctx context.Context, lease sourceLease, entries []sourceEntry) ([]sourceEntry, error) {
	state, _ := lease.state.(*folderLease)
	if state == nil {
		return f.Claim(ctx, lease, entries)
	}
	ledger := append([]folderTaken(nil), state.ledger...)
	var lost []sourceEntry
	for i := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		current, err := f.currentTaken(ctx, entries[i].Name)
		var refused *filesError
		if errors.As(err, &refused) {
			// Copying the files refuses them again, with the name of the prompt.
			err = nil
		}
		if errors.Is(err, errPromptGone) || err == nil && !sameFolderPrompt(takenFromEntry(entries[i], ""), current) {
			lost = append(lost, entries[i])
			continue
		}
		if err != nil {
			return nil, err
		}
		if entries[i].Files == nil {
			entries[i].Files = current.Files
		}
		ledger = appendLedger(ledger, takenFromEntry(entries[i], lease.Start.Token))
	}
	if err := f.writeLedger(ledger); err != nil {
		return nil, err
	}
	state.ledger = ledger
	return lost, nil
}

func (f *folderSource) refreshCollected(ctx context.Context, lease sourceLease, entries []sourceEntry) error {
	state, _ := lease.state.(*folderLease)
	if state == nil {
		return nil
	}
	ledger := append([]folderTaken(nil), state.ledger...)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		ledger = removeLedgerTaken(ledger, entry.Name, lease.Start.Token)
		ledger = appendLedger(ledger, takenFromEntry(entry, lease.Start.Token))
	}
	if err := f.writeLedger(ledger); err != nil {
		return err
	}
	state.ledger = ledger
	return nil
}

func (f *folderSource) finish(ctx context.Context, lease sourceLease, committed bool, entries []sourceEntry) []sourceLeft {
	state, _ := lease.state.(*folderLease)
	if state == nil {
		return nil
	}
	defer closeFolderLock(state.lock)
	if !committed {
		ledger := removeLedgerToken(state.ledger, lease.Start.Token)
		if err := f.writeLedger(ledger); err != nil {
			return []sourceLeft{{Why: "claim_kept", Err: err}}
		}
		f.setHeld(nil)
		return nil
	}
	ledger := append([]folderTaken(nil), state.ledger...)
	left := make([]sourceLeft, 0)
	for _, entry := range entries {
		taken, ok := findLedgerTaken(ledger, entry.Name, lease.Start.Token)
		if !ok {
			taken = takenFromEntry(entry, lease.Start.Token)
		}
		ledger = removeLedgerTaken(ledger, entry.Name, lease.Start.Token)
		current, err := f.currentTaken(ctx, entry.Name)
		// Older callers of the source contract claim through folderSource.Claim,
		// which predates the durable engine claim. They have no ledger manifest;
		// use the current one only for that compatibility path. Engine starts
		// always have a ledger entry and compare the manifest they actually took.
		if !ok && err == nil && sameFolderPrompt(taken, current) {
			taken.Files = current.Files
		}
		switch {
		case errors.Is(err, errPromptGone):
			continue
		case err != nil:
			ledger = appendLedger(ledger, taken)
			left = append(left, sourceLeft{Name: entry.Name, Why: "unreadable", Err: err})
		case !sameFolderObject(taken, current):
			left = append(left, sourceLeft{Name: entry.Name, Why: "changed", Err: errors.New("the prompt changed after the run took it")})
		default:
			if err = removeTakenPromptAndFiles(f, ctx, entry.Name); err != nil && !errors.Is(err, errPromptGone) {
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

// abandon gives back the lock of the inbox and leaves the claims in the ledger,
// as a crash would. The next start settles them.
func (f *folderSource) abandon(lease sourceLease) {
	if state, _ := lease.state.(*folderLease); state != nil {
		closeFolderLock(state.lock)
	}
}

func (f *folderSource) currentTaken(ctx context.Context, name string) (folderTaken, error) {
	_, entry, err := f.Read(ctx, sourceEntry{Name: name})
	if err != nil {
		return folderTaken{}, err
	}
	// With an error of its files, the prompt itself is still known.
	entry.Files, err = filesManifestAt(filepath.Join(f.inbox, filesFolder(name)), f.limits)
	return takenFromEntry(entry, ""), err
}

func takenFromEntry(entry sourceEntry, token string) folderTaken {
	return folderTaken{Name: entry.Name, Size: entry.Size, ChangedNS: entry.Changed.UnixNano(), Digest: entry.Digest, Token: token, Files: entry.Files}
}

func sameFolderObject(want, current folderTaken) bool {
	return sameFolderPrompt(want, current) && sameFilesManifest(want.Files, current.Files)
}

func sameFolderPrompt(want, current folderTaken) bool {
	return want.Name == current.Name && want.Size == current.Size && want.ChangedNS == current.ChangedNS && want.Digest != "" && want.Digest == current.Digest
}

func appendLedger(items []folderTaken, taken folderTaken) []folderTaken {
	for i := range items {
		if items[i].Name == taken.Name && items[i].Token == taken.Token {
			items[i] = taken
			return items
		}
	}
	return append(items, taken)
}

func findLedgerTaken(items []folderTaken, name, token string) (folderTaken, bool) {
	for _, taken := range items {
		if taken.Name == name && (taken.Token == token || taken.Token == "") {
			return taken, true
		}
	}
	return folderTaken{}, false
}

func removeLedgerTaken(items []folderTaken, name, token string) []folderTaken {
	return slices.DeleteFunc(items, func(taken folderTaken) bool {
		return taken.Name == name && (taken.Token == token || taken.Token == "")
	})
}

func removeLedgerToken(items []folderTaken, token string) []folderTaken {
	if token == "" {
		return items
	}
	return slices.DeleteFunc(items, func(taken folderTaken) bool { return taken.Token == token })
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
