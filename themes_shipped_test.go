package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	cssVariable = regexp.MustCompile(`(--[a-z0-9-]+)\s*:\s*([^;]+);`)
	themeBlock  = regexp.MustCompile(`(?s)@theme\s*\{(.*?)\n\}`)
	rootBlock   = regexp.MustCompile(`(?s)(?m)^:root\s*\{(.*?)\n\}`)
	cssComment  = regexp.MustCompile(`(?s)/\*.*?\*/`)
)

// cssVariables are the variables that text sets, with their values.
func cssVariables(text string) map[string]string {
	found := map[string]string{}
	for _, match := range cssVariable.FindAllStringSubmatch(cssComment.ReplaceAllString(text, ""), -1) {
		found[match[1]] = strings.TrimSpace(match[2])
	}
	return found
}

// linear is the colour #rrggbb as linear light.
func linear(t *testing.T, hex string) [3]float64 {
	t.Helper()
	if !regexp.MustCompile(`^#[0-9a-fA-F]{6}$`).MatchString(hex) {
		t.Fatalf("%q is not a colour such as #1a2b3c, which the test can measure", hex)
	}
	var rgb [3]float64
	for i := range rgb {
		n, err := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		must(t, err)
		c := float64(n) / 255
		if c <= 0.04045 {
			rgb[i] = c / 12.92
		} else {
			rgb[i] = math.Pow((c+0.055)/1.055, 2.4)
		}
	}
	return rgb
}

// contrast is the WCAG contrast of two colours, from 1 to 21.
func contrast(t *testing.T, a, b string) float64 {
	t.Helper()
	light := func(hex string) float64 {
		c := linear(t, hex)
		return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
	}
	high, low := light(a), light(b)
	if high < low {
		high, low = low, high
	}
	return (high + 0.05) / (low + 0.05)
}

// apart is how far two colours are from each other in Oklab, where 1 is from
// black to white and 0.02 is the least that an eye sees.
func apart(t *testing.T, a, b string) float64 {
	t.Helper()
	lab := func(hex string) [3]float64 {
		c := linear(t, hex)
		l := math.Cbrt(0.4122214708*c[0] + 0.5363325363*c[1] + 0.0514459929*c[2])
		m := math.Cbrt(0.2119034982*c[0] + 0.6806995451*c[1] + 0.1073969566*c[2])
		s := math.Cbrt(0.0883024619*c[0] + 0.2817188376*c[1] + 0.6299787005*c[2])
		return [3]float64{0.2104542553*l + 0.7936177850*m - 0.0040720468*s, 1.9779984951*l - 2.4285922050*m + 0.4505937099*s, 0.0259040371*l + 0.7827717662*m - 0.8086757660*s}
	}
	x, y := lab(a), lab(b)
	return math.Hypot(math.Hypot(x[0]-y[0], x[1]-y[1]), x[2]-y[2])
}

// TestShippedThemes reads the themes of the release. Each has a title, sets
// only variables that tokens.css or app.css have, and keeps every text readable on every
// ground it stands on, a field's border and the focus ring visible, and the
// four states apart from each other and from the accent.
func TestShippedThemes(t *testing.T) {
	// The colours live in tokens.css, the other variables in app.css.
	builtIn := map[string]string{}
	for _, file := range []string{"web/src/tokens.css", "web/src/app.css"} {
		blocks := themeBlock.FindAllStringSubmatch(string(mustRead(t, file)), -1)
		if blocks == nil {
			t.Fatalf("%s has no @theme block", file)
		}
		for _, block := range blocks {
			for key, value := range cssVariables(block[1]) {
				builtIn[key] = value
			}
		}
	}
	files, err := filepath.Glob("themes/*.css")
	must(t, err)
	var names []string
	for _, file := range files {
		names = append(names, strings.TrimSuffix(filepath.Base(file), ".css"))
	}
	if want := []string{"christmas", "cyber", "dusk", "hanukkah", "yellow-jacket"}; !slices.Equal(names, want) {
		t.Fatalf("the release has the themes %q, want %q", names, want)
	}
	grounds := []string{"ink-950", "ink-900", "ink-850", "ink-800", "ink-700"}
	states := []string{"info", "ok", "bad", "warn", "accent"}
	closest := map[string]string{}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			text := string(mustRead(t, "themes/"+name+".css"))
			info, err := os.Stat("themes/" + name + ".css")
			must(t, err)
			listed, ok := themeOf("themes", name)
			if !ok || listed.Title == name || info.Size() > themeMaxBytes {
				t.Errorf("the theme is listed as %+v, with %d bytes", listed, info.Size())
			}
			for key, value := range listed.Colors {
				if value == "" {
					t.Errorf("the sample has no colour for %s", key)
				}
			}
			root := rootBlock.FindStringSubmatch(text)
			if root == nil {
				t.Fatal("the theme has no :root block that starts a line")
			}
			colors := map[string]string{}
			for key, value := range builtIn {
				colors[strings.TrimPrefix(key, "--color-")] = value
			}
			for key, value := range cssVariables(text) {
				if _, known := builtIn[key]; !known {
					t.Errorf("%s is not a variable of tokens.css or app.css", key)
				}
				colors[strings.TrimPrefix(key, "--color-")] = value
			}
			least := func(kind string, limit float64, pairs [][2]string, measure func(*testing.T, string, string) float64) {
				t.Helper()
				lowest, where := math.Inf(1), ""
				for _, pair := range pairs {
					got := measure(t, colors[pair[0]], colors[pair[1]])
					if got < limit {
						t.Errorf("%s: %s and %s are %.2f apart, want %.2f", kind, pair[0], pair[1], got, limit)
					}
					if got < lowest {
						lowest, where = got, pair[0]+" and "+pair[1]
					}
				}
				closest[name+" "+kind] = fmt.Sprintf("%.2f (%s, limit %.2f)", lowest, where, limit)
			}
			var text45, lines3, apartPairs [][2]string
			for _, ground := range grounds {
				for _, ink := range append([]string{"fg", "muted", "faint"}, states...) {
					text45 = append(text45, [2]string{ink, ground})
				}
			}
			text45 = append(text45, [2]string{"accent-ink", "accent"}, [2]string{"accent-ink", "accent-hi"})
			for _, ground := range grounds[:4] {
				lines3 = append(lines3, [2]string{"line-strong", ground}, [2]string{"accent", ground})
			}
			for i, a := range states {
				for _, b := range states[i+1:] {
					apartPairs = append(apartPairs, [2]string{a, b})
				}
			}
			least("text", 4.5, text45, contrast)
			least("field border and focus ring", 3, lines3, contrast)
			least("states", 0.1, apartPairs, apart)
			if strings.Contains(text, "!important") && name != "cyber" {
				t.Error("only the sharp corners of cyber may need !important")
			}
			if strings.Contains(text, "url(") && !strings.Contains(text, "url(\"data:image/svg+xml,") {
				t.Error("a theme of the release loads nothing from elsewhere")
			}
			if strings.Contains(text, "animation") || strings.Contains(text, "transition") {
				t.Error("a theme of the release moves nothing")
			}
		})
	}
	keys := make([]string, 0, len(closest))
	for key := range closest {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		t.Logf("%s: %s", key, closest[key])
	}
}
