package main

import (
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// fanQueue is a queue from lines such as "3 b 1", which is entry 3 on chain b
// behind entry 1. The name of entry 3 is 3.md.
func fanQueue(lines ...string) *queueState {
	q := &queueState{Revision: "0123456789abcdef"}
	for _, line := range lines {
		var after []string
		parts := strings.Fields(line)
		for _, parent := range parts[2:] {
			after = append(after, fanID(parent))
		}
		n, err := strconv.Atoi(parts[0])
		if err != nil {
			panic(err)
		}
		q.Entries = append(q.Entries, queueTestEntry(n, parts[0]+".md", parts[1], after...))
		if !slices.Contains(q.Chains, parts[1]) {
			q.Chains = append(q.Chains, parts[1])
		}
	}
	return q
}

func fanID(n string) string { return fmt.Sprintf("%016s", n) }

// fanText is the queue as "label name<parents", in order.
func fanText(q *queueState) string {
	labels := queueLabels(q)
	var all []string
	for _, entry := range q.Entries {
		text := labels[entry.ID] + " " + strings.TrimSuffix(entry.Name, ".md")
		for i, parent := range entry.After {
			text += map[bool]string{true: "<", false: "+"}[i == 0] + strings.TrimLeft(parent, "0")
		}
		all = append(all, text)
	}
	return strings.Join(all, ", ")
}

// oldQueueLinks is the rule about links of the release before several
// successors, frozen: the graph part of its queueCheck, word for word.
func oldQueueLinks(q *queueState) error {
	ids := map[string]int{}
	for i, entry := range q.Entries {
		ids[entry.ID] = i + 1
	}
	roots := map[string]string{}
	for _, entry := range q.Entries {
		if len(entry.After) > 0 {
			continue
		}
		if other := roots[entry.Chain]; other != "" {
			return fmt.Errorf("entries %s and %s both start chain %q", other, entry.ID, entry.Chain)
		}
		roots[entry.Chain] = entry.ID
	}
	successor := map[string]string{}
	for _, entry := range q.Entries {
		seen := map[string]bool{}
		parentChains := map[string]bool{}
		for _, parent := range entry.After {
			position := ids[parent]
			if position == 0 || parent == entry.ID || seen[parent] {
				return fmt.Errorf("entry %s has an invalid parent %q", entry.ID, parent)
			}
			seen[parent] = true
			if successor[parent] != "" {
				return fmt.Errorf("entries %s and %s both follow %s", successor[parent], entry.ID, parent)
			}
			successor[parent] = entry.ID
			parentChains[q.Entries[position-1].Chain] = true
		}
		if len(entry.After) == 1 && !parentChains[entry.Chain] || len(entry.After) > 1 && !parentChains[entry.Chain] {
			return fmt.Errorf("entry %s is on a chain none of its parents uses", entry.ID)
		}
	}
	visiting, visited := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if visiting[id] {
			return fmt.Errorf("queue graph has a cycle at %s", id)
		}
		if visited[id] {
			return nil
		}
		visiting[id] = true
		entry := q.Entries[ids[id]-1]
		for _, parent := range entry.After {
			if err := visit(parent); err != nil {
				return err
			}
		}
		delete(visiting, id)
		visited[id] = true
		return nil
	}
	for id := range ids {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}

func fanSplits(q *queueState) bool {
	followers := map[string]int{}
	for _, entry := range q.Entries {
		for _, parent := range entry.After {
			followers[parent]++
		}
	}
	return slices.ContainsFunc(slices.Collect(maps.Values(followers)), func(n int) bool { return n > 1 })
}

// randomFan is a queue of up to 14 entries behind up to three random ones each,
// with the letters that the queue gives them.
func randomFan(random *rand.Rand) *queueState {
	q := &queueState{Revision: "0123456789abcdef"}
	for n := 1; n <= 2+random.Intn(13); n++ {
		var after []string
		for range random.Intn(4) {
			if len(q.Entries) > 0 {
				if parent := q.Entries[random.Intn(len(q.Entries))].ID; !slices.Contains(after, parent) {
					after = append(after, parent)
				}
			}
		}
		chain := queueLineFor(q, after, "")
		q.Entries = append(q.Entries, queueTestEntry(n, fmt.Sprintf("%d.md", n), chain, after...))
		if !slices.Contains(q.Chains, chain) {
			q.Chains = append(q.Chains, chain)
		}
	}
	return q
}

func TestQueueCheckLines(t *testing.T) {
	for name, test := range map[string]struct {
		lines []string
		want  string // a part of the error, or "" for a valid queue
	}{
		"split":                         {[]string{"1 a", "2 a 1", "3 b 1"}, ""},
		"three children":                {[]string{"1 a", "2 a 1", "3 b 1", "4 c 1"}, ""},
		"diamond":                       {[]string{"1 a", "2 a 1", "3 b 1", "4 a 2 3"}, ""},
		"join on a new letter":          {[]string{"1 a", "2 b", "3 c 1 2"}, ""},
		"no child on the letter":        {[]string{"1 a", "2 b 1"}, ""},
		"a step and the one before it":  {[]string{"1 a", "2 a 1", "3 a 1 2"}, ""},
		"an entry before its parent":    {[]string{"4 a 2 3", "3 b 1", "2 a 1", "1 a"}, ""},
		"two firsts on a letter":        {[]string{"1 a", "2 a"}, "neither waits for the other"},
		"siblings on one letter":        {[]string{"1 a", "2 b 1", "3 b 1"}, `are on chain "b", but neither waits for the other`},
		"a letter used again behind it": {[]string{"1 a", "2 b 1", "3 a 2"}, "neither waits for the other"},
		"cycle through a split":         {[]string{"1 a 4", "2 a 1", "3 b 1", "4 b 3"}, "cycle"},
		"itself":                        {[]string{"1 a 1"}, "invalid parent"},
		"an unknown parent":             {[]string{"1 a", "2 b 9"}, "invalid parent"},
		"the same parent twice":         {[]string{"1 a", "2 b 1", "3 a 1 1"}, "invalid parent"},
	} {
		t.Run(name, func(t *testing.T) {
			err := queueCheck(fanQueue(test.lines...))
			if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("answered %v, want %q", err, test.want)
			}
		})
	}
}

