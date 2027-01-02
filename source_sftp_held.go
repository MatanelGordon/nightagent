// U2 owns this file: the claimed prompts in the list of an SFTP source.

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
)

// A claim moves a prompt out of the folder, so a listing of the folder alone
// would show the second step of a chain without the first. List therefore adds
// what is claimed as held, and Read finds the text of it.

// The claims are only looked at within these limits. Past one of them, or
// without the permission to look, the list fails: with a part of the claims a
// later step of a chain would look free while another NightAgent has the first.
const (
	sftpClaimFoldersMost = 200            // folders of instances and of starts
	sftpClaimFilesMost   = sftpMaxEntries // claimed prompts
)

var (
	errSFTPManyClaims   = fmt.Errorf("the folder has more than %d entries", sftpMaxEntries)
	errSFTPManyFolders  = fmt.Errorf("there are more than %d claim folders", sftpClaimFoldersMost)
	errSFTPClaimsUnread = errors.New("the claims of other NightAgents on this server cannot be read completely")
)

// sftpClaimed is one claimed prompt.
type sftpClaimed struct {
	instance, source string
	folder           string // the claim folder that has the file
	entry            sourceEntry
	named            func(string) string // hides a name that has the password (sftpConn.named)
}

// List returns the prompts of the folder and, as held, those that a NightAgent
// has claimed. It reads the claims before and after the folder, so a prompt that
// is claimed or given back meanwhile is seen in one of the three places.
func (s *sftpSource) List(ctx context.Context) ([]sourceEntry, error) {
	var entries []sourceEntry
	var claims map[string]sftpClaimed
	look := func(conn *sftpConn) error {
		found, err := s.claimsOn(conn)
		if errors.Is(err, errSFTPClaimsUnread) {
			return err
		}
		if err != nil {
			return fmt.Errorf("the folder cannot be listed: %w", err)
		}
		maps.Copy(claims, found)
		return nil
	}
	err := s.with(ctx, func(conn *sftpConn) (err error) {
		claims = map[string]sftpClaimed{}
		if err = look(conn); err != nil {
			return err
		}
		if entries, err = sftpList(conn, s.folder); err != nil {
			return err
		}
		return look(conn)
	})
	if err != nil {
		return nil, err
	}
	return s.addHeld(entries, claims), nil
}

// addHeld adds the claimed prompts to those of the folder and remembers where
// they are. A name that is in the folder is a new prompt there, and is free.
func (s *sftpSource) addHeld(entries []sourceEntry, claims map[string]sftpClaimed) []sourceEntry {
	for _, entry := range entries {
		delete(claims, entry.Name)
	}
	own := ""
	if len(claims) > 0 {
		own = s.ownInstance()
	}
	held := make(map[string]string, len(claims))
	all := slices.Clone(entries)
	for name, claim := range claims {
		held[name] = claim.folder
		entry := claim.entry
		entry.Held, entry.HeldBy = true, claim.holder(own, s.config)
		all = append(all, entry)
	}
	slices.SortFunc(all, func(a, b sourceEntry) int { return strings.Compare(a.Name, b.Name) })
	s.mu.Lock()
	s.held = held
	s.mu.Unlock()
	return all
}

// holder says who has the claim. An own one needs no name: the next start of
// this NightAgent settles it. Any other one names its claim folder, where a
// person finds the file when its owner is gone for good. The name of the file is
// not in it, so the prompts of one claim have one holder, which is said once.
func (c sftpClaimed) holder(own string, config sourceConfig) string {
	switch {
	case c.instance != own:
		return fmt.Sprintf("NightAgent %s, claim %s", c.named(c.instance), c.named(c.folder))
	case c.source != config.ID:
		return fmt.Sprintf("this NightAgent for its source %s, claim %s", c.named(c.source), c.named(c.folder))
	case config.ReadOnly: // It was not when it took the prompt, and now it settles nothing.
		return fmt.Sprintf("this NightAgent from before the source was read only, claim %s", c.named(c.folder))
	}
	return ""
}

// ownInstance is the instance of this NightAgent: as the last start said it, or
// as it is saved. Without either every claim is shown with its holder.
func (s *sftpSource) ownInstance() string {
	s.mu.Lock()
	instance := s.instance
	s.mu.Unlock()
	if instance != "" || s.settings == nil {
		return instance
	}
	saved, err := sourceInstance(s.settings)
	if err != nil { // A start fails for it and says why. A list only shows more.
		return ""
	}
	return instanceName(saved)
}

