package main

import (
	"fmt"
	"net/http/httptest"
	"testing"
)

// A removal beside a request that adds a user of the project: one of them wins,
// and never both. The removal starts when the request has looked at the project
// and is about to commit, so that in each round both are under way.
func TestProjectUseRace(t *testing.T) {
	const rounds = 16
	for name, commit := range commitsBesideRemoval() {
		t.Run(name, func(t *testing.T) {
			removals := 0
			for round := range rounds {
				t.Run(fmt.Sprint(round), func(t *testing.T) {
					if raceRemoval(t, commit, round) {
						removals++
					}
				})
			}
			t.Logf("the removal won %d of %d rounds", removals, rounds)
		})
	}
}

// raceRemoval is one round, and says whether the removal won. Before its commit the
// request reads something, more in later rounds and in every second one something
// slow, so that not always the same one is first.
func raceRemoval(t *testing.T, commit commitBesideRemoval, round int) bool {
	e, _ := useEngine(t)
	given, tag := commit.set(t, e), projectTagOf(t, e, "shop")
	start, removal := make(chan struct{}), make(chan *httptest.ResponseRecorder, 1)
	hookOnce(t, commit.hook, func() {
		close(start)
		for range round / 2 {
			send(e, "GET", []string{"/api/projects/none", "/api/projects"}[round%2], "", nil)
		}
	})
	go func() {
		<-start
		removal <- send(e, "DELETE", "/api/projects/shop", "{}", ifMatch(tag))
	}()
	added, removed := commit.do(t, e, given), <-removal
	committed := commit.committed(t, e)
	if committed == (removed.Code == 200) {
		t.Errorf("the user is committed: %t, and the removal answered %d %s", committed, removed.Code, removed.Body)
	}
	if committed {
		if added.Code != 200 && added.Code != 201 {
			t.Errorf("a request that was committed answered %d %s", added.Code, added.Body)
		}
		wantInUse(t, removed)
		return false
	}
	queueWant(t, added, 409, "not_ready")
	e.mu.Lock()
	defer e.mu.Unlock()
	if state := e.projects.Projects[0].State; state != projectStateRemoved {
		t.Errorf("the project is %s after its removal", state)
	}
	return true
}

// The list is saved while the locks of the look are held: both for a removal, and
// for a new path only that of the engine.
func TestProjectUseSavedUnderLocks(t *testing.T) {
	e, _ := useEngine(t)
	other := projectFolderIn(t, e.s, "other")
	save, saves := writeProjects, 0
	t.Cleanup(func() { writeProjects = save })
	files := false
	writeProjects = func(s *settings, disk projectsDisk) error {
		saves++
		if e.mu.TryLock() {
			e.mu.Unlock()
			t.Error("the list was saved without the lock of the engine")
		}
		if files && e.recurring.files.TryLock() {
			e.recurring.files.Unlock()
			t.Error("the list was saved without the lock of the schedules")
		}
		return save(s, disk)
	}
	if response := putProject(t, e, "shop", changeBody("Shop", other, nil)); response.Code != 200 {
		t.Errorf("a new path: %d %s", response.Code, response.Body)
	}
	files = true
	if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 || saves != 2 {
		t.Errorf("the removal: %d %s, after %d saves", response.Code, response.Body, saves)
	}
	if !e.recurring.files.TryLock() {
		t.Fatal("the removal kept the lock of the schedules")
	}
	e.recurring.files.Unlock()
}
