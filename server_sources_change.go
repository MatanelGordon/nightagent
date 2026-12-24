package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

var sourceChangeMu sync.Mutex

// prepareSourceClients proves that every client in a candidate settings value
// can open before the settings file is touched. reopenSources performs the
// final all-at-once swap after the write.
func prepareSourceClients(s *settings) error {
	for _, config := range s.sourceList() {
		kind, ok := sourceKindNamed(config.Kind)
		if !ok || kind.Open == nil {
			return fmt.Errorf("sources.%s.kind is unavailable: %s", config.ID, config.Kind)
		}
		opened, err := kind.Open(config, sourceEnv{Settings: s, StateDir: filepath.Join(s.folder("results"), ".sources", config.ID)})
		if err != nil {
			return fmt.Errorf("sources.%s: %w", config.ID, err)
		}
		if opened == nil {
			return fmt.Errorf("sources.%s: source client is unavailable", config.ID)
		}
	}
	return nil
}

func sourceDiskConfig(s *settings) config {
	disk := cloneConfig(s.stored)
	if !s.contextSet {
		delete(disk["folders"], "context")
	}
	return disk
}

func readSettingsBackup(path string) ([]byte, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	return b, err == nil, err
}

func restoreSettingsBackup(path string, backup []byte, existed bool, cause error) error {
	var restore error
	if existed {
		restore = atomic(path, backup, 0600)
	} else {
		restore = os.Remove(path)
		if errors.Is(restore, os.ErrNotExist) {
			restore = nil
		}
	}
	if restore != nil {
		return errors.Join(cause, fmt.Errorf("restore settings: %w", restore))
	}
	return cause
}
