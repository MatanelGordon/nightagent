package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What the tests of a share that goes away need, on a real engine.

const everyMinute = `{"type":"cron","expression":"* * * * *"}`

// calculated finishes the calculations of the next dates. The loop of the
// service is one of the tasks of the engine, so it cannot wait for them all.
func calculated(t *testing.T, e *engine) {
	t.Helper()
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		e.mu.Lock()
		e.recurring.startCalculations()
		open := 0
		for _, item := range e.recurring.items {
			if item.calculating || !item.record.Pending.IsZero() {
				open++
			}
		}
		e.mu.Unlock()
		if open == 0 {
			return
		}
	}
	t.Fatal("the next dates were not calculated")
}

// dispatched runs the dispatcher at a time and returns how many runs there are.
func dispatched(e *engine, at time.Time) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.recurring.dispatch(at)
	return len(e.runs)
}

// recordOf is the file of the record of a schedule, as it is.
func recordOf(t *testing.T, e *engine, id string) string {
	t.Helper()
	b, err := os.ReadFile(e.recurring.store.path(id))
	must(t, err)
	return string(b)
}

// shareAway takes the folder of the schedules away, as an unmounted share does.
func shareAway(t *testing.T, root string) {
	t.Helper()
	must(t, os.Rename(root, root+"-away"))
}

// shareBack puts the folder that shareAway took back.
func shareBack(t *testing.T, root string) {
	t.Helper()
	must(t, os.RemoveAll(root))
	must(t, os.Rename(root+"-away", root))
}

// startedAgain closes the engine and starts the schedules of a new one.
func startedAgain(t *testing.T, e *engine, s *settings) *engine {
	t.Helper()
	e = restarted(t, e, s)
	must(t, e.startRecurring())
	scanned(e)
	return e
}

// nightly starts the engine with the schedule nightly, which names the project shop.
func nightly(t *testing.T) (*engine, string) {
	t.Helper()
	e, _ := useEngine(t)
	scheduleByHand(t, e, "nightly", settingsJSON("Nightly", true, farInterval), inShop)
	calculated(t, e)
	return e, e.recurring.root
}

const noneKnown = "none of the schedules that it knew"

// The ticket: an empty folder stands in for the share while NightAgent runs.
func TestProjectUseShareReplacedThenRestarted(t *testing.T) {
	e, root := nightly(t)
	s := e.s
	before := recordOf(t, e, "nightly")
	shareAway(t, root)
	must(t, os.Mkdir(root, 0750))
	scanned(e)
	scanned(e)
	if got := recordOf(t, e, "nightly"); got != before {
		t.Fatalf("the scans changed the record:\n%s\nwas\n%s", got, before)
	}
	for i := 1; i <= 2; i++ {
		e = startedAgain(t, e, s)
		scanned(e)
		if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); !strings.Contains(refused.Error, noneKnown) {
			t.Errorf("start %d: %q", i, refused.Error)
		}
		if got := usedNow(t, e).words(); got != "1 unknown" {
			t.Errorf("start %d: status.in_use is %q", i, got)
		}
		if got := recordOf(t, e, "nightly"); got != before {
			t.Fatalf("start %d: the record changed:\n%s\nwas\n%s", i, got, before)
		}
		if _, err := os.Lstat(filepath.Join(e.recurring.store.dir, awayMarker)); err != nil {
			t.Errorf("start %d: no marker: %v", i, err)
		}
	}
	e.close()
	shareBack(t, root)
	e = startedAgain(t, e, s)
	if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); strings.Contains(refused.Error, "none of the schedules") || !strings.Contains(refused.Error, "A schedule uses it") {
		t.Errorf("with the share: %q", refused.Error)
	}
	if got := recordOf(t, e, "nightly"); got != before {
		t.Errorf("the record after the share came back:\n%s\nwas\n%s", got, before)
	}
}

// While NightAgent runs, status and removal say the same.
func TestProjectUseShareReplacedWhileRunning(t *testing.T) {
	e, root := nightly(t)
	shareAway(t, root)
	must(t, os.Mkdir(root, 0750))
	scanned(e)
	used := usedNow(t, e)
	if len(used.Unknown) != 1 || !strings.Contains(used.Unknown[0], "not the one that NightAgent opened") {
		t.Errorf("status.in_use is %q %q", used.words(), used.Unknown)
	}
	if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); !strings.Contains(refused.Error, "not the one that NightAgent opened") {
		t.Errorf("the refusal: %q", refused.Error)
	}
}

