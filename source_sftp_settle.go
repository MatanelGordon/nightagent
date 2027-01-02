// U2 owns this file: how the claims of an SFTP source end.

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
)

// Two rules hold for every path through this file:
//   - a claimed file is deleted only when a run has its prompt, and the file did
//     not change since, as far as SFTP shows it;
//   - a prompt goes back with sftpMoveNew, which never replaces a file.
// Every step can be done twice: what is gone already counts as done.

// settleInstance ends the claims that earlier starts of this instance left. It
// looks only into the folder of the instance, so it cannot touch a claim of
// another one. A claim of another source ID stays, because the runs of that
// source are not known here. The folder of the instance stays too: another
// source of this NightAgent may be making its claim folder in it right now.
//
// The name of a prompt that ran does not say that its text ran: an upload that
// was still open can have gone on in the claimed file, and no Finish saw it. The
// last claim set the time of the claim folder, so a file that is not older than
// its folder was written to later. It is kept aside and not deleted. That can be
// a false alarm (SFTP counts whole seconds), which costs a file in replaced and
// runs nothing. What SFTP does not show here: a change that came before the last
// claim of the same start or before another file left the folder, and one whose
// writer set an older time afterwards.
//
// What was moved to replaced is in aside, also when an error ends the work.
func (s *sftpSource) settleInstance(conn *sftpConn, start sourceStart, instance string) (aside []sourceLeft, err error) {
	folder, err := sftpLookFolders(conn, s.folder, sftpOwnFolder, sftpClaimsFolder, instance)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	infos, err := sftpClaimListing(conn, folder)
	if err != nil {
		return nil, err
	}
	for _, info := range infos {
		token, source, ok := sftpClaimOf(info)
		if !ok || source != s.config.ID {
			continue
		}
		below, err := sftpLookFolders(conn, s.folder, sftpClaimFolder(instance, token, source)...)
		if errors.Is(err, fs.ErrNotExist) { // A late Finish has just done it.
			continue
		}
		if err != nil {
			return aside, err
		}
		claimed := info.ModTime() // from before anything is moved or deleted here
		moved, left, err := s.settleFolder(conn, token, below, func(file os.FileInfo) sftpClaimEnd {
			switch {
			case !start.ran(token, file.Name()):
				return sftpClaimBack
			case file.ModTime().Before(claimed):
				return sftpClaimDone
			}
			return sftpClaimAside
		})
		aside = append(aside, moved...)
		if err != nil {
			return aside, err
		}
		for _, item := range left {
			// A prompt that ran and cannot be deleted stays claimed: it is held and
			// does not run again. One that did not run, or has a new text, must not
			// wait unseen.
			if item.Why != "not_removed" {
				return aside, item.Err
			}
		}
	}
	return aside, nil
}

// sftpClaimEnd is what becomes of a claimed file.
type sftpClaimEnd int

const (
	sftpClaimBack  sftpClaimEnd = iota // it did not run: back to the folder
	sftpClaimDone                      // it ran: deleted
	sftpClaimNew                       // its name ran with another text: back to the folder
	sftpClaimAside                     // its name ran, perhaps with another text: kept in replaced
)

