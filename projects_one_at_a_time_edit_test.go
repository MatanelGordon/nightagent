package main

import (
	"errors"
	"testing"
	"time"
)

// TestProjectOneAtATimeEdits: a project that is edited or removed while a step
// works in it. That step has the folder it works in and the one it goes on in.
func TestProjectOneAtATimeEdits(t *testing.T) {
	// x works in shop. Of cart, whose folder lies in that of shop, and of next,
	// one prompt each is ready.
	shop, cart, next := aloneAt("shop", "/srv/shop", true), aloneAt("cart", "/srv/shop/cart", false), aloneAt("next", "/srv/next", false)
	moved, off, removed, away := shop, shop, shop, shop
	moved.Path, off.OneAtATime, removed.State, away.Machine = "/srv/next/shop", false, projectStateRemoved, "nas"
	cartOn, cartMoved := cart, cart
	cartOn.OneAtATime, cartMoved.Path = true, "/srv/cart"
	relative, empty := cart, cart
	relative.Path, empty.Path = "shop/cart", ""
	for name, test := range map[string]struct {
		list           []project
		running, waits string
	}{
		"nothing changed":                        {[]project{shop, cart, next}, "x n", "c project 1a The shop"},
		"the folder of x is another one":         {[]project{moved, cart, next}, "x", "c project 1a The shop, n project 1a The shop"},
		"the folder of the one that waits":       {[]project{shop, cartMoved, next}, "x c n", ""},
		"the switch is off":                      {[]project{off, cart, next}, "x c n", ""},
		"the switch of x is off, the other on":   {[]project{off, cartOn, next}, "x n", "c project 1a The shop"},
		"the project of x was removed":           {[]project{removed, cart, next}, "x n", "c project 1a The shop"},
		"its folder is on another machine now":   {[]project{away, cart, next}, "x n", "c project 1a The shop"},
		"its entry is gone":                      {[]project{cart, next}, "x c n", ""},
		"its entry is gone, the other has it":    {[]project{cartOn, next}, "x n", "c project 1a The shop"},
		"the project that waits has no path":     {[]project{shop, empty, next}, "x c n", ""},
		"the project that waits has half a path": {[]project{shop, relative, next}, "x c n", ""},
		"the project that waits is not there":    {[]project{shop, next}, "x c n", ""},
		"both projects are removed":              {[]project{removed, func() project { p := cartOn; p.State = projectStateRemoved; return p }(), next}, "x c n", ""},
		"the one that waits is on the nas":       {[]project{shop, func() project { p := cartOn; p.Machine = "nas"; return p }(), next}, "x c n", ""},
		"the one that waits is not ready":        {[]project{shop, func() project { p := cartOn; p.State = "creating"; return p }(), next}, "x c n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := projectEngine(t, 3, shop, cart, next)
			r := projectRun(t, e, "x@shop a", "root b", "c@cart b root", "n@next c root")
			fanTick(e, r)
			e.projects.Projects = test.list
			fanEnd(e, r, "root", "done")
			fanTick(e, r)
			wantProject(t, e, r, "after the edit", test.running, test.waits)
		})
	}
	t.Run("the list cannot be used", func(t *testing.T) {
		e := projectEngine(t, 3, shop)
		r := projectRun(t, e, "x@shop a", "y@shop b")
		fanTick(e, r)
		wantProject(t, e, r, "before the fault", "x", "y project 1a The shop")
		e.projectsFault = errors.New("damaged")
		fanTick(e, r)
		wantProject(t, e, r, "with the fault", "x y", "")
	})
	t.Run("the pin is of another machine", func(t *testing.T) {
		e := projectEngine(t, 3, shop, cart)
		r := projectRun(t, e, "x@shop a", "c@cart b")
		fanTick(e, r)
		pin := *r.getStep("x.md").Project
		pin.Machine = "nas"
		r.getStep("x.md").Project = &pin
		e.projects.Projects = []project{removed, cart}
		fanTick(e, r)
		wantProject(t, e, r, "with x on the nas", "x c", "")
	})
	t.Run("the name is another one", func(t *testing.T) {
		e := projectEngine(t, 3, shop)
		r := projectRun(t, e, "x@shop a", "y@shop b")
		fanTick(e, r)
		named := shop
		named.Name = "Web shop"
		e.projects.Projects = []project{named}
		wantProject(t, e, r, "after the new name", "x", "y project 1a Web shop")
	})
}

// TestProjectOneAtATimeAtWork: two steps that work in one project go on both,
// though the switch is on by now. If they waited, they would wait for ever.
func TestProjectOneAtATimeAtWork(t *testing.T) {
	e := projectEngine(t, 3, aloneAt("shop", "/srv/shop", false))
	r := projectRun(t, e, "x@shop a", "y@shop b", "z@shop c x")
	fanTick(e, r)
	wantProject(t, e, r, "with the switch off", "x y", "")
	e.projects.Projects = []project{aloneAt("shop", "/srv/shop", true)}
	fanEnd(e, r, "x", "retrying")
	fanEnd(e, r, "y", "waiting_for_budget")
	fanTick(e, r)
	wantProject(t, e, r, "with the switch on", "x y", "")
	fanEnd(e, r, "x", "done")
	fanTick(e, r)
	wantProject(t, e, r, "after x", "y", "z project 1b The shop")
}

// TestProjectOneAtATimeForReal: an engine that runs, with three lanes and a
// harness that takes its time. The attempts of two prompts in one project do
// not overlap. With the switch off they do, so the test can tell.
func TestProjectOneAtATimeForReal(t *testing.T) {
	for _, alone := range []bool{true, false} {
		t.Run(map[bool]string{true: "on", false: "off"}[alone], func(t *testing.T) {
			command, out := fanHarness(t, "0.5")
			s := quietSettings(t, func(c config) {
				c["harness"]["command"] = command
				c["chains"]["max_parallel_chains"] = 3
			})
			shop := shopAt(projectFolderIn(t, s, "shop"))
			shop.OneAtATime = alone
			storedProjects(t, s, shop)
			e, id := startNight(t, s, map[string]string{"1a-x.md": promptWith("project: shop", "Work of x"), "1b-y.md": promptWith("project: shop", "Work of y")})
			r := finish(t, e, id, ended)
			x, y := r.Steps[0], r.Steps[1]
			if x.Status != "done" || y.Status != "done" || x.Attempts != 1 || y.Attempts != 1 {
				t.Fatalf("x is %s and y is %s: %+v", x.Status, y.Status, y.Events)
			}
			if _, most := fanStarts(t, out); alone != (most == 1) || alone == y.Started.Before(x.Finished) {
				t.Fatalf("%d at once: x from %s to %s, y from %s", most, x.Started.Format(time.StampMilli), x.Finished.Format(time.StampMilli), y.Started.Format(time.StampMilli))
			}
		})
	}
}
