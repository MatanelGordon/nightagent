// U2 owns this file: how the claims of an SFTP source end.

package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"
)

// Two rules hold for every path through this file:
//   - a claimed file is deleted only when a run has its text, and the file did
//     not change since that was compared, as far as SFTP shows it;
//   - a prompt goes back with sftpMoveNew, which never replaces a file.
// Every step can be done twice: what is gone already counts as done.

// settleInstance ends the claims that earlier starts of this instance left. It
// looks only into the folder of the instance, so it cannot touch a claim of
// another one. A claim of another source ID stays, because the runs of that
// source are not known here. The folder of the instance stays too: another
// source of this NightAgent may be making its claim folder in it right now.
//
// The name of a prompt that ran does not say that its text ran. The run can have
// an older text of that name from the chain, and an upload that was still open
// can have gone on in the claimed file. So the file is read and its text
// compared with those that the run has: the same one is deleted, and another one
// never ran and goes back to the folder. When that cannot be known, because the
// run is from before its texts were recorded or the file cannot be read, the
// file is kept in replaced, where it runs nothing.
//
// A file whose text ran and that has not rested stays there as well, but it holds
// nothing back: it gets a mark (sftpMarkRan), if Finish did not give it one.
//
// The large files come last, the smallest of them first, after every small file
// of every folder: on a slow link one of them can need more time than a start
// has, and what comes after it would never be settled.
//
// It looks at no more folders and files than the list of the claims does
// (sftpFindClaims), because a server can name any number of them. Past a limit it
// settles what it found and says with unsettled that there is more. That is no
// error: a backlog gets smaller only here, so the next start goes on with it.
//
// aside is for the report of Finish, also when an error ends the work: what was
// moved to replaced, and what changed while it was read or before its delete.
func (s *sftpSource) settleInstance(conn *sftpConn, start sourceStart, instance string) (aside []sourceLeft, unsettled bool, err error) {
	folder, err := sftpLookFolders(conn, s.folder, sftpOwnFolder, sftpClaimsFolder, instance)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	infos, err := sftpClaimListing(conn, folder)
	if err != nil {
		return nil, false, err
	}
	type largeClaim struct {
		token, folder string
		file          os.FileInfo
	}
	var large []largeClaim
	clock := s.beginClock(conn, sftpClaimFolder(instance, start.Token, s.config.ID))
	fateOf := func(token, folder, file string) sftpClaimFate {
		return sftpTextFate(conn, folder, file, start.textsOf(token, sftpPromptOf(file)), func(changed time.Time) (bool, error) {
			now, err := clock()
			return err == nil && sftpRested(changed, now, sftpRunAge(start.Saved[token])), err
		})
	}
	folders, files := 0, 0
	for _, info := range sftpOncePerName(infos) {
		token, source, ok := sftpClaimOf(info)
		if !ok || source != s.config.ID {
			continue
		}
		if folders == sftpClaimFoldersMost || files == sftpClaimFilesMost {
			unsettled = true
			break
		}
		folders++
		below, err := sftpLookFolders(conn, s.folder, sftpClaimFolder(instance, token, source)...)
		if errors.Is(err, fs.ErrNotExist) { // A late Finish has just done it.
			continue
		}
		if err != nil {
			return aside, unsettled, err
		}
		claims, err := sftpFolderClaims(conn, below)
		if err != nil {
			return aside, unsettled, err
		}
		room := sftpClaimFilesMost - files
		files += min(len(claims), room)
		unsettled = len(claims) > room
		moved, left := s.settleClaims(conn, token, below, claims, room, func(name string) bool { return start.ran(token, name) }, func(file os.FileInfo) sftpClaimFate {
			if file.Size() > sftpSettleSmall {
				large = append(large, largeClaim{token, below, file})
				return sftpClaimFate{end: claimStays}
			}
			return fateOf(token, below, file.Name())
		})
		aside = append(aside, moved...)
		kept, err := sftpKeptAtBegin(conn, left)
		aside = append(aside, kept...)
		if err != nil {
			return aside, unsettled, err
		}
	}
	slices.SortStableFunc(large, func(a, b largeClaim) int { return cmp.Compare(a.file.Size(), b.file.Size()) })
	for _, item := range large {
		name := item.file.Name()
		moved, left, ended := s.settleFile(conn, item.token, item.folder, name, fateOf(item.token, item.folder, name))
		kept, err := sftpKeptAtBegin(conn, left)
		aside = append(append(aside, moved...), kept...)
		if err != nil {
			return aside, unsettled, err
		}
		if ended {
			if rest, err := sftpClaimListing(conn, item.folder); err == nil && len(rest) == 0 {
				sftpDropFolder(conn, item.folder)
			}
		}
	}
	return aside, unsettled, nil
}

