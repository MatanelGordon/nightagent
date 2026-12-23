package main

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// foldedName is the key under which two step names are one file. A file system
// that ignores case keeps foo.md and FOO.MD as one, one that ignores Unicode
// normalization, as macOS does, keeps é.md written as one character and as e
// with a combining accent as one, and both answers would be one file. Names in
// the queue and in a run are unique by it. It folds the case between two
// canonical decompositions, as Unicode's canonical caseless match does, so a
// letter whose capital has no composed form folds too.
func foldedName(name string) string {
	return canonicalDecomposition(strings.ToLower(strings.ToUpper(canonicalDecomposition(name))))
}

// nameClassRange is a run of characters with one canonical combining class.
type nameClassRange struct {
	first, last rune
	class       uint8
}

const (
	hangulFirst, hangulLast       = 0xac00, 0xd7a3
	hangulLead, hangulVowel       = 0x1100, 0x1161
	hangulTrail                   = 0x11a7
	hangulVowels, hangulTrailings = 21, 28
)

// canonicalDecomposition is text in Unicode normalization form D: every
// character fully decomposed, and each run of combining marks in canonical
// order. The tables are in queue_names_table.go.
func canonicalDecomposition(text string) string {
	if isASCII(text) {
		return text
	}
	runes := make([]rune, 0, len(text))
	for _, r := range text {
		decomposed, ok := nameDecompositions[r]
		switch {
		case r >= hangulFirst && r <= hangulLast:
			runes = append(runes, hangulJamo(r)...)
		case ok:
			runes = append(runes, []rune(decomposed)...)
		default:
			runes = append(runes, r)
		}
	}
	// Each mark moves before the marks of a higher class, never past a character of class 0.
	for i := 1; i < len(runes); i++ {
		for j := i; j > 0 && nameClass(runes[j]) != 0 && nameClass(runes[j-1]) > nameClass(runes[j]); j-- {
			runes[j-1], runes[j] = runes[j], runes[j-1]
		}
	}
	return string(runes)
}

func isASCII(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// hangulJamo decomposes a Hangul syllable by Unicode's arithmetic.
func hangulJamo(syllable rune) []rune {
	index := syllable - hangulFirst
	jamo := []rune{hangulLead + index/(hangulVowels*hangulTrailings), hangulVowel + index%(hangulVowels*hangulTrailings)/hangulTrailings}
	if trail := index % hangulTrailings; trail != 0 {
		jamo = append(jamo, hangulTrail+trail)
	}
	return jamo
}

func nameClass(r rune) uint8 {
	i := sort.Search(len(nameClasses), func(i int) bool { return nameClasses[i].last >= r })
	if i < len(nameClasses) && nameClasses[i].first <= r {
		return nameClasses[i].class
	}
	return 0
}
