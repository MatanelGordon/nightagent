package main

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// placePaths are the folders of the projects of a random run: one, one in it,
// one in that, a sibling whose name begins the same, and one apart.
var placePaths = []string{"/srv/shop", "/srv/shop/cart", "/srv/shop/cart/api", "/srv/shop2", "/srv/other"}

// randomRun is one generated run and what happens to it.
type randomRun struct {
	*testing.T
	rand *rand.Rand
	e    *engine
	r    *run
	tick int
}

// newRandomRun makes the run in memory. Its prompts are empty, so an attempt
// ends before a harness starts.
func newRandomRun(t *testing.T, e *engine, seed int64) *randomRun {
	t.Helper()
	g := &randomRun{T: t, rand: rand.New(rand.NewSource(seed)), e: e}
	e.s.values["chains"]["max_parallel_chains"] = 1 + g.rand.Intn(4)
	e.projects.Projects = nil
	for i, path := range placePaths[:4] {
		e.projects.Projects = append(e.projects.Projects, aloneAt(fmt.Sprintf("p%d", i), path, g.rand.Intn(2) == 0))
	}
	g.r = &run{ID: fmt.Sprintf("seed-%d", seed), Trigger: "immediate", Started: time.Now()}
	archive := filepath.Join(e.s.folder("archive"), g.r.ID)
	must(t, os.MkdirAll(archive, 0700))
	must(t, os.MkdirAll(filepath.Dir(e.statePath(g.r.ID)), 0700))
	for i := range 2 + g.rand.Intn(6) {
		p := &step{Name: fmt.Sprintf("s%d.md", i), Chain: string(rune('a' + g.rand.Intn(4))), RequiresSuccess: boolRef(g.rand.Intn(4) == 0), Status: "queued"}
		for _, parent := range g.r.Steps {
			if g.rand.Intn(4) == 0 {
				p.After = append(p.After, parent.Name)
			}
		}
		if at := g.rand.Intn(5); at < 4 {
			p.Project = pinNow(t, e, fmt.Sprintf("p%d", at))
		}
		must(t, os.WriteFile(filepath.Join(archive, p.Name), nil, 0600))
		g.r.Steps = append(g.r.Steps, p)
	}
	e.runs = append([]*run{g.r}, e.runs...)
	return g
}

func (g *randomRun) working(p *step) bool {
	return p.Status == "running" || p.Status == "retrying" || p.Status == "waiting_for_budget" || g.e.workers[job{g.r.ID, p.Name}] != nil
}

// clash says by the words of the rule, without the code of the engine, that p
// must not start while q has its folder.
func (g *randomRun) clash(p, q *step) bool {
	if p == q || p.Project == nil || q.Project == nil {
		return false
	}
	entry := func(id string) (found project) {
		for _, one := range g.e.projects.Projects {
			if one.ID == id {
				found = one
			}
		}
		return found
	}
	mine, other := entry(p.Project.ID), entry(q.Project.ID)
	if mine.State != "active" || !mine.OneAtATime && !other.OneAtATime {
		return false
	}
	folders := []string{q.Project.Path}
	if other.State == "active" {
		folders = append(folders, other.Path)
	}
	return slices.ContainsFunc(folders, func(folder string) bool {
		return strings.HasPrefix(folder+"/", mine.Path+"/") || strings.HasPrefix(mine.Path+"/", folder+"/")
	})
}

// expected is what the next tick does: the steps that it starts and what every
// other one that is ready waits for.
func (g *randomRun) expected() (starts []string, waits map[string]string) {
	waits = map[string]string{}
	verdicts, _ := g.e.verdictsOf(g.r)
	has, again, held := map[*step]bool{}, map[*step]bool{}, 0
	for _, p := range g.r.Steps {
		again[p] = p.Status == "queued" && p.Attempts > 0
		if has[p] = g.working(p); has[p] {
			held++
		}
	}
	for i, p := range g.r.Steps {
		if p.Status != "queued" || verdicts[i] != verdictRun {
			continue
		}
		at := slices.IndexFunc(g.r.Steps, func(q *step) bool { return (has[q] || again[q] && !again[p]) && g.clash(p, q) })
		switch {
		case at >= 0:
			waits[p.Name] = "project " + g.r.Steps[at].Name
		case held >= g.e.s.integer("chains", "max_parallel_chains"):
			waits[p.Name] = "lane"
		default:
			starts, held = append(starts, p.Name), held+1
			has[p], again[p] = true, false
		}
	}
	return starts, waits
}

// advance does one tick, and checks what started and what the API said before.
func (g *randomRun) advance() {
	g.Helper()
	g.tick++
	starts, waits := g.expected()
	said := map[string]string{}
	for name, wait := range g.e.waitWords(g.r) {
		if said[name] = wait.WaitsFor; wait.Behind != nil {
			said[name] += " " + wait.Behind.Step
		}
	}
	if fmt.Sprint(said) != fmt.Sprint(waits) {
		g.Fatalf("%s, tick %d: the API says %v, want %v\n%s", g.r.ID, g.tick, said, waits, g)
	}
	if len(starts) == 0 && len(waits) > 0 && !slices.ContainsFunc(g.r.Steps, g.working) {
		g.Fatalf("%s, tick %d: nothing works and nothing starts: %v\n%s", g.r.ID, g.tick, waits, g)
	}
	before, queued := g.String(), map[string]bool{}
	for _, p := range g.r.Steps {
		queued[p.Name] = p.Status == "queued"
	}
	fanTick(g.e, g.r)
	must(g.T, g.e.fault)
	var started []string
	for _, p := range g.r.Steps {
		if queued[p.Name] && p.Status == "running" {
			started = append(started, p.Name)
		}
	}
	if !slices.Equal(started, starts) {
		g.Fatalf("%s, tick %d: started %v, want %v\nbefore:\n%s", g.r.ID, g.tick, started, starts, before)
	}
}

