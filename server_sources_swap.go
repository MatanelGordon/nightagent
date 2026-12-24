package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// Two prompts that change places can each need the name of the other, so there
// is no single step for it. No prompt is ever in the inbox under the name, or
// with the files, of the other:
//
//  1. The plan is written to a new hidden folder swapPrefix<instance>-<n>.
//  2. Both prompts and their files are renamed into it, each prompt before its
//     files, and compared with the listed versions.
//  3. The plan is marked as decided.
//  4. Both get their new names, each prompt after its files.
//
// After a crash the next listing or start of the same instance puts what is
// still in the folder back, or forward once it was decided.
const (
	swapPrefix   = ".nightagent-swap-"
	swapPlanName = "plan.json"
)

var (
	errSwapHeld    = newScheduleError(http.StatusConflict, "prompt_held", "A start or another NightAgent has one of these prompts now, so they cannot change places. Try again later.")
	errSwapChanged = newScheduleError(http.StatusConflict, "prompt_changed", "A prompt changed while the two changed places. Load them again.")
	errSwapTaken   = newScheduleError(http.StatusConflict, "name_taken", "Another prompt got one of these names meanwhile. Load them again. One that is missing waits in a hidden folder of the inbox until its name is free.")
)

type swapPlan struct {
	Decided bool       `json:"decided"`
	Moves   []swapMove `json:"moves"`
}

type swapMove struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Files bool   `json:"files"` // The files folder goes with the prompt.
}

// swapStep is called after each change that a swap makes. Tests stop there.
var swapStep = func(string) {}

func stagedPrompt(dir string, i int) string { return filepath.Join(dir, strconv.Itoa(i)+".md") }
func stagedFiles(dir string, i int) string  { return filepath.Join(dir, strconv.Itoa(i)+".files") }

func writeSwapPlan(dir string, plan swapPlan) error {
	raw, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	return sharedSync(atomic(filepath.Join(dir, swapPlanName), raw, 0600))
}

func (e *engine) swapSourcePrompts(ctx context.Context, src source, folder *folderSource, first, second string) error {
	pattern := regexp.MustCompile(defaults()["chains"]["pattern"].(string))
	newFirst, newSecond, err := swappedNames(pattern, first, second)
	if err != nil {
		return err
	}
	entries, err := src.List(ctx)
	if err != nil {
		return err
	}
	found := make([]sourceEntry, 0, 2)
	for _, name := range []string{first, second} {
		at := slices.IndexFunc(entries, func(entry sourceEntry) bool { return entry.Name == name })
		if at < 0 {
			return wrongInput{fmt.Errorf("%s is not a waiting prompt", name)}
		}
		found = append(found, entries[at])
	}
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	instance, err := sourceInstance(s)
	if err != nil {
		return err
	}
	e.enqueueMu.Lock() // The check of the new names and their use belong together.
	defer e.enqueueMu.Unlock()
	return folder.swapListed(ctx, instance, found[0], found[1], newFirst, newSecond)
}

