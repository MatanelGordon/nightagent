package main

import (
	"context"
	"fmt"
	"path/filepath"
	"time"
)

// A prompt that ran is removed from the inbox of its source, so that inbox must
// not be a folder of NightAgent or of another source, not even through a link.

type sourcePath struct{ id, key, path string }

func sourcePaths(config sourceConfig, s *settings) []sourcePath {
	if config.Kind != "folder" || config.ID == defaultSourceID {
		return nil
	}
	inbox, _ := folderInbox(config, s)
	paths := []sourcePath{{config.ID, "inbox", inbox}}
	if outputs := folderOutputs(config, s); outputs != "" {
		paths = append(paths, sourcePath{config.ID, "outputs", outputs})
	}
	return paths
}

// validateFolderSources compares each folder source with NightAgent's own
// folders and with the sources before it.
func (s *settings) validateFolderSources() error {
	for i, config := range s.sources {
		if err := s.folderSourceApart(config, s.sources[:i], resolvedInTime); err != nil {
			return err
		}
	}
	return nil
}

// folderSourceApart checks that the folders of a source are apart from those of
// NightAgent, from those of the others, and from each other. It compares them as
// written and with links resolved.
func (s *settings) folderSourceApart(config sourceConfig, others []sourceConfig, resolve func(string) string) error {
	own := sourcePaths(config, s)
	if len(own) == 0 {
		return nil
	}
	real := map[string]string{}
	overlap := func(a, b string) bool {
		if pathsOverlap(a, b) {
			return true
		}
		for _, path := range []string{a, b} {
			if real[path] == "" {
				real[path] = path
				if absolute, err := filepath.Abs(path); err == nil {
					real[path] = resolve(absolute)
				}
			}
		}
		return pathsOverlap(real[a], real[b])
	}
	keys := append([]string{"scheduled", "logs"}, shareFolders...)
	if s.str("folders", "context") != "" {
		keys = append(keys, "context")
	}
	// NightAgent marks the default folder only when no source is in or around it,
	// so an old settings file is not refused here.
	if projectsFolderChosen(s) || projectsFolderMarked(s) {
		keys = append(keys, "projects")
	}
	for _, item := range own {
		for _, key := range keys {
			if overlap(item.path, s.folder(key)) {
				return fmt.Errorf("sources.%s.%s must be separate from folders.%s", item.id, item.key, key)
			}
		}
	}
	for _, config := range others {
		for _, other := range sourcePaths(config, s) {
			for _, item := range own {
				if other.id != item.id && overlap(item.path, other.path) {
					return fmt.Errorf("sources.%s.%s must be separate from sources.%s.%s", item.id, item.key, other.id, other.key)
				}
			}
		}
	}
	if len(own) == 2 && overlap(own[0].path, own[1].path) {
		return fmt.Errorf("sources.%s.outputs must be separate from sources.%s.inbox", config.ID, config.ID)
	}
	return nil
}

// resolvedInTime is resolvedFolder for a path that can be on a share whose
// server is gone. Then the path counts as written, so that the settings still
// load; a start checks it again before it takes a prompt.
func resolvedInTime(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var resolved string
	if folderWork.answer(ctx, "resolve "+path, func() error { resolved = resolvedFolder(path); return nil }) != nil {
		return path
	}
	return resolved
}
