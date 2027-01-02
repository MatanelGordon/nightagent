// The old files of a step: what an earlier copy left in the folder of the step
// and the step no longer has. Other accounts may write to that folder, so what
// was true in one call of the pool is looked at again in the next one.

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

const (
	// sftpStaleDepth is how deep below the folder of a step a copy looks for old files.
	sftpStaleDepth = 32
	// sftpStaleBatch is how many old files one call of the pool removes.
	sftpStaleBatch = 50
	// sftpStaleFolders is how many folders one call of the pool lists. Each one
	// costs about eight questions, so a slow server gets through them in a call.
	sftpStaleFolders = 10
	// sftpProblemsMost is how many problems of one copy are kept.
	sftpProblemsMost = 20
)

// sftpProblems collects what went wrong in one copy. The server words its
// refusals, up to 256 KiB each, and there can be one for every file: so only
// the short text of the first ones is kept, and the others are counted.
type sftpProblems struct {
	kept []error
	more int
}

func (p *sftpProblems) add(err error) {
	switch {
	case err == nil:
	case len(p.kept) >= sftpProblemsMost:
		p.more++
	default:
		p.kept = append(p.kept, errors.New(strings.Clone(sftpDetail(err))))
	}
}

// with is the error of the whole copy. stop, the error that ended it early,
// comes first and stays what it is. The number comes before the texts, because
// a long text is cut at its end.
func (p *sftpProblems) with(stop error) error {
	all := []error{stop}
	if p.more > 0 {
		all = append(all, fmt.Errorf("%d problems and %d more, the first ones are", len(p.kept), p.more))
	}
	return errors.Join(append(all, p.kept...)...)
}

// removeStale removes what the folder of the step holds and the step no longer
// has. It looks first and then removes, each in many calls of the pool, so that
// a large folder does not use up the time of one call. An error ends the copy;
// what only one file has goes to problems.
func (s *sftpSource) removeStale(ctx context.Context, folder string, present, copied map[string]bool, problems *sftpProblems) error {
	prefix, err := sftpStepFolder(folder)
	if err != nil {
		return err
	}
	look := newSFTPStaleLook(s.outputs, prefix, present, copied)
	for len(look.open) > 0 {
		err := s.withWrite(ctx, func(conn *sftpConn) error { return look.next(conn, problems) })
		if err != nil {
			return err
		}
	}
	// A folder was listed before the folders in it, so the other way round the
	// deepest ones go first. One that is not empty stays.
	slices.Reverse(look.folders)
	if err := s.removeBatches(ctx, look.files, false, problems); err != nil {
		return err
	}
	return s.removeBatches(ctx, look.folders, true, problems)
}