func TestQueueLineFor(t *testing.T) {
	split := []string{"1 a", "2 a 1", "3 b 1", "4 c"}
	for name, test := range map[string]struct {
		after  []string
		prefer string
		want   string
	}{
		"nothing before it":                       {nil, "", "d"},
		"the first child carries on":              {[]string{"4"}, "", "c"},
		"a second child starts a letter":          {[]string{"1"}, "", "d"},
		"a join takes the first free parent":      {[]string{"4", "3"}, "", "b"},
		"a join with one free parent":             {[]string{"1", "4"}, "", "c"},
		"a join without a free parent":            {[]string{"1"}, "a", "d"},
		"the preferred letter of a free parent":   {[]string{"2", "3", "4"}, "c", "c"},
		"a preferred letter that is not a parent": {[]string{"3", "4"}, "a", "b"},
	} {
		t.Run(name, func(t *testing.T) {
			var after []string
			for _, parent := range test.after {
				after = append(after, fanID(parent))
			}
			if got := queueLineFor(fanQueue(split...), after, test.prefer); got != test.want {
				t.Fatalf("letter %q, want %q", got, test.want)
			}
		})
	}
}

func TestQueueLabelsSplit(t *testing.T) {
	if got := fanText(fanQueue("1 a", "2 a 1", "3 b 1", "4 b 3")); got != "1a 1, 2a 2<1, 2b 3<1, 3b 4<3" {
		t.Fatalf("labels: %s", got)
	}
	if got := fanText(fanQueue("3 b 1", "2 a 1", "1 a")); got != "2b 3<1, 2a 2<1, 1a 1" {
		t.Fatalf("labels of entries before their parent: %s", got)
	}
	q := fanQueue("1 a", "2 b 1")
	q.Entries[0].Number, q.Entries[1].Number = 4, 9
	if got := fanText(q); got != "4a 1, 9b 2<1" {
		t.Fatalf("labels with a number: %s", got)
	}
	random := rand.New(rand.NewSource(42))
	for trial := range 200 {
		q, seen := randomFan(random), map[string]bool{}
		for id, label := range queueLabels(q) {
			if seen[label] || label == "" {
				t.Fatalf("trial %d: label %q of %s twice in %s", trial, label, id, fanText(q))
			}
			seen[label] = true
		}
		if len(seen) != len(q.Entries) {
			t.Fatalf("trial %d: %d labels for %d entries", trial, len(seen), len(q.Entries))
		}
	}
}

