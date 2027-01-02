package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What the end of a start does with the original that an earlier run left, and with
// the files that came beside it.

// The files came after the start listed the folder. No run has them, so nothing of
// the prompt may go.
func TestSourceOriginalsNewFilesDuringTheStartStay(t *testing.T) {
	_, src := renameFolder(t)
	files := filepath.Join(src.inbox, "1a-old.files")
	must(t, os.RemoveAll(files))
	lease, err := src.Begin(t.Context(), sourceStart{Token: "one", Instance: "this"})
	must(t, err)
	_, entry, err := src.Read(t.Context(), listedPrompt(t, src))
	must(t, err)
	entry.Copied, entry.Left = true, true
	must(t, os.Mkdir(files, 0750))
	write(t, filepath.Join(files, "data.txt"), "data")
	entries := []sourceEntry{entry}
	if lost, err := src.claimCollected(t.Context(), lease, entries); err != nil || len(lost) != 0 {
		t.Fatalf("the claim lost %+v, %v", lost, err)
	}
	if left := src.Finish(t.Context(), lease, true, entries); len(left) != 1 || left[0].Why != "changed" {
		t.Fatalf("the report is %+v", left)
	}
	if !exists(filepath.Join(files, "data.txt")) || !exists(filepath.Join(src.inbox, "1a-old.md")) {
		t.Fatal("the new files or their prompt are gone")
	}
}

// The files that came beside the original cannot be used. That is a new prompt with a
// mistake, which a start names, and not one that it passes over for ever.
func TestSourceOriginalsNewFilesThatAreRefused(t *testing.T) {
	root, inbox := oldInbox(t)
	e, _ := folderClaimEngine(t, root)
	leaveInFolder(t, e, "shared", inbox)
	files := filepath.Join(inbox, "1a-x.files")
	must(t, os.Mkdir(files, 0750))
	must(t, os.Symlink("nowhere", filepath.Join(files, "link")))
	for again := range 3 {
		if ran, err := startedTexts(t, e, 0); err == nil || !strings.Contains(err.Error(), "1a-x.md") {
			t.Fatalf("start %d ran %q, %v, want an error that names the prompt", again, ran, err)
		}
	}
	if marks := originalsMarks(t, e); marks != 0 {
		t.Fatalf("%d marks stay", marks)
	}
	must(t, os.RemoveAll(files))
	originalsStart(t, e, "the text")
	wantInbox(t, inbox)
}

// A lower limit refuses the files that the run had. That does not make them new, so
// the prompt does not run again once the limit is back.
func TestSourceOriginalsNewLimitForTheSameFiles(t *testing.T) {
	_, src := renameFolder(t)
	lease, err := src.Begin(t.Context(), sourceStart{Token: "one", Instance: "this"})
	must(t, err)
	_, entry, err := src.Read(t.Context(), listedPrompt(t, src))
	must(t, err)
	entry.Files, err = filesManifestAt(filepath.Join(src.inbox, "1a-old.files"), src.limits)
	must(t, err)
	entry.Copied, entry.Left = true, true
	src.limits.MaxCount = 1
	entries := []sourceEntry{entry}
	if lost, err := src.claimCollected(t.Context(), lease, entries); err != nil || len(lost) != 0 {
		t.Fatalf("the claim lost %+v, %v", lost, err)
	}
	if left := src.Finish(t.Context(), lease, true, entries); len(left) != 1 || left[0].Why != "unreadable" {
		t.Fatalf("the report is %+v, want one that keeps the mark", left)
	}
	if !exists(filepath.Join(src.inbox, "1a-old.files", "a.txt")) || !exists(filepath.Join(src.inbox, "1a-old.md")) {
		t.Fatal("the files or their prompt are gone")
	}
}

// The copy has files, and the limit is lowered below them, after the run left the
// original or while the copy is still in the chain. The limit refuses the files of
// the original now, but they are not other ones, so the text runs once.
func TestSourceOriginalsNewLimitInABucket(t *testing.T) {
	lowers := map[string]func(*filesLimits){
		"the count": func(l *filesLimits) { l.MaxCount = 1 },
		"the bytes": func(l *filesLimits) { l.MaxBytes = 15 },
	}
	for what, lower := range lowers {
		for _, marked := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, marked %t", what, marked), func(t *testing.T) {
				fake := newFakeS3(t)
				old := time.Now().Add(-time.Hour)
				fake.putAt("team/inbox/1a-x.md", "the text", old)
				fake.putAt("team/inbox/1a-x.files/a.txt", "0123456789", old)
				fake.putAt("team/inbox/1a-x.files/b.txt", "9876543210", old)
				if marked {
					fake.putAt("team/inbox/1b-q.md", "", old) // The source is skipped, so the original stays.
				}
				s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
				src := nightS3(t, s, fake, "bucket")
				e := withSources(t, s, src)
				queueCopyOf(t, e, "bucket", "1a-x.md")
				before := src.limits
				if marked {
					originalsStart(t, e, "the text")
					if marks := originalsMarks(t, e); marks != 1 {
						t.Fatalf("the run has %d marks, want 1", marks)
					}
					fake.drop("team/inbox/1b-q.md")
					lower(&src.limits)
					originalsNothing(t, e)
				} else {
					lower(&src.limits)
					originalsStart(t, e, "the text")
				}
				if left := fake.keys("team/inbox/"); len(left) != 0 {
					t.Fatalf("the bucket has %q", left)
				}
				src.limits = before
				originalsNothing(t, e)
			})
		}
	}
}