// A schedule that the records know and the start did not find is listed, and
// nothing about it changes.
func TestProjectUseShareMissingAtStart(t *testing.T) {
	e, root := nightly(t)
	s := e.s
	scheduleByHand(t, e, "other", settingsJSON("Other", true, everyMinute), "Work")
	calculated(t, e)
	before := recordOf(t, e, "nightly") + recordOf(t, e, "other")
	e.close()
	must(t, os.Rename(root, root+"-away"))
	e = startedAgain(t, e, s)
	r := e.recurring
	for i := 0; i < 3; i++ {
		scanned(e)
	}
	e.mu.Lock()
	r.refresh(time.Now()) // a change of the settings
	state, issue := r.state(r.items["other"], time.Now())
	view := r.view(r.items["other"], nil, time.Now())
	delay := r.scanDelay()
	e.mu.Unlock()
	calculated(t, e)
	if state != "blocked" || issue == nil || issue.Code != "storage_unavailable" || issue.Message != schedulesAway || view.NextAt != nil {
		t.Errorf("state %s, issue %+v, next_at %v", state, issue, view.NextAt)
	}
	if delay != e.s.duration("recurring", "scan_interval") {
		t.Errorf("the next scan is in %s", delay)
	}
	if got := recordOf(t, e, "nightly") + recordOf(t, e, "other"); got != before {
		t.Errorf("the records changed:\n%s\nwere\n%s", got, before)
	}
	if n := dispatched(e, time.Now().Add(2*time.Hour)); n != 0 {
		t.Errorf("%d runs", n)
	}
}

// All schedules were removed while NightAgent was off. A new schedule is the
// way out, and the next start retires the old ones.
func TestProjectUseShareWayOut(t *testing.T) {
	e, root := nightly(t)
	s := e.s
	e.close()
	must(t, os.RemoveAll(filepath.Join(root, "nightly")))
	e = startedAgain(t, e, s)
	if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); !strings.Contains(refused.Error, noneKnown) {
		t.Fatalf("the refusal: %q", refused.Error)
	}
	scheduleByHand(t, e, "fresh", settingsJSON("Fresh", true, everyMinute), "Work")
	calculated(t, e)
	e.mu.Lock()
	state, _ := e.recurring.state(e.recurring.items["fresh"], time.Now())
	e.mu.Unlock()
	if state != "scheduled" {
		t.Errorf("the new schedule is %s", state)
	}
	if n := dispatched(e, time.Now().Add(2*time.Hour)); n != 1 {
		t.Errorf("%d runs after the new schedule was due", n)
	}
	e = startedAgain(t, e, s)
	retired(t, e, "nightly")
	if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
		t.Errorf("after the restart: %d %s", response.Code, response.Body)
	}
}

// The mark that says "away" cannot be written. The records still are not
// retired, so the next start knows as well.
func TestProjectUseShareMarkerNotWritten(t *testing.T) {
	e, root := nightly(t)
	s := e.s
	before := recordOf(t, e, "nightly")
	e.close()
	shareAway(t, root)
	wasWritten := writeAwayMarker
	t.Cleanup(func() { writeAwayMarker = wasWritten })
	writeAwayMarker = func(string) error { return os.ErrPermission }
	e = startedAgain(t, e, s)
	scanned(e)
	if got := recordOf(t, e, "nightly"); got != before {
		t.Errorf("the record changed:\n%s\nwas\n%s", got, before)
	}
	writeAwayMarker = wasWritten
	e = startedAgain(t, e, s)
	if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); !strings.Contains(refused.Error, noneKnown) {
		t.Errorf("at the next start: %q", refused.Error)
	}
}

// A damaged record is known too: nobody can tell what was in it.
func TestProjectUseShareDamagedRecord(t *testing.T) {
	e, root := nightly(t)
	s := e.s
	path := e.recurring.store.path("nightly")
	e.close()
	write(t, path, "{not json")
	shareAway(t, root)
	e = startedAgain(t, e, s)
	if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); !strings.Contains(refused.Error, noneKnown) {
		t.Errorf("the refusal: %q", refused.Error)
	}
}

// A lock file that somebody removed does not make the folder another one.
func TestProjectUseShareLockFileRemoved(t *testing.T) {
	e, root := nightly(t)
	scheduleByHand(t, e, "other", settingsJSON("Other", true, everyMinute), "Work")
	calculated(t, e)
	must(t, os.Remove(filepath.Join(root, ".nightagent.lock")))
	scanned(e)
	if n := dispatched(e, time.Now().Add(2*time.Hour)); n != 1 {
		t.Errorf("%d runs", n)
	}
	refused := wantInUse(t, deleteProject(t, e, "shop", "{}"))
	if !strings.Contains(refused.Error, "A schedule uses it") {
		t.Errorf("the refusal: %q", refused.Error)
	}
}