// sftpSettleSmall is the size up to which a claimed file is compared at once.
const sftpSettleSmall = 64 << 10

// sftpTextFate says what becomes of a claimed file whose name a run has, by the
// text that it has now (claimEndOf). texts are the digests that the run has of it.
//
// A file that changes while it is read says nothing about its text yet, and
// neither does a connection that is lost in the read, or the end of the time. Such
// a file stays claimed, and the next start compares it. In replaced, the rest of an
// upload would arrive where nothing ever runs it.
//
// rested says whether nobody wrote to the file for long enough. It is asked only
// about a file whose text ran. One that has not rested, or whose age cannot be
// known, stays claimed too: an upload can still have it open, and what it writes
// after the delete would be lost.
func sftpTextFate(conn *sftpConn, folder, name string, texts []string, rested func(changed time.Time) (bool, error)) sftpClaimFate {
	conn.allow(sftpAnswerBytes)
	_, current, err := sftpRead(conn, folder, name, sftpMaxPromptBytes)
	if errors.Is(err, errPromptGone) {
		return sftpClaimFate{end: claimDelete}
	}
	now := claimText{digest: current.Digest}
	switch {
	case errors.Is(err, errSFTPReadChanged) || err != nil && (conn.Dead() || conn.ctx.Err() != nil):
		now.state = claimUnsettled
	case err != nil:
		now.state = claimUnreadable
	case claimEndOf(texts, now) == claimStays:
		now.rested, err = rested(current.Changed)
	}
	end := claimEndOf(texts, now)
	return sftpClaimFate{end: end, ran: end == claimStays && err == nil, version: current.Version, err: sftpHide(err, conn.secret)}
}

// sftpClaimFate is the end of one claimed file. A file is deleted only as the
// version that was compared; without one nothing was there. err says why a file
// stays claimed or cannot be read; one that stays without it only waits for its
// rest or its turn, which is no failure, and no report names it. ran is true for
// the one that waits for its rest: it gets the mark.
type sftpClaimFate struct {
	end     claimEnd
	ran     bool
	version string
	err     error
}

// settleFolder ends the claims in the folder of one start. A file whose name ran
// ends as fate says, and every other one goes back, except one with the mark. Its
// text is one that a saved run has, or that of a copy which stayed in the chain and
// still runs from there. So when no run is known, it must not run from the folder as
// well, and is kept in replaced. ran gets the name of the prompt, and fate the file,
// which can have the mark. It goes by what is on the
// server and not by what Claim remembers, so a claim whose answer was lost is
// settled too. What fails is in left, and stays claimed until the next Begin.
// What was moved to replaced is in aside, with its folder.
//
// Each file is compared and ended before the next one is looked at. All of this
// shares one time limit: a start that read everything first would end at the
// limit with nothing done, and so would every start after it. The names that ran
// go first, because Finish has little time and they matter most, and of them the
// small ones.
func (s *sftpSource) settleFolder(conn *sftpConn, token, folder string, ran func(name string) bool, fate func(os.FileInfo) sftpClaimFate) (aside, left []sourceLeft, err error) {
	claims, err := sftpFolderClaims(conn, folder)
	if err != nil || claims == nil {
		return nil, nil, err
	}
	aside, left = s.settleClaims(conn, token, folder, claims, len(claims), ran, fate)
	return aside, left, nil
}