// settleFolder ends the claims in the folder of one start, each as end says. It
// goes by what is on the server and not by what Claim remembers, so a claim
// whose answer was lost is settled too. What fails is in left, and stays claimed
// until the next Begin. What was moved to replaced is in aside, with its folder.
//
// A file that changed after its run goes first, and when it cannot be moved
// nothing else is done here: every move and delete sets the time of the folder,
// and that time is how the next Begin knows a changed file (settleInstance).
func (s *sftpSource) settleFolder(conn *sftpConn, token, folder string, end func(os.FileInfo) sftpClaimEnd) (aside, left []sourceLeft, err error) {
	infos, err := sftpClaimListing(conn, folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	names := map[sftpClaimEnd][]string{}
	for _, info := range infos {
		// No claim is a folder or has such a name, so it is not ours.
		if name := info.Name(); !info.IsDir() && sftpName(name) == nil {
			to := end(info)
			names[to] = append(names[to], name)
		}
	}
	kept := len(infos)
	settle := func(why string, names []string, do func(name string) (replaced string, err error)) {
		for _, name := range names {
			replaced, err := do(name)
			if err != nil {
				left = append(left, sourceLeft{Name: name, Why: why, Err: sftpShort(err)})
				continue
			}
			if replaced != "" {
				aside = append(aside, sourceLeft{Name: sftpClaimLabel(conn, name), Why: "set_aside", Err: sftpShort(fmt.Errorf("the claimed file of an earlier start is kept in %s/%s/%s", sftpOwnFolder, sftpReplacedFolder, sftpClaimLabel(conn, replaced)))})
			}
			kept--
		}
	}
	remove := func(name string) (string, error) {
		full, err := sftpBelow(folder, name)
		if err == nil {
			err = sftpRemoveFile(conn, full)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%s cannot be deleted from %s: %w", sftpClaimLabel(conn, name), sftpClaimLabel(conn, folder), sftpHide(err, conn.secret))
		}
		return "", nil
	}
	back := func(name string) (string, error) { return s.giveBack(conn, token, folder, name) }
	settle("claim_kept", names[sftpClaimNew], back)
	settle("claim_kept", names[sftpClaimAside], func(name string) (string, error) { return s.keepAside(conn, token, folder, name) })
	if len(left) > 0 {
		waits := func(name string) (string, error) {
			return "", fmt.Errorf("%s stays in %s: a changed prompt beside it must be moved first", sftpClaimLabel(conn, name), sftpClaimLabel(conn, folder))
		}
		remove, back = waits, waits
	}
	// Finish has little time, and a prompt that ran matters most.
	settle("not_removed", names[sftpClaimDone], remove)
	settle("claim_kept", names[sftpClaimBack], back)
	if kept == 0 {
		sftpDropFolder(conn, folder)
	}
	return aside, left, nil
}

// sftpClaimLabel is the name of a claimed file, or a claim folder, for a text.
// The server knows the password and can list either with it in the name, which
// no text repeats.
func sftpClaimLabel(conn *sftpConn, name string) string {
	if conn.secret != "" && sftpHolds(name, conn.secret) {
		return "an entry"
	}
	return name
}

// sftpDropFolder removes a folder that was seen to be empty. It may fail: an
// empty folder does no harm, and the next Begin finds it again.
func sftpDropFolder(conn *sftpConn, folder string) {
	conn.allow(sftpAnswerBytes)
	_ = conn.RemoveDirectory(folder)
}

// giveBack moves a prompt that did not run from its claim folder back to the
// folder of the source. When a new prompt has the name by now, the new one wins,
// and the old one is kept aside: then replaced names its folder.
func (s *sftpSource) giveBack(conn *sftpConn, token, folder, name string) (replaced string, err error) {
	return s.moveClaim(conn, folder, name, func(from string) (string, error) {
		to, err := sftpRemotePath(s.folder, name)
		if err != nil {
			return "", err
		}
		err = sftpMoveNew(conn, from, to)
		if errors.Is(err, fs.ErrExist) {
			return s.moveAside(conn, token, from, name)
		}
		return "", err
	})
}

// keepAside moves a claimed file to .nightagent/replaced, into the folder replaced.
func (s *sftpSource) keepAside(conn *sftpConn, token, folder, name string) (replaced string, err error) {
	return s.moveClaim(conn, folder, name, func(from string) (string, error) { return s.moveAside(conn, token, from, name) })
}

// moveClaim moves a file out of its claim folder. One that is gone is done.
func (s *sftpSource) moveClaim(conn *sftpConn, folder, name string, move func(from string) (string, error)) (replaced string, err error) {
	from, err := sftpBelow(folder, name)
	if err == nil {
		replaced, err = move(from)
	}
	if errors.Is(err, fs.ErrNotExist) {
		// The claimed file is gone, which is done. A server says the same when the
		// folder to move to is gone, and then the prompt is still here.
		there, lookErr := sftpIsThere(conn, from)
		if lookErr != nil {
			err = lookErr
		} else if !there {
			return "", nil
		}
	}
	if err != nil {
		return "", fmt.Errorf("%s cannot be given back from %s: %w", sftpClaimLabel(conn, name), sftpClaimLabel(conn, folder), sftpHide(err, conn.secret))
	}
	return replaced, nil
}

// sftpAsideMost is how many folders of one start .nightagent/replaced can have.
const sftpAsideMost = 10

// moveAside moves a file to .nightagent/replaced/<token>/, where it is kept for
// the person and never runs by itself. The name can be there already, such as
// after a server that stopped in the middle of this very move. Then a folder
// <token>-2 takes the file, and so on: a name that is taken for good would
// otherwise fail every start of the source. It returns the name of the folder.
func (s *sftpSource) moveAside(conn *sftpConn, token, from, name string) (replaced string, err error) {
	for number := 1; ; number++ {
		folder := token
		if number > 1 {
			folder = fmt.Sprintf("%s-%d", token, number)
		}
		aside, err := sftpMakeFolders(conn, s.folder, sftpOwnFolder, sftpReplacedFolder, folder)
		if err != nil {
			return "", err
		}
		to, err := sftpBelow(aside, name)
		if err != nil {
			return "", err
		}
		err = sftpMoveNew(conn, from, to)
		if err == nil {
			return folder, nil
		}
		if !errors.Is(err, fs.ErrExist) || number == sftpAsideMost {
			return "", err
		}
	}
}

// Finish ends the claims of a start. When its run is saved and the source gives
// its prompts away, those in taken are deleted. Everything else in the claim
// folder goes back, because it did not run: that is also a claim which the start
// gave up before and could not release, and a file that has another text now.
//
// It also names what Begin set aside, because Begin has no report of its own.
// The reports go into events, so a name with the password is hidden here, where
// nothing looks for a claim by its name any more.
func (s *sftpSource) Finish(ctx context.Context, lease sourceLease, committed bool, taken []sourceEntry) []sourceLeft {
	state, _ := lease.state.(*sftpLease)
	if s.config.ReadOnly || state == nil {
		return nil
	}
	left := slices.Clone(state.aside)
	if state.claimed {
		left = append(s.finishClaims(ctx, lease, state, committed, taken), state.aside...)
	}
	for i := range left {
		left[i].Name = sftpNamed(left[i].Name, s.target.Password)
	}
	return left
}

// finishClaims is Finish for a start that claimed something.
func (s *sftpSource) finishClaims(ctx context.Context, lease sourceLease, state *sftpLease, committed bool, taken []sourceEntry) []sourceLeft {
	ran := map[string]sourceEntry{}
	if committed && s.snapshot() == "move" {
		for _, entry := range taken {
			if entry.Digest == "" { // The claim read the file, so it knows the text.
				entry.Digest = state.digests[entry.Name]
			}
			ran[entry.Name] = entry
		}
	}
	var left []sourceLeft
	changed := map[string]error{}
	err := s.withWrite(ctx, func(conn *sftpConn) error {
		folder, err := sftpLookFolders(conn, s.folder, state.folder...)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		_, left, err = s.settleFolder(conn, lease.Start.Token, folder, func(file os.FileInfo) sftpClaimEnd {
			entry, took := ran[file.Name()]
			if !took {
				return sftpClaimBack
			}
			same, err := sftpTextRan(conn, folder, file, entry)
			switch {
			case err != nil: // It must neither run twice nor be lost.
				changed[entry.Name] = sftpShort(fmt.Errorf("%w, and it is kept in %s/%s: %w", errTakenChanged, sftpOwnFolder, sftpReplacedFolder, err))
				return sftpClaimAside
			case !same:
				changed[entry.Name] = errTakenChanged
				return sftpClaimNew
			}
			return sftpClaimDone
		})
		return err
	})
	if err != nil { // Nothing is known, so every prompt that may be claimed is named.
		why := "claim_kept"
		if len(ran) > 0 {
			why = "not_removed"
		}
		left = make([]sourceLeft, 0, len(taken))
		named := map[string]bool{}
		for _, entry := range taken {
			left = append(left, sourceLeft{Name: entry.Name, Why: why, Err: err})
			named[entry.Name] = true
		}
		for _, name := range slices.Sorted(maps.Keys(state.sent)) {
			if state.sent[name] && !named[name] {
				left = append(left, sourceLeft{Name: name, Why: "claim_unknown", Err: sftpShort(fmt.Errorf("its claim was sent and may have worked: %w", err))})
			}
		}
		return left
	}
	for i, item := range left {
		if changed[item.Name] != nil { // It is not back in the folder, and its name ran.
			left[i].Why = "not_removed"
			delete(changed, item.Name)
		}
	}
	for _, entry := range taken {
		if err := changed[entry.Name]; err != nil {
			left = append(left, sourceLeft{Name: entry.Name, Why: "changed", Err: err})
		}
	}
	return left
}

// sftpTextRan says whether a claimed file still has the text that ran. Somebody
// may have written into it, such as an upload that still had the file open. The
// size and the time alone do not tell: an uploader that sets the time when it is
// done (put -p) changes only that, and the prompt must not run again for it. So
// when they differ, the text decides. An error says that it is not known.
func sftpTextRan(conn *sftpConn, folder string, file os.FileInfo, entry sourceEntry) (bool, error) {
	if sftpVersion(file) == entry.Version {
		return true, nil
	}
	// The times of a listing can be less exact than those of one file.
	full, err := sftpBelow(folder, file.Name())
	if err != nil {
		return false, err
	}
	conn.allow(sftpAnswerBytes)
	info, err := conn.Lstat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil // Nothing is there to keep.
	}
	if err != nil {
		return false, conn.problem(err)
	}
	if sftpVersion(info) == entry.Version {
		return true, nil
	}
	if info.Size() != entry.Size || entry.Digest == "" {
		return false, nil
	}
	_, current, err := sftpRead(conn, folder, file.Name(), sftpMaxPromptBytes)
	if errors.Is(err, errPromptGone) {
		return true, nil
	}
	// It may name the file, which problem leaves in when the time is over.
	return err == nil && current.Digest == entry.Digest, sftpHide(conn.problem(err), conn.secret)
}