// A folder that cannot be read for a while, then an empty one at the next start.
func TestProjectUseShareUnreadableThenEmpty(t *testing.T) {
	e, root := nightly(t)
	s := e.s
	before := recordOf(t, e, "nightly")
	shareAway(t, root)
	write(t, root, "a file in its place")
	scanned(e)
	scanned(e)
	e.close()
	must(t, os.Remove(root))
	e = startedAgain(t, e, s)
	if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); !strings.Contains(refused.Error, noneKnown) {
		t.Errorf("the refusal: %q", refused.Error)
	}
	if got := recordOf(t, e, "nightly"); got != before {
		t.Errorf("the record changed:\n%s\nwas\n%s", got, before)
	}
}

// Schedules that are removed in the right folder are retired, and the project is free.
func TestProjectUseShareRemovedByHand(t *testing.T) {
	for name, remove := range map[string][]string{"one of two": {"nightly"}, "all of them": {"nightly", "other"}} {
		t.Run(name, func(t *testing.T) {
			e, root := nightly(t)
			scheduleByHand(t, e, "other", settingsJSON("Other", true, farInterval), "Work")
			for _, id := range remove {
				must(t, os.RemoveAll(filepath.Join(root, id)))
			}
			for _, id := range remove {
				retired(t, e, id)
			}
			if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
				t.Errorf("%d %s", response.Code, response.Body)
			}
		})
	}
}

// The Schedules API writes nothing into a folder that is not the opened one, and
// does not overwrite what it knows of a missing schedule.
func TestRecurringShareAPI(t *testing.T) {
	c := apiFor(t, nil)
	tag := c.want(c.send("POST", "/api/schedules", scheduleBody("review", settingsJSON("Review", true, farInterval), "Work")), 201, "").Header().Get("ETag")
	body := scheduleBody("review", settingsJSON("Renamed", true, farInterval), "Other")
	refusedEverywhere := func(when string) {
		t.Helper()
		c.want(c.send("POST", "/api/schedules", scheduleBody("fresh", settingsJSON("Fresh", true, farInterval), "Work")), http.StatusServiceUnavailable, "storage_unavailable")
		c.want(c.send("PUT", "/api/schedules/review", body, "If-Match", tag), http.StatusServiceUnavailable, "storage_unavailable")
		c.want(c.send("GET", "/api/schedules/review", ""), http.StatusServiceUnavailable, "storage_unavailable")
		c.want(c.send("POST", "/api/schedules/review/recalculate", "{}", "If-Match", tag), http.StatusServiceUnavailable, "storage_unavailable")
	}
	root := c.root
	shareAway(t, root)
	must(t, os.Mkdir(root, 0750))
	scanned(c.e)
	refusedEverywhere("replaced")
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Errorf("the other folder has %v (%v)", entries, err)
	}
	shareBack(t, root)

	// Missing at a start: the folder is another one.
	c.e.close()
	shareAway(t, root)
	e := engineFor(t, c.e.s)
	t.Cleanup(e.close)
	must(t, e.startRecurring())
	c = &apiClient{t, e, e.handler(), root}
	scanned(e)
	c.want(c.send("GET", "/api/schedules/review", ""), http.StatusServiceUnavailable, "storage_unavailable")
	c.want(c.send("PUT", "/api/schedules/review", body, "If-Match", tag), http.StatusServiceUnavailable, "storage_unavailable")
	c.want(c.send("POST", "/api/schedules", body), http.StatusServiceUnavailable, "storage_unavailable")
	c.want(c.send("POST", "/api/schedules/review/recalculate", "{}", "If-Match", tag), http.StatusServiceUnavailable, "storage_unavailable")
	if _, err := os.Stat(filepath.Join(root, "review")); err == nil {
		t.Errorf("a folder review was written")
	}
	status := c.want(c.send("GET", "/api/schedules/review/status", ""), 200, "")
	if status.body["state"] != "blocked" || status.body["next_at"] != nil {
		t.Errorf("status: %s", status.Body)
	}
	c.want(c.send("POST", "/api/schedules", scheduleBody("fresh", settingsJSON("Fresh", true, farInterval), "Work")), 201, "")
}

