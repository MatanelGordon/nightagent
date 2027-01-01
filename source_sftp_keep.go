package main

import "bytes"

// sourceKeeper is a source that can go on with what the source before it has
// open. reopenSources calls keepFrom before the new source is used, and only
// when the connection settings of the two are the same.
type sourceKeeper interface {
	keepFrom(old source)
}

// holder returns the source whose pool s uses: itself, or the one it kept.
func (s *sftpSource) holder() *sftpSource {
	if s.kept != nil {
		return s.kept
	}
	return s
}

// closeOwner says whose pool Close ends, so that a source which was replaced
// by one that kept its pool is not closed.
func (s *sftpSource) closeOwner() any { return s.holder() }

// keepFrom makes s use the pool of old, when old is an SFTP source to the
// same server with the same sign-in, host key, folder, pool sizes and time
// limit. The connections stay open, a call that runs goes on, and the waiting
// time after a refused sign-in or host key is not lost. Anything else leaves s
// with a pool of its own, and the engine closes old: a changed password or
// host key is used at once. A source that is off keeps nothing.
func (s *sftpSource) keepFrom(old source) {
	previous, ok := old.(*sftpSource)
	if !ok || previous == s || !s.config.Enabled || !previous.config.Enabled {
		return
	}
	holder := previous.holder()
	if !sftpSameConnections(holder, s) || holder.isClosed() {
		return
	}
	s.kept = holder
}

// sftpSameConnections compares everything a dial and the pool are made of.
// The password is the one in use, so one from the environment counts too.
func sftpSameConnections(a, b *sftpSource) bool {
	aRead, aWrite := sftpPoolSizesOf(a.config)
	bRead, bWrite := sftpPoolSizesOf(b.config)
	first, second := a.target, b.target
	if (first.HostKey == nil) != (second.HostKey == nil) {
		return false
	}
	if first.HostKey != nil && !bytes.Equal(first.HostKey.Marshal(), second.HostKey.Marshal()) {
		return false
	}
	return first.ID == second.ID && first.Address == second.Address && first.User == second.User &&
		first.Auth == second.Auth && first.KeyFile == second.KeyFile && first.KeyEnv == second.KeyEnv &&
		first.Password == second.Password && first.Timeout == second.Timeout &&
		a.folder == b.folder && aRead == bRead && aWrite == bWrite
}
