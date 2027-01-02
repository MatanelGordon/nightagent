package main

import "slices"

// claimEnd is what becomes of a claimed file. A claim says that nobody else has
// the file, never that it ran: only the digests in run.json say that.
type claimEnd int

const (
	claimBack   claimEnd = iota // its text did not run: back to the folder
	claimDelete                 // its text ran and nobody writes to it
	claimAside                  // nobody can say whether its text ran
	claimStays                  // not decided now: the next Begin decides
)

// claimState says what a look at a claimed file gave.
type claimState int

const (
	claimRead       claimState = iota // its whole text was read
	claimUnsettled                    // it changes, or the connection or the time was lost
	claimUnreadable                   // it cannot be read, and a later look will not help
)

// claimText is a claimed file as it is now. rested says that nobody changed it
// for long enough that no upload can still have it open.
type claimText struct {
	digest string
	state  claimState
	rested bool
}

// claimEndOf decides about a claimed file that is still there. texts are the
// digests the run has of it (sourceStart.textsOf). Only a text that the run has
// is deleted: a name, a size or a time is never a reason for that.
func claimEndOf(texts []string, now claimText) claimEnd {
	switch {
	case len(texts) == 0:
		return claimBack
	case now.state == claimUnsettled:
		return claimStays
	case now.state == claimUnreadable:
		return claimAside
	case now.digest != "" && slices.Contains(texts, now.digest):
		if now.rested {
			return claimDelete
		}
		return claimStays
	case slices.Contains(texts, ""):
		// A step from before digests were recorded may have run this text.
		return claimAside
	}
	return claimBack
}