func (g *randomRun) String() string {
	var lines []string
	for _, p := range g.r.Steps {
		lines = append(lines, fmt.Sprintf("%s %s after %v, %s, attempts %d, worker %t, project %+v", p.Name, p.Chain, p.After, p.Status, p.Attempts, g.e.workers[job{g.r.ID, p.Name}] != nil, p.Project))
	}
	for _, p := range g.e.projects.Projects {
		lines = append(lines, fmt.Sprintf("%s %s %s one at a time %t", p.ID, p.Path, p.State, p.OneAtATime))
	}
	return strings.Join(lines, "\n")
}

// end ends the worker of a step and gives the step this status.
func (g *randomRun) end(p *step, state string) {
	j := job{g.r.ID, p.Name}
	if cancel := g.e.workers[j]; cancel != nil {
		cancel()
		delete(g.e.workers, j)
	}
	if p.Status != "canceled" {
		transition(g.r, p, change{state: state}, time.Now())
	}
}

// happen lets something happen to a step and to a project, or a restart.
func (g *randomRun) happen() {
	p := g.r.Steps[g.rand.Intn(len(g.r.Steps))]
	switch g.rand.Intn(12) {
	case 0, 1, 2:
		if g.working(p) {
			g.end(p, "done")
		}
	case 3:
		if g.working(p) {
			g.end(p, "failed")
		}
	case 4, 5:
		if g.working(p) {
			g.end(p, []string{"retrying", "waiting_for_budget"}[g.rand.Intn(2)])
			p.Next = time.Now().Add(time.Duration(g.rand.Intn(2)) * time.Hour)
		}
	case 6:
		p.Next = time.Time{}
	case 7: // both are refused when the state of the step does not fit
		_ = g.e.control(g.r, p, "cancel")
	case 8:
		_ = g.e.control(g.r, p, []string{"retry", "rerun"}[g.rand.Intn(2)])
	case 9:
		for _, q := range g.r.Steps {
			if g.e.workers[job{g.r.ID, q.Name}] != nil {
				g.end(q, "queued")
			}
		}
	default:
		list := slices.Clone(g.e.projects.Projects)
		one := &list[g.rand.Intn(len(list))]
		switch g.rand.Intn(4) {
		case 0:
			one.Path = placePaths[g.rand.Intn(len(placePaths))]
		case 1:
			one.State = []string{projectActive, projectStateRemoved}[g.rand.Intn(2)]
		default:
			one.OneAtATime = !one.OneAtATime
		}
		g.e.projects.Projects = list
	}
}

// drain lets the workers of the run end.
func (g *randomRun) drain() {
	for _, cancel := range g.e.workers {
		cancel()
	}
	g.e.mu.Unlock()
	g.e.tasks.Wait()
	g.e.mu.Lock()
	g.e.runs, g.e.fault = nil, nil
	clear(g.e.workers)
}

// memoryFolder is a folder in memory where the machine has one, because each
// change of a step is synced to the disk.
func memoryFolder(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/dev/shm", "nightagent-test-*")
	if err != nil {
		return t.TempDir()
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// TestProjectOneAtATimeRandom: whatever happens to a run, no step starts beside
// one that it has to wait for, something always goes on, and the run finishes.
// What the API says agrees with the next tick.
func TestProjectOneAtATimeRandom(t *testing.T) {
	dir := memoryFolder(t)
	e := idleEngine(t, quietSettings(t, func(c config) {
		c["folders"]["results"], c["folders"]["archive"] = filepath.Join(dir, "results"), filepath.Join(dir, "archive")
	}))
	e.mu.Lock()
	t.Cleanup(e.mu.Unlock)
	waited := 0
	for seed := range int64(200) {
		g := newRandomRun(t, e, seed)
		for g.tick < 25 && g.r.Finished.IsZero() {
			for range 1 + g.rand.Intn(2) {
				g.happen()
			}
			g.advance()
			waited += len(strings.Fields(fanSteps(e, g.r, "project")))
		}
		// From here every attempt succeeds at once: one tick for each step is enough.
		for range len(g.r.Steps) + 2 {
			for _, p := range g.r.Steps {
				if p.Next = (time.Time{}); g.working(p) {
					g.end(p, "done")
				}
			}
			if g.r.Finished.IsZero() {
				g.advance()
			}
		}
		if g.r.Finished.IsZero() || slices.ContainsFunc(g.r.Steps, func(p *step) bool { return !terminal(p.Status) }) {
			t.Fatalf("seed %d: the run did not finish\n%s", seed, g)
		}
		g.drain()
	}
	if waited == 0 {
		t.Fatal("no step waited for its project")
	}
}