// releasePart gives back these claims of a start. The others stay until Finish.
func (s *sftpSource) releasePart(ctx context.Context, lease sourceLease, entries []sourceEntry) []sourceLeft {
	state, _ := lease.state.(*sftpLease)
	if s.config.ReadOnly || state == nil || !state.claimed {
		return nil
	}
	var left []sourceLeft
	err := s.withWrite(ctx, func(conn *sftpConn) error {
		folder, err := sftpLookFolders(conn, s.folder, state.folder...)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if _, err := s.giveBack(conn, lease.Start.Token, folder, entry.Name); err != nil {
				left = append(left, sourceLeft{Name: entry.Name, Why: "claim_kept", Err: sftpShort(err)})
				continue
			}
			state.sent[entry.Name] = false
		}
		return nil
	})
	if err != nil {
		left = make([]sourceLeft, 0, len(entries))
		for _, entry := range entries {
			left = append(left, sourceLeft{Name: entry.Name, Why: "claim_kept", Err: err})
		}
	}
	return left
}

// snapshot says what a start does with the prompts that it takes.
func (s *sftpSource) snapshot() string {
	if s.config.Snapshot == "" && s.settings == nil {
		return "move"
	}
	return sourceSnapshot(s.config, s.settings)
}

// sftpClaimOf reads the name of a claim folder, <token>.<source ID>. A source ID
// has no dot, so the last dot ends the token. Anything that NightAgent would not
// have made itself is not ok.
func sftpClaimOf(info os.FileInfo) (token, source string, ok bool) {
	name := info.Name()
	dot := strings.LastIndex(name, ".")
	if !info.IsDir() || dot < 0 || sftpName(name) != nil {
		return "", "", false
	}
	token, source = name[:dot], name[dot+1:]
	return token, source, instanceName(token) == token && sourceIDPattern.MatchString(source)
}