// swapListed gives two listed prompts the names newFirst and newSecond.
func (f *folderSource) swapListed(ctx context.Context, instance string, first, second sourceEntry, newFirst, newSecond string) error {
	lock, err := lockFile(filepath.Join(f.inbox, ".nightagent-claim.lock"))
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errSwapHeld
	}
	if err != nil {
		return f.explain("write to", err)
	}
	defer closeFolderLock(lock)
	holds, err := f.foreignHolds(ctx, "") // No instance, so its own claims count too.
	if err != nil {
		return err
	}
	listed := []sourceEntry{first, second}
	plan := swapPlan{Moves: []swapMove{{From: first.Name, To: newFirst}, {From: second.Name, To: newSecond}}}
	for i := range plan.Moves {
		move := &plan.Moves[i]
		if _, held := holds[move.From]; held {
			return errSwapHeld
		}
		if err = f.swapVersion(filepath.Join(f.inbox, move.From), listed[i]); err != nil {
			return err
		}
		if move.To != first.Name && move.To != second.Name {
			if err = mustNotExist(filepath.Join(f.inbox, move.To)); err != nil {
				return err
			}
		}
		if move.Files, err = f.swapsFiles(*move, first.Name, second.Name); err != nil {
			return err
		}
	}
	if newFirst == first.Name && newSecond == second.Name {
		return nil // Both have the same number.
	}
	dir, err := os.MkdirTemp(f.inbox, swapPrefix+instanceName(instance)+"-*")
	if err != nil {
		return err
	}
	if err = writeSwapPlan(dir, plan); err != nil {
		return errors.Join(err, os.RemoveAll(dir)) // Nothing was moved yet.
	}
	swapStep("plan")
	err = f.stageSwap(dir, plan, listed)
	if err == nil {
		err = ctx.Err()
	}
	var unsynced error
	if err == nil {
		plan.Decided = true
		if err = writeSwapPlan(dir, plan); errors.Is(err, errUnsynced) { // Decided for everyone who reads it.
			unsynced, err = err, nil
		}
	}
	if err != nil {
		_, backErr := f.settleSwap(dir)
		if errors.Is(backErr, errAsideNewer) {
			return errors.Join(errSwapTaken, err, backErr)
		}
		return errors.Join(err, backErr)
	}
	swapStep("decided")
	asPlanned, err := f.settleSwap(dir)
	if err == nil && !asPlanned || errors.Is(err, errAsideNewer) {
		return errors.Join(errSwapTaken, err)
	}
	if err != nil {
		return err
	}
	if err = errors.Join(unsynced, sharedSync(syncFolder(f.inbox))); err != nil {
		return &leftBehindError{fmt.Errorf("the new order is there, but may not survive a power loss: %w", err)}
	}
	return nil
}

func (f *folderSource) swapVersion(path string, listed sourceEntry) error {
	err := f.isListed(path, listed)
	if errors.Is(err, errRenameChanged) {
		return errSwapChanged
	}
	return err
}

// swapsFiles says whether the files folder goes with a prompt. A folder that a
// third waiting file shares stays, and none goes to a name that is in use.
func (f *folderSource) swapsFiles(move swapMove, first, second string) (bool, error) {
	from, to := filesFolder(move.From), filesFolder(move.To)
	if to != filesFolder(first) && to != filesFolder(second) {
		if err := mustNotExist(filepath.Join(f.inbox, to)); err != nil {
			return false, err
		}
	}
	info, err := os.Lstat(filepath.Join(f.inbox, from))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, wrongInput{errors.New("prompt files must be a real folder")}
	}
	if other, err := filesSharer(f.inbox, move.From, first, second); err != nil || other != "" {
		return false, err
	}
	other, err := filesSharer(f.inbox, move.To, first, second)
	if err != nil {
		return false, err
	}
	if other != "" {
		return false, wrongInput{fmt.Errorf("%s would share the files folder %s", other, to)}
	}
	return true, nil
}

// stageSwap takes both prompts out of the inbox. What was moved is what counts:
// a program that does not know the lock can replace a prompt until then.
func (f *folderSource) stageSwap(dir string, plan swapPlan, listed []sourceEntry) error {
	for i, move := range plan.Moves {
		if err := os.Rename(filepath.Join(f.inbox, move.From), stagedPrompt(dir, i)); errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: %s", errPromptGone, move.From)
		} else if err != nil {
			return err
		}
		swapStep("prompt aside")
		if err := f.swapVersion(stagedPrompt(dir, i), listed[i]); err != nil {
			return err
		}
		if !move.Files {
			continue
		}
		if err := os.Rename(filepath.Join(f.inbox, filesFolder(move.From)), stagedFiles(dir, i)); err != nil {
			return err
		}
		swapStep("files aside")
	}
	return nil
}