// Files beside the only original make it a prompt that runs, also when nobody starts
// a run by hand.
func TestSourceOriginalsNewFilesAreSeenByASchedule(t *testing.T) {
	e, _, inbox := leftInInbox(t)
	files := filepath.Join(inbox, "1a-x.files")
	must(t, os.Mkdir(files, 0750))
	write(t, filepath.Join(files, "data.txt"), "data")
	if !e.scheduledByName(t.Context(), e.s) {
		t.Fatal("no start by name is made")
	}
	originalsNewFiles(t, e)
}

// The copy runs while its source is not scheduled by name for a while. Until it is
// again, no start takes the original, so an import has it as before.
func TestSourceOriginalsLeftByASourceWithoutItsSchedule(t *testing.T) {
	root, inbox := oldInbox(t)
	e, _ := folderClaimEngine(t, root)
	queueCopyOf(t, e, "shared", "1a-x.md")
	changeSource(t, e, "shared", func(config *sourceConfig) { config.ScheduleByName = false })
	originalsStart(t, e, "the text")
	wantInbox(t, inbox, "1a-x.md")
	if item := waitingOf(t, e, "shared", "1a-x.md"); item.Runs || item.Queued {
		t.Errorf("the original is listed as %+v", item)
	}
	e.mu.Lock()
	holds := len(e.sourceHolds().left)
	e.mu.Unlock()
	if holds != 0 {
		t.Errorf("%d marks count for a source that no start reads", holds)
	}
	changeSource(t, e, "shared", func(config *sourceConfig) { config.ScheduleByName = true })
	originalsNothing(t, e)
	wantInbox(t, inbox)
}

// timedFinish notes how long the end of a lease may take, and reports left.
type timedFinish struct {
	*sftpSource
	limit *time.Duration
	left  []sourceLeft
}

func (s timedFinish) underlyingSource() source { return s.sftpSource }

func (s timedFinish) Finish(ctx context.Context, _ sourceLease, _ bool, _ []sourceEntry) []sourceLeft {
	end, _ := ctx.Deadline()
	*s.limit = time.Until(end)
	return s.left
}

// The collection waits only collectGrace longer than the source may take. A removal
// that goes on after that is seen by nobody, so its mark would stay.
func TestSourceOriginalsEndWithinTheCollection(t *testing.T) {
	var limit time.Duration
	src := &sftpSource{config: sourceConfig{ID: "drop", Kind: "sftp"}}
	item := &sourceCollection{source: timedFinish{sftpSource: src, limit: &limit}}
	for range 20 {
		item.taken = append(item.taken, sourceEntry{Name: "1a-x.md", Copied: true, Left: true})
	}
	item.finishEmpty(nil)
	if limit <= 0 || limit >= collectGrace {
		t.Fatalf("the end may take %s, and the collection waits %s", limit, collectGrace)
	}
}

// Begin sets the claimed file of an earlier start aside under the same name. That
// says nothing about the original, which is gone.
func TestSourceOriginalsRemovedBesideOneSetAside(t *testing.T) {
	var limit time.Duration
	password := sftpTestPassword(t)
	src := &sftpSource{config: sourceConfig{ID: "drop", Kind: "sftp"}, target: sftpTarget{Password: password}}
	item := &sourceCollection{source: timedFinish{src, &limit, nil}, taken: []sourceEntry{{Name: "1a-x.md", Left: true}, {Name: "1b-" + password + ".md", Left: true}}}
	if gone := item.removed([]sourceLeft{{Name: "1a-x.md", Why: "set_aside"}}); len(gone) != 2 {
		t.Errorf("only %d of 2 are gone", len(gone))
	}
	if ended := item.endedOriginals([]sourceLeft{{Name: item.reportName(item.taken[1].Name), Why: "changed"}}); len(ended) != 1 || ended[0] != item.taken[1].Name {
		t.Error("a changed prompt with a hidden name is not known")
	}
}