// sftpLookFolders is the path of these folders below root. Each one must be a
// folder itself: a link could lead out of the folder of the source. One that is
// missing gives fs.ErrNotExist.
func sftpLookFolders(conn *sftpConn, root string, names ...string) (string, error) {
	full, err := sftpBelow(root, names...)
	if err != nil {
		return "", err
	}
	current := path.Clean(root)
	for _, name := range names {
		conn.allow(sftpAnswerBytes)
		current = path.Join(current, name)
		info, err := conn.Lstat(current)
		if err != nil {
			return "", fmt.Errorf("the folder %s cannot be looked at: %w", sftpClaimLabel(conn, name), conn.problem(err))
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s: %w", sftpClaimLabel(conn, name), errSFTPNotFolder)
		}
	}
	return full, nil
}

// sftpClaimListing lists one folder of the claims, with the limits of a listing
// of prompts. A listing that is too long is an error: a part of it would say
// that the other claims are not there.
func sftpClaimListing(conn *sftpConn, folder string) ([]os.FileInfo, error) {
	conn.allow(sftpListBytes)
	infos, err := conn.ReadDirContext(conn.ctx, folder)
	if err = conn.problem(err); err != nil {
		return nil, fmt.Errorf("the claims in %s cannot be listed: %w", sftpClaimLabel(conn, folder), err)
	}
	if len(infos) > sftpMaxEntries {
		return nil, fmt.Errorf("the claims in %s cannot be listed: %w", sftpClaimLabel(conn, folder), errSFTPManyClaims)
	}
	return infos, nil
}