// settleSwap gives the prompts in a swap folder their names: the new ones when
// the plan was decided, and otherwise the old ones. A prompt whose name was taken
// meanwhile goes back to its old name, or waits in the folder until one is free.
// asPlanned is false after that.
func (f *folderSource) settleSwap(dir string) (asPlanned bool, err error) {
	var plan swapPlan
	raw, err := os.ReadFile(filepath.Join(dir, swapPlanName))
	if errors.Is(err, fs.ErrNotExist) { // The plan comes before any prompt.
		return true, os.RemoveAll(dir)
	}
	if err == nil {
		err = json.Unmarshal(raw, &plan)
	}
	for _, move := range plan.Moves {
		if !safeName(move.From) || !safeName(move.To) {
			err = errors.New("it names no prompt")
		}
	}
	if err != nil {
		return false, fmt.Errorf("the plan in %s is damaged, so its prompts stay there: %w", dir, err)
	}
	asPlanned = true
	for i, move := range plan.Moves {
		name := move.From
		if plan.Decided {
			name = move.To
		}
		placeErr := f.placeSwapped(dir, i, name)
		if errors.Is(placeErr, errAsideNewer) && plan.Decided {
			asPlanned = false
			// Files that got the new name before a crash are not here to go back.
			if _, filesErr := os.Lstat(stagedFiles(dir, i)); !move.Files || filesErr == nil {
				placeErr = f.placeSwapped(dir, i, move.From)
			}
		}
		if placeErr != nil {
			err = errors.Join(err, fmt.Errorf("%s waits in %s: %w", move.From, dir, placeErr))
		}
	}
	if err != nil {
		return false, err
	}
	return asPlanned, os.RemoveAll(dir)
}

// placeSwapped moves one prompt of a swap folder into the inbox, after its
// files and never over something. One that is there already is fine.
func (f *folderSource) placeSwapped(dir string, i int, name string) error {
	from, to := stagedPrompt(dir, i), filepath.Join(f.inbox, name)
	moved, err := os.Lstat(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	here, err := os.Lstat(to)
	if err == nil {
		if os.SameFile(here, moved) { // A crash came between the link and the removal below.
			return os.Remove(from)
		}
		return errAsideNewer
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	staged, files := stagedFiles(dir, i), filepath.Join(f.inbox, filesFolder(name))
	withFiles := false
	if _, err = os.Lstat(staged); err == nil {
		if err = renameFree(staged, files); err != nil {
			return err
		}
		withFiles = true
		swapStep("files placed")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	err = linkPrompt(from, to)
	if err == nil {
		swapStep("prompt linked")
		if err = os.Remove(from); err != nil {
			return err // It has its name, so its files stay with it.
		}
	} else if errors.Is(err, fs.ErrExist) {
		err = errAsideNewer
	} else {
		err = renameFree(from, to) // The share has no hard links.
	}
	if err != nil {
		if withFiles {
			err = errors.Join(err, os.Rename(files, staged))
		}
		return err
	}
	swapStep("prompt placed")
	return nil
}

// settleSwaps ends the swaps of this instance that a crash cut off. The caller
// holds the lock of the inbox, so none of them is still going on.
func (f *folderSource) settleSwaps(ctx context.Context, instance string) error {
	entries, err := os.ReadDir(f.inbox)
	if err != nil {
		return f.explain("read", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), swapPrefix+instanceName(instance)+"-") {
			continue
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if _, err = f.settleSwap(filepath.Join(f.inbox, entry.Name())); err != nil && !errors.Is(err, errAsideNewer) {
			return err
		}
	}
	return nil
}

// settleListedSwaps is settleSwaps for a listing, which has no lock yet. Not every
// source has starts that would do it. While the lock is taken, its holder settles
// them or is the swap itself.
func (f *folderSource) settleListedSwaps(ctx context.Context, entries []fs.DirEntry) (settled bool, err error) {
	if f.config.ReadOnly || f.s == nil || !slices.ContainsFunc(entries, func(entry fs.DirEntry) bool {
		return entry.IsDir() && strings.HasPrefix(entry.Name(), swapPrefix)
	}) {
		return false, nil
	}
	instance, err := sourceInstance(f.s)
	if err != nil {
		return false, err
	}
	lock, err := lockFile(filepath.Join(f.inbox, ".nightagent-claim.lock"))
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	if err != nil {
		return false, f.explain("write to", err)
	}
	defer closeFolderLock(lock)
	return true, f.settleSwaps(ctx, instance)
}
