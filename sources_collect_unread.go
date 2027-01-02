package main

import (
	"errors"
	"fmt"
)

// A prompt can change or disappear between the listing and its reading. That is
// no reason to skip the source: the copies in the chain would run, and their
// originals would stay and run again. So only its own name chain waits.

// chainsNotRead are the name chains with a prompt that could not be read, each
// with the error that names its first one. One whose copy runs from the queue and
// that is gone holds nothing back. One that still changes does: its new text may
// be a step that has to run before the others.
func (item *sourceCollection) chainsNotRead(parsed []prompt, unread map[string]error, queued func(name string) bool) map[string]error {
	chains := map[string]error{}
	for _, p := range parsed {
		reason := unread[p.Name]
		if reason == nil || chains[p.Chain] != nil {
			continue
		}
		if errors.Is(reason, errPromptGone) {
			if queued(p.Name) {
				continue
			}
			chains[p.Chain] = fmt.Errorf("%s: %w: it disappeared while the start read the folder, so the rest of its chain stays there, and the next start takes it", item.reportName(p.Name), errPromptGone)
			continue
		}
		chains[p.Chain] = fmt.Errorf("%s: %w and may still be uploaded, so its chain stays in its source, and the next start takes it", item.reportName(p.Name), errSFTPBeingWritten)
	}
	return chains
}

// reportName is the name of a prompt for an event or an error: the one of an SFTP
// server can hold its password.
func (item *sourceCollection) reportName(name string) string {
	if src, ok := baseSource(item.source).(*sftpSource); ok {
		return sftpNamed(name, src.target.Password)
	}
	return name
}

// reportText is reportName for a text that can repeat a name.
func (item *sourceCollection) reportText(text string) string {
	if src, ok := baseSource(item.source).(*sftpSource); ok {
		return sftpHide(errors.New(text), src.target.Password).Error()
	}
	return text
}

// reportError is reportName for an error that can repeat a name.
func (item *sourceCollection) reportError(err error) error {
	if src, ok := baseSource(item.source).(*sftpSource); ok {
		return sftpHide(err, src.target.Password)
	}
	return err
}

// refuseFiles skips the source for a prompt whose files cannot be used.
func (item *sourceCollection) refuseFiles(p *prompt, issue *filesError) {
	file := item.reportName(p.File)
	shown := &filesError{Why: issue.Why, Path: item.reportText(issue.Path), Limit: issue.Limit}
	noteFilesRefused(file, p.Source, shown)
	item.skip("invalid_prompt", file, fmt.Errorf("%s: its files were refused: %w", file, shown))
}

// leaveWritten notes a prompt that stays in the folder, because it or one of its
// chain could not be read.
func (item *sourceCollection) leaveWritten(entry sourceEntry, err error) {
	item.lost = append(item.lost, entry)
	item.left = append(item.left, sourceLeft{Name: item.reportName(entry.Name), Why: "being_written", Err: err})
}

// leftProblem is why a start that takes nothing left the prompts that it found.
func (item *sourceCollection) leftProblem() error {
	first := item.left[0].Err
	if more := len(item.left) - 1; more > 0 {
		return fmt.Errorf("%w (and %d more)", first, more)
	}
	return first
}

// takeQueued takes the original of a prompt whose copy runs instead, or ran in an
// earlier run that left it. Files that came beside one of these since are of no run.
// With a list that no files match, a source that has them leaves all of it alone, and
// it is a new prompt then (endedOriginals).
func (item *sourceCollection) takeQueued(entry sourceEntry, hold sourceHoldState, hasFiles bool) {
	entry.Files, entry.Copied, entry.Left = hold.files, true, hold.left
	if hold.left && hold.files == nil && hasFiles {
		entry.Files = &filesManifest{}
	}
	item.taken = append(item.taken, entry)
	item.chains = append(item.chains, "")
	if item.queued == nil {
		item.queued = map[string]sourceHoldState{}
	}
	item.queued[entry.Name] = hold
}
