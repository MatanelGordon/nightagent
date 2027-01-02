package main

import "testing"

// TestProjectOneAtATimeLabel: the step that has the folder is named by its
// number and letter only when it came from the Queue. A prompt that runs by its
// file name has no number, so it is named by its file name.
func TestProjectOneAtATimeLabel(t *testing.T) {
	for name, c := range map[string]struct {
		lines   []string
		done    string
		running string
		waits   string
	}{
		"the default chain":     {[]string{"1-plan@shop default", "1b-docs@shop b"}, "", "1-plan", "1b-docs project 1-plan The shop"},
		"a source in the chain": {[]string{"1a-plan@shop team.a", "1b-docs@shop team.b"}, "", "1a-plan", "1b-docs project 1a-plan The shop"},
		"a later step":          {[]string{"2a-build@shop a", "4a-docs@shop a 2a-build", "5b-x@shop b 2a-build"}, "2a-build", "4a-docs", "5b-x project 4a-docs The shop"},
	} {
		t.Run(name, func(t *testing.T) {
			e := projectEngine(t, 3, aloneAt("shop", "/srv/shop", true))
			r := projectRun(t, e, c.lines...)
			for _, p := range r.Steps {
				p.Number = 0
			}
			fanTick(e, r)
			if c.done != "" {
				fanEnd(e, r, c.done, "done")
				fanTick(e, r)
			}
			wantProject(t, e, r, "by file name", c.running, c.waits)
		})
	}
}

// A step from the Queue has its number, and the label says it with its letter.
func TestProjectOneAtATimeLabelFromQueue(t *testing.T) {
	e := projectEngine(t, 3, aloneAt("shop", "/srv/shop", true))
	r := projectRun(t, e, "x@shop a", "y@shop b")
	r.Steps[0].Number = 3
	fanTick(e, r)
	wantProject(t, e, r, "from the Queue", "x", "y project 3a The shop")
}
