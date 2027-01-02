package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// A NightAgent keeps the claims of its starts in one file of the inbox, beside
// the prompts, so that another one that shares the folder sees them, also after
// a crash. Only its owner writes the file, under the lock of the inbox. The
// owner settles its claims at its next start, by its runs. Everyone else holds
// the prompts of the file, without a time limit: a clock cannot tell a slow
// night from a lost machine.
const (
	claimFilePrefix = ".nightagent-claims-"
	claimFileSuffix = ".json"
	// Two machines can see the time of one file differently: some network and
	// removable file systems keep only every second one.
	foreignTimeSlack = 2 * time.Second
)

type folderClaims struct {
	Instance string        `json:"instance"`
	Host     string        `json:"host,omitempty"` // for the person who has to find the owner
	Taken    []folderTaken `json:"taken"`
}

// claimPath is the claim file of an instance. An instance is 32 hex digits;
// anything else is replaced by its digest, so it is always one file name.
func (f *folderSource) claimPath(instance string) string {
	return filepath.Join(f.inbox, claimFilePrefix+instanceName(instance)+claimFileSuffix)
}

func instanceName(instance string) string {
	if !safeName(instance) || len(instance) > 64 {
		return digest([]byte(instance))[:32]
	}
	return instance
}

// readClaims reads a claim file. One that cannot be understood is an error: its
// prompts are not known, so the source waits as a whole instead of running one.
func readClaims(path string) (folderClaims, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return folderClaims{}, err
	}
	var claims folderClaims
	if err = json.Unmarshal(raw, &claims); err == nil {
		if claims.Instance == "" {
			err = errors.New("it names no instance")
		}
		for _, taken := range claims.Taken {
			if !safeName(taken.Name) || taken.Digest == "" {
				err = errors.New("it has an invalid prompt")
			}
		}
	}
	if err != nil {
		return folderClaims{}, fmt.Errorf("the claim file %s is damaged, so no prompt of this folder runs until it is repaired or deleted: %w", path, err)
	}
	return claims, nil
}

// readLedger returns the claims of this instance. It adds those of the ledger in
// the results folder, where earlier releases kept them.
func (f *folderSource) readLedger(instance string) ([]folderTaken, error) {
	var ledger []folderTaken
	claims, err := readClaims(f.claimPath(instance))
	if err == nil {
		ledger = claims.Taken
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	old, err := f.readOldLedger()
	if err != nil {
		return nil, err
	}
	for _, taken := range old {
		taken.Source = f.config.ID
		ledger = appendLedger(ledger, taken)
	}
	return ledger, nil
}

// writeLedger makes the claims of this instance durable, and removes the file
// when there are none. The old ledger goes only after that.
func (f *folderSource) writeLedger(instance string, taken []folderTaken) error {
	path := f.claimPath(instance)
	if len(taken) == 0 {
		err := os.Remove(path)
		if err == nil {
			err = sharedSync(syncFolder(f.inbox))
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	} else {
		host, _ := os.Hostname() // Only a help for people, so it can be missing.
		raw, err := json.MarshalIndent(folderClaims{Instance: instance, Host: host, Taken: taken}, "", "  ")
		if err != nil {
			return err
		}
		// Another account may run the other NightAgent, and has to read it.
		if err = sharedSync(atomic(path, append(raw, '\n'), 0644)); err != nil {
			return err
		}
	}
	if err := os.Remove(f.ledgerPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// sharedSync forgives a file system that has no way to sync a folder. The file
// itself was synced and renamed.
func sharedSync(err error) error {
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.ENOSYS) {
		return nil
	}
	return err
}

// foreignHolds are the waiting prompts that another NightAgent claimed, with who
// holds each. A claim is for one object, so a prompt put in its place is free.
func (f *folderSource) foreignHolds(ctx context.Context, instance string) (map[string]string, error) {
	entries, err := os.ReadDir(f.inbox)
	if err != nil {
		return nil, f.explain("read", err)
	}
	own := filepath.Base(f.claimPath(instance))
	held := map[string]string{}
	for _, entry := range entries {
		name := entry.Name()
		if name == own || !strings.HasPrefix(name, claimFilePrefix) || !strings.HasSuffix(name, claimFileSuffix) {
			continue
		}
		path := filepath.Join(f.inbox, name)
		claims, err := readClaims(path)
		if errors.Is(err, fs.ErrNotExist) { // Its owner has just finished.
			continue
		}
		if err != nil {
			return nil, err
		}
		holder := claims.Instance
		if claims.Host != "" {
			holder += " on " + claims.Host
		}
		for _, taken := range claims.Taken {
			free, err := f.isFree(ctx, taken)
			if err != nil {
				return nil, err
			}
			if !free {
				held[taken.Name] = fmt.Sprintf("NightAgent %s, claim file %s", holder, path)
			}
		}
	}
	return held, nil
}

// isFree says whether the claimed object is gone or replaced, or has other files.
// One that cannot be read, or whose files cannot, is not free.
func (f *folderSource) isFree(ctx context.Context, taken folderTaken) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	current, err := f.currentTaken(ctx, taken.Name)
	if errors.Is(err, errPromptGone) {
		return true, nil
	}
	if err != nil {
		return false, nil
	}
	apart := time.Duration(current.ChangedNS - taken.ChangedNS).Abs()
	return current.Size != taken.Size || current.Digest != taken.Digest || apart > foreignTimeSlack || !sameFilesManifest(current.Files, taken.Files), nil
}