// settleClaims is settleFolder for what its listing has, but for no more than most
// of the files.
func (s *sftpSource) settleClaims(conn *sftpConn, token, folder string, infos []os.FileInfo, most int, ran func(name string) bool, fate func(os.FileInfo) sftpClaimFate) (aside, left []sourceLeft) {
	var first, others []os.FileInfo
	for _, info := range infos {
		switch name := info.Name(); {
		case info.IsDir() || sftpName(name) != nil: // No claim is a folder or has such a name, so it is not ours.
		case ran(sftpPromptOf(name)):
			first = append(first, info)
		default:
			others = append(others, info)
		}
	}
	slices.SortStableFunc(first, func(a, b os.FileInfo) int { return cmp.Compare(a.Size(), b.Size()) })
	first = first[:min(len(first), most)]
	others = others[:min(len(others), most-len(first))]
	kept := len(infos)
	settle := func(info os.FileInfo, to sftpClaimFate) {
		moved, stays, ended := s.settleFile(conn, token, folder, info.Name(), to)
		aside, left = append(aside, moved...), append(left, stays...)
		if ended {
			kept--
		}
	}
	for _, info := range first {
		settle(info, fate(info))
	}
	for _, info := range others {
		end := claimBack
		if file := info.Name(); sftpPromptOf(file) != file { // Its text ran, or runs from the chain.
			end = claimAside
		}
		settle(info, sftpClaimFate{end: end})
	}
	if kept == 0 {
		sftpDropFolder(conn, folder)
	}
	return aside, left
}

// settleFile ends one claimed file. ended says that it is not in the claim folder
// any more. The reports have the name of the prompt.
func (s *sftpSource) settleFile(conn *sftpConn, token, folder, file string, to sftpClaimFate) (aside, left []sourceLeft, ended bool) {
	name, why, replaced := sftpPromptOf(file), "claim_kept", ""
	var err error
	switch to.end {
	case claimStays:
		if to.err == nil {
			if to.ran {
				sftpMarkRan(conn, folder, file)
			}
			return nil, nil, false
		}
		err = to.err
	case claimDelete:
		if err = removeClaim(conn, folder, file, to.version); !errors.Is(err, errSFTPClaimChanged) {
			why = "not_removed"
		}
	case claimAside:
		replaced, err = s.keepAside(conn, token, folder, file)
	default:
		replaced, err = s.giveBack(conn, token, folder, file)
	}
	if err != nil {
		return nil, []sourceLeft{{Name: name, Why: why, Err: sftpShort(err)}}, false
	}
	if replaced != "" {
		aside = []sourceLeft{{Name: sftpClaimLabel(conn, name), Why: "set_aside", Err: sftpShort(fmt.Errorf("the claimed file of an earlier start is kept in %s/%s/%s", sftpOwnFolder, sftpReplacedFolder, sftpClaimLabel(conn, replaced)))}}
	}
	return aside, nil, true
}

// removeClaim deletes a claimed file as the version that ran. One that is gone is done.
func removeClaim(conn *sftpConn, folder, name, version string) error {
	full, err := sftpBelow(folder, name)
	if err == nil {
		err = sftpRemoveVersion(conn, full, version)
	}
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("%s cannot be deleted from %s: %w", sftpClaimLabel(conn, name), sftpClaimLabel(conn, folder), sftpHide(err, conn.secret))
}

// sftpClaimLabel is the name of a claimed file, or a claim folder, for a text.
// The server knows the password and can list either with it in the name, which
// no text repeats.
func sftpClaimLabel(conn *sftpConn, name string) string { return conn.named(name) }

// sftpDropFolder removes a folder that was seen to be empty. It may fail: an
// empty folder does no harm, and the next Begin finds it again.
func sftpDropFolder(conn *sftpConn, folder string) {
	conn.allow(sftpAnswerBytes)
	_ = conn.RemoveDirectory(folder)
}

