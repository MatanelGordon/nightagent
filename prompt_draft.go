package main

import (
	"fmt"
	"path/filepath"
	"regexp"
)

// draftName is the name under which a prompt waits as a draft, which no start
// takes: name itself where files do not run by their names or name fits no
// step, or else name without its position.
func draftName(pattern *regexp.Regexp, byName bool, name string) string {
	if !byName || !pattern.MatchString(name) {
		return name
	}
	draft := pattern.FindStringSubmatch(name)[3] + filepath.Ext(name)
	if !safeName(draft) { // Nothing but the position, as in 1a.md.
		draft = name
	}
	if pattern.MatchString(draft) {
		draft = "draft-" + draft
	}
	return draft
}

// checkDraftName refuses a draft that a start would take all the same, which
// takes a chains.pattern without ^.
func checkDraftName(pattern *regexp.Regexp, byName bool, name string) error {
	if byName && pattern.MatchString(name) {
		return wrongInput{fmt.Errorf("%s cannot be a draft, because its name fits chains.pattern and so the next start would run it. Choose another name", name)}
	}
	return nil
}
