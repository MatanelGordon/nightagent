package main

import (
	"net/http"
	"testing"
)

func TestQueueNamesUnicode(t *testing.T) {
	// Each pair is one file on a disk that ignores case and Unicode normalization, as macOS does.
	same := map[string][2]string{
		"composed and decomposed":  {"\u00e9t\u00e9.md", "e\u0301te\u0301.md"},
		"and another case":         {"\u00c9T\u00c9.MD", "e\u0301te\u0301.md"},
		"one character for one":    {"\u212b.md", "\u00c5.md"},
		"a Hangul syllable":        {"\ud55c.md", "\u1112\u1161\u11ab.md"},
		"marks in either order":    {"q\u0323\u0307.md", "q\u0307\u0323.md"},
		"a letter with no capital": {"\u01f0.md", "J\u030c.md"},
		"several decompositions":   {"\u1e69.md", "s\u0323\u0307.md"},
	}
	for name, pair := range same {
		t.Run(name, func(t *testing.T) {
			if foldedName(pair[0]) != foldedName(pair[1]) {
				t.Fatalf("%q and %q fold to %q and %q", pair[0], pair[1], foldedName(pair[0]), foldedName(pair[1]))
			}
		})
	}
	differ := map[string][2]string{
		"a letter and its accented form": {"e.md", "\u00e9.md"},
		"two accents":                    {"\u00e9.md", "\u00e8.md"},
		"marks of one class in order":    {"a\u0301\u0300.md", "a\u0300\u0301.md"},
	}
	for name, pair := range differ {
		t.Run(name, func(t *testing.T) {
			if foldedName(pair[0]) == foldedName(pair[1]) {
				t.Fatalf("%q and %q both fold to %q", pair[0], pair[1], foldedName(pair[0]))
			}
		})
	}

	t.Run("the queue refuses the other spelling", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		response, body := queuePost(t, e, queueUpload("\u00e9t\u00e9.md", "Composed", `"new_chain":true`))
		queuePostedID(t, response, body)
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload("e\u0301te\u0301.md", "Decomposed", `"new_chain":true`)), http.StatusConflict, "name_taken")
		q := cloneQueueForTest(e.queue)
		q.Entries = append(q.Entries, queueTestEntry(99, "E\u0301TE\u0301.md", q.Entries[0].Chain, q.Entries[0].ID))
		if err := queueCheck(q); err == nil {
			t.Fatal("queueCheck accepted two spellings of one name")
		}
	})

	t.Run("a by-name step gets a free name", func(t *testing.T) {
		queued := []prompt{{Name: "\u00e9t\u00e9.md", Chain: "a"}}
		named := []prompt{{Name: "e\u0301te\u0301.md", Chain: "a"}}
		merged := mergeQueuePrompts(queued, named)
		if len(merged) != 2 || merged[1].Name != "e\u0301te\u0301-2.md" || merged[1].File != "e\u0301te\u0301.md" {
			t.Fatalf("merged names: %+v", merged)
		}
	})
}