// movedTo copies the schedules of a folder to another one and puts that in its
// place, as a share that is mounted again as another file system.
func movedTo(t *testing.T, from, root string) {
	t.Helper()
	fresh := root + "-fresh"
	must(t, os.CopyFS(fresh, os.DirFS(from)))
	must(t, os.RemoveAll(root))
	must(t, os.Rename(fresh, root))
}

func issueNow(e *engine) *scheduleError {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.recurring.issue()
}

// A share that is mounted after the start: the schedules go on without a restart,
// with the dates they had.
func TestProjectUseShareMountedLate(t *testing.T) {
	e, root := nightly(t)
	s, before := e.s, recordOf(t, e, "nightly")
	e.close()
	shareAway(t, root)
	e = startedAgain(t, e, s)
	if issue := issueNow(e); issue == nil || issue.Message != schedulesAway {
		t.Fatalf("without the share: %+v", issue)
	}
	got := captureEvents(t)
	movedTo(t, root+"-away", root)
	scanned(e)
	if issue := issueNow(e); issue != nil {
		t.Errorf("with the share: %+v", issue)
	}
	if after := recordOf(t, e, "nightly"); after != before {
		t.Errorf("the record changed:\n%s\nwas\n%s", after, before)
	}
	one(t, got, "schedule.resumed")
	if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); !strings.Contains(refused.Error, "A schedule uses it") || usedNow(t, e).words() != "schedule nightly Nightly true" {
		t.Errorf("the refusal: %q", refused.Error)
	}
	if exists(filepath.Join(e.recurring.store.dir, awayMarker)) {
		t.Error("the marker is still there")
	}
	// The folder of now has the lock: no other NightAgent can take it.
	if lock, err := lockFile(filepath.Join(root, ".nightagent.lock")); err == nil {
		_ = lock.Close()
		t.Error("the folder has no lock")
	}
}

// A share that comes back as another file system while NightAgent runs.
func TestProjectUseShareBackAsAnother(t *testing.T) {
	e, root := nightly(t)
	before := recordOf(t, e, "nightly")
	shareAway(t, root)
	must(t, os.Mkdir(root, 0750))
	scanned(e)
	if issue := issueNow(e); issue == nil || issue.Message != schedulesElsewhere {
		t.Fatalf("without the share: %+v", issue)
	}
	movedTo(t, root+"-away", root)
	scanned(e)
	if issue := issueNow(e); issue != nil || recordOf(t, e, "nightly") != before {
		t.Errorf("with the share: %+v\n%s\nwas\n%s", issue, recordOf(t, e, "nightly"), before)
	}
	if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); !strings.Contains(refused.Error, "A schedule uses it") {
		t.Errorf("the refusal: %q", refused.Error)
	}
}

// Another folder with schedules that nobody knows, or one that another NightAgent
// has, is not taken.
func TestProjectUseShareNotTaken(t *testing.T) {
	for name, fill := range map[string]func(*testing.T, string){
		"other schedules": func(t *testing.T, root string) {
			writeSchedule(t, root, "stranger", filesFor(settingsJSON("Stranger", true, farInterval), "Work"))
		},
		"another NightAgent": func(t *testing.T, root string) {
			writeSchedule(t, root, "nightly", filesFor(settingsJSON("Nightly", true, farInterval), inShop))
			lock, err := lockFile(filepath.Join(root, ".nightagent.lock"))
			must(t, err)
			t.Cleanup(func() { _ = lock.Close() })
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, root := nightly(t)
			before := recordOf(t, e, "nightly")
			fresh := root + "-fresh"
			must(t, os.Mkdir(fresh, 0750))
			fill(t, fresh)
			shareAway(t, root)
			must(t, os.Rename(fresh, root))
			scanned(e)
			if issue := issueNow(e); issue == nil || issue.Message != schedulesElsewhere || recordOf(t, e, "nightly") != before {
				t.Errorf("issue %+v, record\n%s", issue, recordOf(t, e, "nightly"))
			}
		})
	}
}

// A first start before the share is mounted: nothing is known, so nothing can be lost.
func TestProjectUseShareFirstMountedLate(t *testing.T) {
	e, _ := useEngine(t)
	root := e.recurring.root
	shareAway(t, root)
	writeSchedule(t, root, "nightly", filesFor(settingsJSON("Nightly", true, farInterval), inShop))
	scanned(e)
	scanned(e)
	if got := usedNow(t, e).words(); got != "schedule nightly Nightly true" || issueNow(e) != nil {
		t.Errorf("status.in_use is %q, issue %+v", got, issueNow(e))
	}
}