func TestQueueSpliceSplit(t *testing.T) {
	diamond := []string{"1 a", "2 a 1", "3 b 1", "4 a 2 3"}
	for name, test := range map[string]struct {
		lines  []string
		remove []string
		want   string
	}{
		"the parent":                                 {[]string{"1 a", "2 a 1", "3 b 1"}, []string{"1"}, "1a 2, 1b 3"},
		"the first child":                            {[]string{"1 a", "2 a 1", "3 b 1"}, []string{"2"}, "1a 1, 2a 3<1"},
		"the second child":                           {[]string{"1 a", "2 a 1", "3 b 1"}, []string{"3"}, "1a 1, 2a 2<1"},
		"a middle of a diamond":                      {diamond, []string{"3"}, "1a 1, 2a 2<1, 3a 4<2"},
		"the other middle":                           {diamond, []string{"2"}, "1a 1, 2a 3<1, 3a 4<3"},
		"both middles":                               {diamond, []string{"2", "3"}, "1a 1, 2a 4<1"},
		"the root of a diamond":                      {diamond, []string{"1"}, "1a 2, 1b 3, 2a 4<2+3"},
		"a link that a person picked":                {[]string{"1 a", "2 a 1", "3 b 1", "4 a 1 2 3"}, []string{"3"}, "1a 1, 2a 2<1, 3a 4<1+2"},
		"a parent that nothing else implies":         {[]string{"1 a", "2 b", "3 a 1", "4 c 2", "5 a 3 2"}, []string{"3"}, "1a 1, 1b 2, 2b 4<2, 2a 5<1+2"},
		"an added link that another one implies":      {[]string{"1 a", "2 a 1", "3 a 1 2", "4 a 3"}, []string{"3"}, "1a 1, 2a 2<1, 3a 4<2"},
		"a child of a split with a child of its own": {[]string{"1 a", "2 a 1", "3 b 1", "4 a 2"}, []string{"2"}, "1a 1, 2b 3<1, 2a 4<1"},
	} {
		t.Run(name, func(t *testing.T) {
			q := fanQueue(test.lines...)
			must(t, queueCheck(q))
			for _, id := range test.remove {
				q = queueWithout(q, fanID(id))
				must(t, queueCheck(q))
			}
			if got := fanText(q); got != test.want {
				t.Fatalf("left %s, want %s", got, test.want)
			}
		})
	}

	t.Run("steps of runs and the line", func(t *testing.T) {
		q := fanQueue("1 a", "2 a 1", "3 b 1", "4 a 2 3")
		ref, line := stepRef{"run", "x.md"}, &runLine{"run", "a"}
		q.Entries[0].AfterSteps, q.Entries[0].Number, q.Entries[0].Line = []stepRef{ref}, 3, line
		left := queueWithout(q, fanID("1"))
		must(t, queueCheck(left))
		first, second, join := left.Entries[0], left.Entries[1], left.Entries[2]
		if fanText(left) != "3a 2, 3b 3, 4a 4<2+3" || !slices.Equal(first.AfterSteps, []stepRef{ref}) || !slices.Equal(second.AfterSteps, []stepRef{ref}) || first.Line != line || second.Line != nil || len(join.AfterSteps) != 0 {
			t.Fatalf("without the root: %s, %+v", fanText(left), left.Entries)
		}
		// The other middle waits for the step of the run, so the join does too.
		if join = queueWithout(left, fanID("2")).Entries[1]; len(join.AfterSteps) != 0 || !slices.Equal(join.After, []string{fanID("3")}) {
			t.Fatalf("the join got a link that its other parent implies: %+v", join)
		}
	})

	t.Run("a step of a run that an added prompt waits for", func(t *testing.T) {
		q, ref := fanQueue("1 a", "2 a 1", "3 a 2"), stepRef{"run", "x.md"}
		q.Entries[0].AfterSteps, q.Entries[1].AfterSteps = []stepRef{ref}, []stepRef{ref}
		if last := queueWithout(q, fanID("2")).Entries[1]; len(last.AfterSteps) != 0 || !slices.Equal(last.After, []string{fanID("1")}) {
			t.Fatalf("the last prompt got a link that its new parent implies: %+v", last)
		}
	})

	random := rand.New(rand.NewSource(7))
	for trial := range 200 {
		q := randomFan(random)
		if err := queueCheck(q); err != nil {
			t.Fatalf("trial %d, %s: %v", trial, fanText(q), err)
		}
		for _, entry := range q.Entries {
			left := queueWithout(q, entry.ID)
			if err := queueCheck(left); err != nil {
				t.Fatalf("trial %d, %s without %s: %v", trial, fanText(q), entry.Name, err)
			}
			if err := oldQueueLinks(left); (err != nil) != fanSplits(left) {
				t.Fatalf("trial %d, %s: the release before says %v", trial, fanText(left), err)
			}
		}
		for len(q.Entries) > 0 {
			q = queueWithout(q, q.Entries[random.Intn(len(q.Entries))].ID)
			if err := queueCheck(q); err != nil {
				t.Fatalf("trial %d, down to %s: %v", trial, fanText(q), err)
			}
		}
	}
}

