package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Themes. A theme is one CSS file in the folder themes beside the settings
// file, and ui.theme names the chosen one without its ".css". The page asks
// for it as theme.css. Without a theme the page keeps the look it is built with.

// themeMaxBytes is the largest theme that is listed and served.
const themeMaxBytes = 256 << 10

var (
	themeName = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	// themeTitle is a comment of one line that begins the file.
	themeTitle = regexp.MustCompile(`^\s*/\*[ \t]*([^\n*]{1,60}?)[ \t]*\*/`)
	// The sample of a theme takes only values that can be nothing but a colour or a length.
	themeColor  = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	themeLength = regexp.MustCompile(`^(?:0|\d{1,3}(?:\.\d{1,2})?px)$`)
)

// themeSample are the variables that the sample of a theme shows, by the name the list gives them.
var themeSample = map[string]string{"ground": "--color-ink-900", "panel": "--color-ink-800", "text": "--color-fg", "accent": "--color-accent"}

// themeInfo is a theme as GET /api/themes lists it. A colour that the file
// does not set is empty, and the page shows its own there.
type themeInfo struct {
	Name   string            `json:"name"`
	Title  string            `json:"title"`
	Colors map[string]string `json:"colors"`
	Radius string            `json:"radius"`
}

func (s *settings) themesFolder() string { return s.path("themes") }

// readTheme is the CSS of the theme name in folder. A name that is no theme
// name, a link, a folder and a file over themeMaxBytes are refused with errRefused.
func readTheme(folder, name string) ([]byte, error) {
	if !themeName.MatchString(name) {
		return nil, errRefused
	}
	location, err := regularFile(filepath.Dir(folder), filepath.Base(folder), name+".css")
	if err != nil {
		return nil, err
	}
	file, err := os.Open(location)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }() // read only: nothing is lost when closing fails
	// Read from the open file, so one that grows meanwhile is still held to the limit.
	content, err := io.ReadAll(io.LimitReader(file, themeMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(content) > themeMaxBytes {
		return nil, errRefused
	}
	return content, nil
}

// themeVariable is the value that css gives the variable first, or "" when
// it gives none or one that pattern does not know.
func themeVariable(css, variable string, pattern *regexp.Regexp) string {
	match := regexp.MustCompile(regexp.QuoteMeta(variable) + `\s*:\s*([^;}]+)`).FindStringSubmatch(css)
	if match == nil || !pattern.MatchString(strings.TrimSpace(match[1])) {
		return ""
	}
	return strings.TrimSpace(match[1])
}

// themeOf describes the theme name of folder, and says false when it is not served.
func themeOf(folder, name string) (themeInfo, bool) {
	content, err := readTheme(folder, name)
	if err != nil {
		return themeInfo{}, false
	}
	css := string(content)
	info := themeInfo{Name: name, Title: name, Colors: map[string]string{}, Radius: themeVariable(css, "--radius-ctl", themeLength)}
	if title := themeTitle.FindStringSubmatch(css); title != nil {
		info.Title = title[1]
	}
	for key, variable := range themeSample {
		info.Colors[key] = themeVariable(css, variable, themeColor)
	}
	return info, true
}

// themesAPI answers GET /api/themes: the folder and every theme in it that
// theme.css would serve, by name. A folder that is not there has no themes.
func themesAPI(w http.ResponseWriter, r *http.Request, s *settings) {
	folder := s.themesFolder()
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		failedRequest(r, http.StatusInternalServerError, err)
		respondError(w, r, newScheduleError(http.StatusInternalServerError, "themes_unreadable", "The themes folder "+folder+" cannot be read. Check that NightAgent may open it."))
		return
	}
	themes := []themeInfo{}
	for _, entry := range entries {
		name, isCSS := strings.CutSuffix(entry.Name(), ".css")
		if info, ok := themeOf(folder, name); isCSS && ok {
			themes = append(themes, info)
		}
	}
	respond(w, map[string]any{"folder": folder, "themes": themes})
}

// serveTheme answers theme.css with the chosen theme, or with the theme that
// ?name= asks for, which is how Settings shows one before it is saved. A theme
// that cannot be served is an empty style sheet: the page keeps its own look
// and is never left without one.
func serveTheme(w http.ResponseWriter, r *http.Request, s *settings) {
	name := s.str("ui", "theme")
	if asked, has := r.URL.Query()["name"]; has {
		name = asked[0]
	}
	var css []byte
	if name != "" {
		css, _ = readTheme(s.themesFolder(), name) // Settings says which file is missing.
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(css)))
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(css))
}