// giveBack moves a prompt that did not run from its claim folder back to the
// folder of the source. When a new prompt has the name by now, the new one wins,
// and the old one is kept aside: then replaced names its folder. Both places get
// the name of the prompt, without the mark.
func (s *sftpSource) giveBack(conn *sftpConn, token, folder, file string) (replaced string, err error) {
	name := sftpPromptOf(file)
	return s.moveClaim(conn, folder, file, func(from string) (string, error) {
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
func (s *sftpSource) keepAside(conn *sftpConn, token, folder, file string) (replaced string, err error) {
	return s.moveClaim(conn, folder, file, func(from string) (string, error) { return s.moveAside(conn, token, from, sftpPromptOf(file)) })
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
// It also names what Begin set aside or could not settle, and what Claim left in
// the folder, because neither has a report of its own.
// The reports go into events, so a name with the password is hidden here, where
// nothing looks for a claim by its name any more.
func (s *sftpSource) Finish(ctx context.Context, lease sourceLease, committed bool, taken []sourceEntry) []sourceLeft {
	state, _ := lease.state.(*sftpLease)
	if s.config.ReadOnly || state == nil {
		return nil
	}
	var left []sourceLeft
	if state.claimed {
		left = s.finishClaims(ctx, lease, state, committed, taken)
	}
	// One of these may be claimed after all, and then that is what counts. What
	// Begin set aside is another file of that name, which hides no prompt that was
	// left in the folder.
	add := func(more, known []sourceLeft) {
		for _, item := range more {
			if !slices.ContainsFunc(known, func(known sourceLeft) bool { return known.Name == item.Name }) {
				left = append(left, item)
			}
		}
	}
	add(state.left, left)
	add(s.unsettled(state), slices.Concat(left, state.aside))
	left = append(left, state.aside...)
	for i := range left {
		left[i].Name = sftpNamed(left[i].Name, s.target.Password)
	}
	return left
}

// finishClaims is Finish for a start that claimed something.
func (s *sftpSource) finishClaims(ctx context.Context, lease sourceLease, state *sftpLease, committed bool, taken []sourceEntry) []sourceLeft {
	ran := map[string]string{} // the digest of each prompt that ran
	earlier := map[string]bool{}
	if committed && s.snapshot() == "move" {
		for _, entry := range taken { // The claim read the file, so it knows the text as well.
			ran[entry.Name] = cmp.Or(entry.Digest, state.digests[entry.Name])
			earlier[entry.Name] = entry.Left
		}
	}
	var left []sourceLeft
	changed, young := map[string]error{}, map[string]bool{}
	err := s.withWrite(ctx, func(conn *sftpConn) error {
		folder, err := sftpLookFolders(conn, s.folder, state.folder...)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		took := func(name string) bool { _, ok := ran[name]; return ok }
		_, left, err = s.settleFolder(conn, lease.Start.Token, folder, took, func(file os.FileInfo) sftpClaimFate {
			name := sftpPromptOf(file.Name())
			if state.digests[name] == "" {
				// The original of a copy in the chain, whose text was not settled at the
				// claim. It can be a new text, so the report names it.
				return sftpClaimFate{end: claimStays, err: errSFTPTextUnknown}
			}
			fate := sftpTextFate(conn, folder, file.Name(), []string{ran[name]}, func(changed time.Time) (bool, error) {
				return sftpRested(changed, state.made, 0), nil // The run is new, so its age says nothing.
			})
			if fate.ran && earlier[name] {
				young[name] = true
				return sftpClaimFate{end: claimBack}
			}
			switch fate.end {
			case claimBack:
				changed[name] = errTakenChanged
			case claimAside: // It must neither run twice nor be lost.
				changed[name] = sftpShort(fmt.Errorf("%w, and it is kept in %s/%s: %w", errTakenChanged, sftpOwnFolder, sftpReplacedFolder, fate.err))
			}
			return fate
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
	for _, item := range left { // It is still claimed, so nothing of it is in the folder yet.
		delete(changed, item.Name)
		delete(young, item.Name)
	}
	for _, entry := range taken {
		if young[entry.Name] {
			left = append(left, sourceLeft{Name: entry.Name, Why: "not_removed", Err: errSFTPNotRested})
		}
		if err := changed[entry.Name]; err != nil {
			left = append(left, sourceLeft{Name: entry.Name, Why: "changed", Err: err})
		}
	}
	return left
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
	for at, name := range names {
		conn.allow(sftpAnswerBytes)
		current = path.Join(current, name)
		info, err := conn.Lstat(current)
		if err != nil {
			return "", fmt.Errorf("the folder %s cannot be looked at: %w", conn.namedFolder(names, at), conn.problem(err))
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s: %w", conn.namedFolder(names, at), errSFTPNotFolder)
		}
	}
	return full, nil
}

// sftpFolderClaims lists the folder of one start, each name once. It is nil, which
// an empty folder is not, when the folder is gone.
func sftpFolderClaims(conn *sftpConn, folder string) ([]os.FileInfo, error) {
	infos, err := sftpClaimListing(conn, folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return sftpOncePerName(infos), nil
}

// sftpOncePerName leaves out what a listing names again. No folder has a name
// twice, but a server can say so, and each time would be looked at.
func sftpOncePerName(infos []os.FileInfo) []os.FileInfo {
	seen := make(map[string]bool, len(infos))
	once := make([]os.FileInfo, 0, len(infos))
	for _, info := range infos {
		if !seen[info.Name()] {
			seen[info.Name()] = true
			once = append(once, info)
		}
	}
	return once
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
