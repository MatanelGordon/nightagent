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
	created   fs.FileInfo    // original hard link for draft rollback only
	Name      string         `json:"name"`
	Size      int64          `json:"size"`
	ChangedNS int64          `json:"changed_ns"`
	Digest    string         `json:"digest"`
	Token     string         `json:"token,omitempty"`
	Source    string         `json:"source,omitempty"` // the ID of the source that took it
	Files     *filesManifest `json:"files,omitempty"`
}

type folderLedger struct {
	Taken []folderTaken `json:"taken"`
}

type folderLease struct {
	lock    *os.File
	ledger  []folderTaken
	foreign map[string]string // the prompts that others hold, with who holds each
}

var removeTakenPromptAndFiles = func(f *folderSource, ctx context.Context, instance string, taken folderTaken) error {
	return f.removeTaken(ctx, instance, taken)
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

// releaseClaims gives back some claims of a lease that goes on. A source whose
// Finish ends the whole lease has an operation of its own for it.
func releaseClaims(ctx context.Context, src source, lease sourceLease, entries []sourceEntry) []sourceLeft {
	if part, ok := src.(interface {
		releasePart(context.Context, sourceLease, []sourceEntry) []sourceLeft
	}); ok {
		return part.releasePart(ctx, lease, entries)
	}
	return src.Finish(ctx, lease, false, entries)
}

func (f *folderSource) claimsPrompts() bool {
	return f.config.ScheduleByName && sourceClaims(f.config, f.s)
}

func (f *folderSource) begin(ctx context.Context, start sourceStart) (sourceLease, error) {
	lease := sourceLease{Start: start}
	// Again, because a link can be made after the source was opened.
	if err := f.s.folderSourceApart(f.config, f.s.sources, resolvedFolder); err != nil {
		return sourceLease{}, err
	}
	if !f.claimsPrompts() {
		foreign, err := f.foreignHolds(ctx, start.Instance)
		if err != nil {
			return sourceLease{}, err
		}
		f.setHeld(nil, foreign)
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
	if state.ledger, err = f.readLedger(start.Instance); err != nil {
		return sourceLease{}, err
	}
	if err = f.settleAsides(ctx, start, state.ledger); err != nil {
		return sourceLease{}, err
	}
	if err = f.settleSwaps(ctx, start.Instance); err != nil {
		return sourceLease{}, err
	}
	if state.foreign, err = f.foreignHolds(ctx, start.Instance); err != nil {
		return sourceLease{}, err
	}
	kept := make([]folderTaken, 0, len(state.ledger))
	for _, taken := range state.ledger {
		if err = ctx.Err(); err != nil {
			return sourceLease{}, err
		}
		// A source that had this folder under another ID took it. Its runs are not
		// known here, so nothing but the claim itself can be trusted.
		other := taken.Source != "" && taken.Source != f.config.ID
		if !other && !f.claimRan(start, taken) {
			continue
		}
		current, readErr := f.currentTaken(ctx, taken.Name)
		switch {
		case errors.Is(readErr, errPromptGone):
			continue
		case readErr != nil:
			kept = append(kept, taken)
		case !sameFolderObject(taken, current):
			continue
		case other:
			kept = append(kept, taken)
		case state.foreign[taken.Name] != "": // Another one claims the same object, so it is not ours to remove.
			kept = append(kept, taken)
		default:
			removeErr := removeTakenPromptAndFiles(f, ctx, start.Instance, taken)
			if removeErr != nil && !errors.Is(removeErr, errPromptGone) && !errors.Is(removeErr, errTakenChanged) {
				kept = append(kept, taken)
			}
		}
	}
	state.ledger = kept
	if err = f.writeLedger(start.Instance, kept); err != nil {
		return sourceLease{}, err
	}
	f.setHeld(kept, state.foreign)
	lease.state = state
	release = false
	return lease, nil
}

// claimRan says whether the run of a claim has the text that was claimed. The
// caller compares the file with the claim. A run of an earlier release did not
// record its texts: then its name has to do, or the claim would be held for ever.
func (f *folderSource) claimRan(start sourceStart, taken folderTaken) bool {
	return taken.Token == "" || start.claimEnd(taken.Token, taken.Name, claimText{digest: taken.Digest, rested: true}) != claimBack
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
		// Nil files of a queued original say that its copy has none, not "unknown".
		if entries[i].Files == nil && !entries[i].Copied {
			entries[i].Files = current.Files
		}
		ledger = appendLedger(ledger, f.claimOf(entries[i], lease.Start.Token))
	}
	if err := f.writeLedger(lease.Start.Instance, ledger); err != nil {
		return nil, err
	}
	state.ledger = ledger
	// The lock does not reach every machine on some network shares. Of two that
	// claim one prompt at the same moment, the one that looks last sees the other.
	foreign, err := f.foreignHolds(ctx, lease.Start.Instance)
	if err != nil {
		return nil, err
	}
	var taken []sourceEntry
	for _, entry := range entries {
		if foreign[entry.Name] != "" && !slices.ContainsFunc(lost, func(item sourceEntry) bool { return item.Name == entry.Name }) {
			taken = append(taken, entry)
		}
	}
	if len(taken) == 0 {
		return lost, nil
	}
	if left := f.releasePart(ctx, lease, taken); len(left) > 0 {
		return nil, left[0].Err
	}
	return append(lost, taken...), nil
}

// releasePart gives back these claims. The others and the lock of the inbox stay
// until the lease is finished.
func (f *folderSource) releasePart(_ context.Context, lease sourceLease, entries []sourceEntry) []sourceLeft {
	state, _ := lease.state.(*folderLease)
	if state == nil {
		return nil
	}
	ledger := append([]folderTaken(nil), state.ledger...)
	for _, entry := range entries {
		ledger = removeLedgerTaken(ledger, entry.Name, lease.Start.Token)
	}
	if err := f.writeLedger(lease.Start.Instance, ledger); err != nil {
		left := make([]sourceLeft, 0, len(entries))
		for _, entry := range entries {
			left = append(left, sourceLeft{Name: entry.Name, Why: "claim_kept", Err: err})
		}
		return left
	}
	state.ledger = ledger
	return nil
}

// claimOf is the claim of a prompt that this source takes.
func (f *folderSource) claimOf(entry sourceEntry, token string) folderTaken {
	taken := takenFromEntry(entry, token)
	taken.Source = f.config.ID
	return taken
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
		ledger = appendLedger(ledger, f.claimOf(entry, lease.Start.Token))
	}
	if err := f.writeLedger(lease.Start.Instance, ledger); err != nil {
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
		if err := f.writeLedger(lease.Start.Instance, ledger); err != nil {
			return []sourceLeft{{Why: "claim_kept", Err: err}}
		}
		f.setHeld(ledger, state.foreign)
		return nil
	}
	ledger := append([]folderTaken(nil), state.ledger...)
	left := make([]sourceLeft, 0)
	for _, entry := range entries {
		taken, ok := findLedgerTaken(ledger, entry.Name, lease.Start.Token)
		if !ok {
			taken = f.claimOf(entry, lease.Start.Token)
		}
		ledger = removeLedgerTaken(ledger, entry.Name, lease.Start.Token)
		current, err := f.currentTaken(ctx, entry.Name)
		var refused *filesError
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
		case entry.Left && (taken.Files == nil || taken.Files.Count == 0) && errors.As(err, &refused):
			// The run had no files, so this is a new prompt. Of files that it had, a lower
			// limit can be the reason, and that does not make them new.
			left = append(left, sourceLeft{Name: entry.Name, Why: "changed", Err: err})
		case err != nil:
			ledger = appendLedger(ledger, taken)
			left = append(left, sourceLeft{Name: entry.Name, Why: "unreadable", Err: err})
		case !sameFolderObject(taken, current):
			left = append(left, sourceLeft{Name: entry.Name, Why: "changed", Err: errTakenChanged})
		default:
			err = removeTakenPromptAndFiles(f, ctx, lease.Start.Instance, taken)
			if errors.Is(err, errTakenChanged) {
				left = append(left, sourceLeft{Name: entry.Name, Why: "changed", Err: err})
			} else if err != nil && !errors.Is(err, errPromptGone) {
				ledger = appendLedger(ledger, taken)
				left = append(left, sourceLeft{Name: entry.Name, Why: "not_removed", Err: err})
			}
		}
	}
	if err := f.writeLedger(lease.Start.Instance, ledger); err != nil {
		for _, taken := range ledger {
			left = append(left, sourceLeft{Name: taken.Name, Why: "claim_kept", Err: err})
		}
	}
	f.setHeld(ledger, state.foreign)
	return left
}

// abandon gives back the lock of the inbox and leaves the claims in their file,
// as a crash would. The next start of this instance settles them.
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

// ledgerPath is where earlier releases kept the claims, for this instance only.
func (f *folderSource) ledgerPath() string { return filepath.Join(f.state, "taken.json") }

func (f *folderSource) readOldLedger() ([]folderTaken, error) {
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

// setHeld remembers what the next listing shows as held: the claims of this
// instance that wait to be settled, and those of others with who holds each.
func (f *folderSource) setHeld(own []folderTaken, foreign map[string]string) {
	held := make(map[string]string, len(own)+len(foreign))
	for _, taken := range own {
		held[taken.Name] = ""
		if taken.Source != "" && taken.Source != f.config.ID {
			held[taken.Name] = fmt.Sprintf("this NightAgent for its source %s, claim files %s*", taken.Source, filepath.Join(f.inbox, claimFilePrefix))
		}
	}
	for name, holder := range foreign {
		held[name] = holder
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