// linesApart names two prompts of q that carry on the same line of a run though
// neither waits for the other, or is "".
func linesApart(q *queueState) string {
	lines, behind := queueLines(q), map[string]map[string]bool{}
	for _, entry := range q.Entries {
		behind[entry.ID], _ = queueBehind(q, []string{entry.ID})
	}
	for i, a := range q.Entries {
		for _, b := range q.Entries[:i] {
			if line, other := lines[a.ID], lines[b.ID]; line != nil && other != nil && *line == *other && !behind[a.ID][b.ID] && !behind[b.ID][a.ID] {
				return fmt.Sprintf("%s and %s are both on %v", b.Name, a.Name, *line)
			}
		}
	}
	return ""
}

// TestQueueLinesApart: two prompts that can run side by side never carry on the
// same line of a run, and so never work on one {branch}.
func TestQueueLinesApart(t *testing.T) {
	// back is the queue after closing time: each step kept the line of its letter.
	back := func(q *queueState, keeps func() bool) *queueState {
		for i := range q.Entries {
			if keeps() {
				q.Entries[i].Line = &runLine{"run", q.Entries[i].Chain}
			}
		}
		return q
	}
	always := func() bool { return true }
	add := func(t *testing.T, q *queueState, n int, after ...string) *queueState {
		t.Helper()
		next, err := queueWith(q, queueTestEntry(n, fmt.Sprintf("%d.md", n), queueLineFor(q, after, ""), after...))
		must(t, err)
		return next
	}

	t.Run("a join that moves to the line of its other parent", func(t *testing.T) {
		q := back(fanQueue("1 a", "2 b", "3 a 1", "4 b 1 2", "5 a 3 4"), always)
		q = add(t, queueWithout(q, fanID("3")), 6, fanID("1"))
		if got := fanText(q); got != "1a 1, 1b 2, 2b 4<1+2, 3b 5<4, 2a 6<1" {
			t.Fatalf("the queue: %s", got)
		}
		lines := queueLines(q)
		if join, added := lines[fanID("5")], lines[fanID("6")]; join == nil || join.Chain != "b" || added == nil || added.Chain != "a" {
			t.Fatalf("the join is on %v, and the new prompt on %v", join, added)
		}
	})

	random := rand.New(rand.NewSource(11))
	for trial := range 400 {
		q := back(randomFan(random), func() bool { return random.Intn(5) > 0 })
		if apart := linesApart(q); apart != "" {
			t.Fatalf("trial %d, %s: %s", trial, fanText(q), apart)
		}
		for n := range 20 {
			was := fanText(q)
			if len(q.Entries) > 0 && random.Intn(2) == 0 {
				q = queueWithout(q, q.Entries[random.Intn(len(q.Entries))].ID)
			} else {
				var after []string
				for range random.Intn(4) {
					if len(q.Entries) > 0 {
						if parent := q.Entries[random.Intn(len(q.Entries))].ID; !slices.Contains(after, parent) {
							after = append(after, parent)
						}
					}
				}
				q = add(t, q, 100+n, after...)
			}
			must(t, queueCheck(q))
			if apart := linesApart(q); apart != "" {
				t.Fatalf("trial %d, from %s to %s: %s", trial, was, fanText(q), apart)
			}
		}
	}
}