// Read reads a prompt from the folder, or from the claims when it is not there.
func (s *sftpSource) Read(ctx context.Context, entry sourceEntry) ([]byte, sourceEntry, error) {
	// The name is checked before anything is sent to the server.
	if _, err := sftpRemotePath(s.folder, entry.Name); err != nil {
		return nil, sourceEntry{}, err
	}
	var body []byte
	var current sourceEntry
	err := s.with(ctx, func(conn *sftpConn) (err error) {
		body, current, err = sftpRead(conn, s.folder, entry.Name, sftpMaxPromptBytes)
		if !errors.Is(err, errPromptGone) {
			return err
		}
		gone := err
		s.mu.Lock()
		folder, known := s.held[entry.Name]
		s.mu.Unlock()
		if known {
			if body, current, err = s.readClaimed(conn, folder, entry.Name); !errors.Is(err, errPromptGone) {
				return err
			}
		}
		// This source may have listed nothing yet, or the claim is a newer one.
		claims, err := s.claimsOn(conn)
		if err != nil {
			return err
		}
		claim, found := claims[entry.Name]
		if !found {
			return gone
		}
		body, current, err = s.readClaimed(conn, claim.folder, entry.Name)
		return err
	})
	if err != nil {
		return nil, sourceEntry{}, err
	}
	return body, current, nil
}

// readClaimed reads a prompt from a claim folder, after another look at the
// folders above it. A claim that ended meanwhile gives errPromptGone.
func (s *sftpSource) readClaimed(conn *sftpConn, folder, name string) ([]byte, sourceEntry, error) {
	instance, start := path.Base(path.Dir(folder)), path.Base(folder)
	full, err := sftpLookFolders(conn, s.folder, sftpOwnFolder, sftpClaimsFolder, instance, start)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, sourceEntry{}, fmt.Errorf("%w: %s", errPromptGone, conn.named(name))
	}
	if err != nil {
		return nil, sourceEntry{}, err
	}
	body, current, err := sftpRead(conn, full, name, sftpMaxPromptBytes)
	if conn.named(name) != name { // Only then: a password can be a word of NightAgent's own text.
		err = sftpHide(err, conn.secret)
	}
	return body, current, err
}

// claimsOn finds the claimed prompts of every instance by their names. What
// is not there or is no folder of NightAgent is left out. Claims that are there
// and cannot all be read give errSFTPClaimsUnread, never a part of them.
//
// A file that the last Begin kept only for its rest is left out too: its text ran,
// so neither its chain nor a new prompt of its name has to wait for it.
func (s *sftpSource) claimsOn(conn *sftpConn) (map[string]sftpClaimed, error) {
	s.mu.Lock()
	rests := s.rests
	s.mu.Unlock()
	found, err := sftpFindClaims(conn, s.folder, rests)
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, errSFTPTooMuch) || errors.Is(err, errSFTPManyClaims) || errors.Is(err, errSFTPManyFolders) {
		return nil, fmt.Errorf("%w (%w), so nothing is started from this source", errSFTPClaimsUnread, err)
	}
	return found, err
}

func sftpFindClaims(conn *sftpConn, root string, rests map[string]bool) (map[string]sftpClaimed, error) {
	found := map[string]sftpClaimed{}
	base, err := sftpLookFolders(conn, root, sftpOwnFolder, sftpClaimsFolder)
	if sftpClaimsHidden(err) {
		return found, nil
	}
	if err != nil {
		return nil, err
	}
	instances, err := sftpClaimListing(conn, base)
	if sftpClaimsHidden(err) {
		return found, nil
	}
	if err != nil {
		return nil, err
	}
	folders, files := 0, 0
	for _, instance := range instances {
		name := instance.Name()
		if !instance.IsDir() || sftpName(name) != nil || instanceName(name) != name {
			continue
		}
		if folders++; folders > sftpClaimFoldersMost {
			return nil, errSFTPManyFolders
		}
		of, err := sftpBelow(base, name)
		if err != nil { // The path is too long, so no start can have made it.
			continue
		}
		starts, err := sftpClaimListing(conn, of)
		if sftpClaimsHidden(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, start := range starts {
			_, source, ok := sftpClaimOf(start)
			if !ok {
				continue
			}
			if folders++; folders > sftpClaimFoldersMost {
				return nil, errSFTPManyFolders
			}
			folder, err := sftpBelow(of, start.Name())
			if err != nil {
				continue
			}
			infos, err := sftpClaimListing(conn, folder)
			if sftpClaimsHidden(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if files += len(infos); files > sftpClaimFilesMost {
				return nil, errSFTPManyClaims
			}
			for _, info := range infos {
				prompt := info.Name()
				if sftpName(prompt) != nil || !strings.HasSuffix(prompt, ".md") || !info.Mode().IsRegular() || rests[path.Join(folder, prompt)] {
					continue
				}
				if _, twice := found[prompt]; !twice {
					found[prompt] = sftpClaimed{instance: name, source: source, folder: folder, named: conn.named, entry: sourceEntry{
						Name: prompt, Version: sftpVersion(info), Size: info.Size(), Changed: info.ModTime(),
					}}
				}
			}
		}
	}
	return found, nil
}

// sftpClaimsHidden says whether a part of the claims is left out of the list for
// this error instead of failing it: it is gone, or it is a link or a file, which
// no NightAgent made.
func sftpClaimsHidden(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, errSFTPNotFolder)
}
