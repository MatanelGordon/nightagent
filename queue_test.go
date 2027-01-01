package main

import (
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func queueTestEntry(n int, name, chain string, after ...string) queueEntry {
	return queueEntry{
		ID:     fmt.Sprintf("%016x", n),
		Name:   name,
		Chain:  chain,
		After:  after,
		Digest: strings.Repeat("a", 64),
		Bytes:  int64(n),
		Added:  time.Unix(int64(n), 0).UTC(),
		From:   "upload",
	}
}

func validQueue() *queueState {
	a1 := queueTestEntry(1, "first-a.md", "a")
	a2 := queueTestEntry(2, "second-a.md", "a", a1.ID)
	b1 := queueTestEntry(3, "first-b.md", "b")
	join := queueTestEntry(4, "join.md", "a", a2.ID, b1.ID)
	return &queueState{Revision: "0123456789abcdef", Chains: []string{"a", "b"}, Entries: []queueEntry{a1, a2, b1, join}}
}

func cloneQueueForTest(q *queueState) *queueState {
	copy := *q
	copy.Chains = slices.Clone(q.Chains)
	copy.Entries = slices.Clone(q.Entries)
	for i := range copy.Entries {
		copy.Entries[i].After = slices.Clone(copy.Entries[i].After)
	}
	return &copy
}

func TestQueueCheck(t *testing.T) {
	if err := queueCheck(validQueue()); err != nil {
		t.Fatalf("valid queue: %v", err)
	}
	tests := map[string]func(*queueState){
		"revision":       func(q *queueState) { q.Revision = "bad" },
		"id":             func(q *queueState) { q.Entries[0].ID = "ABC" },
		"duplicate id":   func(q *queueState) { q.Entries[1].ID = q.Entries[0].ID },
		"name":           func(q *queueState) { q.Entries[0].Name = "../bad.md" },
		"extension":      func(q *queueState) { q.Entries[0].Name = "bad.txt" },
		"long name":      func(q *queueState) { q.Entries[0].Name = strings.Repeat("x", 198) + ".md" },
		"duplicate name": func(q *queueState) { q.Entries[1].Name = q.Entries[0].Name },
		"name in another case": func(q *queueState) {
			q.Entries[1].Name = strings.ToUpper(q.Entries[0].Name)
		},
		"unknown parent": func(q *queueState) { q.Entries[1].After = []string{"ffffffffffffffff"} },
		"self":           func(q *queueState) { q.Entries[1].After = []string{q.Entries[1].ID} },
		"same parent":    func(q *queueState) { q.Entries[3].After = append(q.Entries[3].After, q.Entries[3].After[0]) },
		"cycle":          func(q *queueState) { q.Entries[0].After = []string{q.Entries[3].ID} },
		"missing chain":  func(q *queueState) { q.Entries[0].Chain = "c" },
		"wrong child lane": func(q *queueState) {
			q.Entries[1].Chain = "b"
		},
		"two roots in one chain": func(q *queueState) {
			q.Entries[1].After = nil
		},
	}
	for name, breakQueue := range tests {
		t.Run(name, func(t *testing.T) {
			q := cloneQueueForTest(validQueue())
			breakQueue(q)
			if err := queueCheck(q); err == nil {
				t.Fatal("invalid queue was accepted")
			}
		})
	}
	// Several prompts can wait for one, and a join can start a letter of its own.
	for name, change := range map[string]func(*queueState){
		"two successors":       func(q *queueState) { q.Entries[2].After = []string{q.Entries[0].ID} },
		"join on a new letter": func(q *queueState) { q.Entries[3].Chain = "c"; q.Chains = append(q.Chains, "c") },
	} {
		t.Run(name, func(t *testing.T) {
			q := cloneQueueForTest(validQueue())
			change(q)
			if err := queueCheck(q); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Run("full", func(t *testing.T) {
		q := &queueState{Revision: "0123456789abcdef", Chains: []string{"a"}}
		for i := 1; i <= queueMaxEntries+1; i++ {
			q.Entries = append(q.Entries, queueTestEntry(i, fmt.Sprintf("%d.md", i), "a"))
		}
		if err := queueCheck(q); err == nil {
			t.Fatal("queue over the limit was accepted")
		}
	})
}

func TestQueueLabels(t *testing.T) {
	q := validQueue()
	want := map[string]string{q.Entries[0].ID: "1a", q.Entries[1].ID: "2a", q.Entries[2].ID: "1b", q.Entries[3].ID: "3a"}
	if got := queueLabels(q); !mapsEqual(got, want) {
		t.Fatalf("labels: %v, want %v", got, want)
	}
	last := queueLast(q)
	if !last[q.Entries[3].ID] || last[q.Entries[0].ID] || last[q.Entries[1].ID] || last[q.Entries[2].ID] {
		t.Fatalf("last steps: %v", last)
	}
	refs, err := queueResolve(q, []string{"2a", q.Entries[2].ID})
	if err != nil || !slices.Equal(refs, []string{q.Entries[1].ID, q.Entries[2].ID}) {
		t.Fatalf("resolve: %v, %v", refs, err)
	}
	_, err = queueResolve(q, []string{"9z"})
	var issue *scheduleError
	if !errors.As(err, &issue) || issue.Status != http.StatusConflict || issue.Code != "unknown_step" {
		t.Fatalf("unknown label: %#v", err)
	}
}

func mapsEqual[K comparable, V comparable](a, b map[K]V) bool {
	return len(a) == len(b) && func() bool {
		for key, value := range a {
			if b[key] != value {
				return false
			}
		}
		return true
	}()
}

func TestQueueSplice(t *testing.T) {
	q := validQueue()
	a1, a2, b1, join := q.Entries[0], q.Entries[1], q.Entries[2], q.Entries[3]
	tests := []struct {
		name string
		id   string
		want map[string][]string
	}{
		{"middle", a2.ID, map[string][]string{join.ID: {a1.ID, b1.ID}}},
		{"join", join.ID, map[string][]string{}},
		{"first", a1.ID, map[string][]string{a2.ID: {}, join.ID: {a2.ID, b1.ID}}},
		{"join parent", b1.ID, map[string][]string{join.ID: {a2.ID}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := queueWithout(q, test.id)
			if err := queueCheck(got); err != nil {
				t.Fatalf("spliced queue: %v", err)
			}
			if len(got.Entries) != len(q.Entries)-1 {
				t.Fatalf("entries: %d", len(got.Entries))
			}
			for id, after := range test.want {
				for _, entry := range got.Entries {
					if entry.ID == id && !slices.Equal(entry.After, after) {
						t.Errorf("%s after %v, want %v", id, entry.After, after)
					}
				}
			}
			if len(q.Entries) != 4 || !slices.Equal(q.Entries[3].After, []string{a2.ID, b1.ID}) {
				t.Fatal("queueWithout changed its input")
			}
		})
	}

	t.Run("out of order", func(t *testing.T) {
		q := validQueue()
		q.Entries = []queueEntry{q.Entries[3], q.Entries[2], q.Entries[1], q.Entries[0]}
		if err := queueCheck(q); err != nil {
			t.Fatalf("valid reordered queue: %v", err)
		}
		got := queueWithout(q, b1.ID)
		if err := queueCheck(got); err != nil {
			t.Fatalf("spliced reordered queue: %v", err)
		}
		for _, entry := range got.Entries {
			if entry.ID == join.ID && entry.Chain != "a" {
				t.Fatalf("join chain %q, want a", entry.Chain)
			}
		}
	})

	random := rand.New(rand.NewSource(91273))
	for trial := 0; trial < 200; trial++ {
		q := &queueState{Revision: "0123456789abcdef"}
		n := 0
		for lane := 0; lane < 1+random.Intn(4); lane++ {
			chain := string(rune('a' + lane))
			q.Chains = append(q.Chains, chain)
			previous := ""
			for step := 0; step < 1+random.Intn(5); step++ {
				n++
				after := []string{}
				if previous != "" {
					after = []string{previous}
				}
				entry := queueTestEntry(n, fmt.Sprintf("%d-%d.md", trial, n), chain, after...)
				q.Entries = append(q.Entries, entry)
				previous = entry.ID
			}
		}
		for _, entry := range slices.Clone(q.Entries) {
			got := queueWithout(q, entry.ID)
			if err := queueCheck(got); err != nil {
				t.Fatalf("trial %d removing %s: %v", trial, entry.ID, err)
			}
		}
	}
}

func TestQueueNewChain(t *testing.T) {
	q := &queueState{Chains: []string{"a", "b", "z"}}
	if got := queueNewChain(q); got != "c" {
		t.Fatalf("got %q", got)
	}
	q.Chains = q.Chains[:0]
	for letter := 'a'; letter <= 'z'; letter++ {
		q.Chains = append(q.Chains, string(letter))
	}
	if got := queueNewChain(q); got != "aa" {
		t.Fatalf("after z got %q", got)
	}
}

func TestQueueTitle(t *testing.T) {
	raw := []byte("---\nmodel: test\n---\n\n# " + strings.Repeat("Title ", 30) + "\nbody")
	if title := promptTitle(raw); title == "" || len([]rune(title)) > historyTitleChars || strings.HasPrefix(title, "#") {
		t.Fatalf("title %q", title)
	}
}