// The opened folder itself is filled after the start, one schedule after the other.
func TestProjectUseShareFilledLate(t *testing.T) {
	e, root := nightly(t)
	s := e.s
	scheduleByHand(t, e, "other", settingsJSON("Other", true, farInterval), "Work")
	calculated(t, e)
	before := recordOf(t, e, "nightly")
	e.close()
	shareAway(t, root)
	e = startedAgain(t, e, s)
	must(t, os.CopyFS(filepath.Join(root, "other"), os.DirFS(filepath.Join(root+"-away", "other"))))
	scanned(e)
	if issue := issueNow(e); issue == nil || recordOf(t, e, "nightly") != before {
		t.Errorf("with one of two: %+v\n%s", issue, recordOf(t, e, "nightly"))
	}
	must(t, os.CopyFS(filepath.Join(root, "nightly"), os.DirFS(filepath.Join(root+"-away", "nightly"))))
	scanned(e)
	if issue := issueNow(e); issue != nil || recordOf(t, e, "nightly") != before {
		t.Errorf("with both: %+v\n%s", issue, recordOf(t, e, "nightly"))
	}
}

// An earlier release retired the records while the share was away, so only its
// marker says that there are schedules. The share that is mounted later ends that.
func TestProjectUseShareMarkerOnly(t *testing.T) {
	e, _ := useEngine(t)
	s, root := e.s, e.recurring.root
	write(t, filepath.Join(e.recurring.store.dir, awayMarker), "")
	e = startedAgain(t, e, s)
	if refused := wantInUse(t, deleteProject(t, e, "shop", "{}")); !strings.Contains(refused.Error, noneKnown) {
		t.Errorf("without the share: %q", refused.Error)
	}
	shareAway(t, root)
	writeSchedule(t, root, "nightly", filesFor(settingsJSON("Nightly", true, farInterval), inShop))
	scanned(e)
	scanned(e)
	if got := usedNow(t, e).words(); got != "schedule nightly Nightly true" || issueNow(e) != nil {
		t.Errorf("with the share: %q, issue %+v", got, issueNow(e))
	}
}

// A folder that has only a part of the known schedules is not taken, as an old copy
// under the mount point or a folder that is still being filled: the others would
// count as removed.
func TestProjectUseSharePartNotTaken(t *testing.T) {
	e, root := nightly(t)
	scheduleByHand(t, e, "other", settingsJSON("Other", true, farInterval), "Work")
	calculated(t, e)
	before := recordOf(t, e, "nightly") + recordOf(t, e, "other")
	shareAway(t, root)
	must(t, os.CopyFS(filepath.Join(root, "other"), os.DirFS(filepath.Join(root+"-away", "other"))))
	for range 3 {
		scanned(e)
	}
	if issue := issueNow(e); issue == nil || issue.Message != schedulesElsewhere || recordOf(t, e, "nightly")+recordOf(t, e, "other") != before {
		t.Errorf("with one of two: %+v\n%s", issue, recordOf(t, e, "nightly"))
	}
	wantInUse(t, deleteProject(t, e, "shop", "{}"))
	must(t, os.CopyFS(filepath.Join(root, "nightly"), os.DirFS(filepath.Join(root+"-away", "nightly"))))
	scanned(e)
	if issue := issueNow(e); issue != nil || recordOf(t, e, "nightly")+recordOf(t, e, "other") != before {
		t.Errorf("with both: %+v\n%s", issue, recordOf(t, e, "nightly"))
	}
}

// The share goes away again while a scan decides whether to take its folder.
func TestProjectUseShareGoesWhileTaken(t *testing.T) {
	e, root := nightly(t)
	before := recordOf(t, e, "nightly")
	fresh := root + "-fresh"
	must(t, os.CopyFS(fresh, os.DirFS(root)))
	looked := false
	hookOnce(t, &folderLooked, func() {
		looked = true
		must(t, os.Rename(root, root+"-gone"))
		must(t, os.Mkdir(root, 0750))
	})
	shareAway(t, root)
	must(t, os.Rename(fresh, root))
	for range 3 {
		scanned(e)
	}
	if issue := issueNow(e); !looked || issue == nil || issue.Message != schedulesElsewhere || recordOf(t, e, "nightly") != before {
		t.Errorf("looked %v, issue %+v, record\n%s", looked, issue, recordOf(t, e, "nightly"))
	}
	wantInUse(t, deleteProject(t, e, "shop", "{}"))
}