func (s *sftpSource) removeBatches(ctx context.Context, items [][]string, folders bool, problems *sftpProblems) error {
	for batch := range slices.Chunk(items, sftpStaleBatch) {
		err := s.withWrite(ctx, func(conn *sftpConn) error {
			return sftpRemoveStale(conn, s.outputs, batch, folders, problems)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// sftpStepFolder splits the folder of a step into names and checks each one.
func sftpStepFolder(folder string) ([]string, error) {
	if !validOutputRel(folder) {
		return nil, fmt.Errorf("invalid output folder %q", folder)
	}
	names := strings.Split(strings.TrimSuffix(folder, "/"), "/")
	for _, name := range names {
		if err := sftpElement(name); err != nil {
			return nil, fmt.Errorf("invalid output folder %q: %w", folder, err)
		}
	}
	if names[0] == sftpOwnFolder {
		return nil, fmt.Errorf("invalid output folder %q: %s is the folder of NightAgent", folder, sftpOwnFolder)
	}
	return names, nil
}

// sftpStaleLook is a look at the folder of a step that goes over several calls
// of the pool. An item is the names below the answers folder.
type sftpStaleLook struct {
	root    string
	prefix  []string
	present map[string]bool            // the files of the step, which stay
	arrived map[string]map[string]bool // by folder: the names that this copy just put there

	open    [][]string // folders that are not listed yet
	files   [][]string // old files and links
	folders [][]string // listed folders below prefix, each after the one that holds it
	seen    int        // folders found
	strange int        // entries that are neither folders nor files of the step
}

func newSFTPStaleLook(root string, prefix []string, present, copied map[string]bool) *sftpStaleLook {
	look := &sftpStaleLook{root: root, prefix: prefix, present: present, arrived: map[string]map[string]bool{}, open: [][]string{prefix}}
	step := strings.Join(prefix, "/")
	for rel := range copied {
		if !strings.HasPrefix(rel, step+"/") {
			continue
		}
		for name := rel; name != step; name = path.Dir(name) {
			folder := path.Dir(name)
			if look.arrived[folder] == nil {
				look.arrived[folder] = map[string]bool{}
			}
			look.arrived[folder][path.Base(name)] = true
		}
	}
	return look
}

// next lists the next folders, as many as belong in one call.
func (l *sftpStaleLook) next(conn *sftpConn, problems *sftpProblems) error {
	for range min(sftpStaleFolders, len(l.open)) {
		if err := l.list(conn, l.open[0], problems); err != nil {
			return err
		}
		l.open = l.open[1:]
	}
	return nil
}

// list looks at one folder and collects the files and links in it that the step
// does not have. A link is never followed: it is collected as a link.
func (l *sftpStaleLook) list(conn *sftpConn, names []string, problems *sftpProblems) error {
	full, err := sftpBelow(l.root, names...)
	if err != nil {
		return err
	}
	base := conn.named(path.Base(full))
	// The listing that named this folder may be some calls old. A folder that
	// is a link by now would lead out of the answers folder.
	err = sftpCheckFolders(conn, l.root, names...)
	var infos []fs.FileInfo
	if err == nil {
		conn.allow(sftpListBytes)
		infos, err = conn.ReadDirContext(conn.ctx, full)
		err = conn.problem(err)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) { // a missing folder is an empty one
		return fmt.Errorf("the output folder %s cannot be listed: %w", base, err)
	}
	listed := make(map[string]bool, len(infos))
	for _, info := range infos {
		listed[info.Name()] = true
	}
	// A server can keep a file under another name than it was given, such as
	// without a dot at the end. The new file then looks like an old one.
	for name := range l.arrived[strings.Join(names, "/")] {
		if !listed[name] {
			problems.add(fmt.Errorf("the server does not list %s in %s, where it was just copied, so no old file is removed there", conn.named(name), base))
			return nil
		}
	}
	for _, info := range infos {
		folder := info.Mode()&fs.ModeSymlink == 0 && info.IsDir()
		item := append(slices.Clone(names), info.Name())
		if !folder && !l.present[strings.Join(item, "/")] {
			if l.strange++; l.strange > sftpMaxOutputFiles {
				return fmt.Errorf("the output folder has more than %d files that are not of the step", sftpMaxOutputFiles)
			}
		}
		// The server chooses these names, so each one is checked like any other.
		// NightAgent never writes one that fails, so it is not its own old file:
		// it stays, and the copy is complete all the same.
		if sftpElement(info.Name()) != nil {
			continue
		}
		switch {
		case folder:
			if len(item)-len(l.prefix) >= sftpStaleDepth {
				return fmt.Errorf("the output folder is deeper than %d levels", sftpStaleDepth)
			}
			if l.seen++; l.seen > sftpMaxOutputFiles {
				return fmt.Errorf("the output folder has more than %d folders", sftpMaxOutputFiles)
			}
			l.open = append(l.open, item)
		case !l.present[strings.Join(item, "/")]:
			l.files = append(l.files, item)
		}
	}
	if len(names) > len(l.prefix) {
		l.folders = append(l.folders, names)
	}
	return nil
}

// sftpRemoveStale removes files and links, or empty folders. A missing one is
// done already, a folder that is not empty is left, and a file that cannot be
// removed does not stop the others. Only a lost connection or the end of the
// time ends the batch.
func sftpRemoveStale(conn *sftpConn, root string, items [][]string, folders bool, problems *sftpProblems) error {
	above, usable := "", false
	for _, names := range items {
		if err := conn.ctx.Err(); err != nil {
			return conn.problem(err)
		}
		full, err := sftpBelow(root, names...)
		if err != nil {
			problems.add(err)
			continue
		}
		// The look was in an earlier call. Since then another account can have put
		// a link in the place of a folder, and the removal would go through it.
		parent := names[:len(names)-1]
		if joined := strings.Join(parent, "/"); joined != above {
			err := sftpCheckFolders(conn, root, parent...)
			if err != nil && sftpPublishStops(err) {
				return err
			}
			above, usable = joined, err == nil
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				problems.add(fmt.Errorf("nothing is removed there: %w", err))
			}
		}
		if !usable {
			continue
		}
		conn.allow(sftpAnswerBytes)
		if folders {
			err = conn.problem(conn.RemoveDirectory(full))
			if err != nil && sftpPublishStops(err) {
				return err
			}
			continue // a folder with a file in it is not a problem
		}
		if err = sftpRemoveFile(conn, full); err != nil && !errors.Is(err, fs.ErrNotExist) {
			if sftpPublishStops(err) {
				return err
			}
			problems.add(fmt.Errorf("%s cannot be removed: %w", conn.named(path.Base(full)), err))
		}
	}
	return nil
}
