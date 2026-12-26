package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const testTheme = "/* Winter night */\n:root {\n  --color-ink-900: #0b1f17; --color-ink-800: #12291f;\n  --color-fg: #F3EAD7; --color-accent: #e0566f;\n  --radius-ctl: 3px;\n}\n"

// themesEngine is an engine whose themes folder holds files, by name.
func themesEngine(t *testing.T, settings string, files map[string]string) (*engine, string) {
	t.Helper()
	e := modelsAPIEngine(t, settings)
	folder := e.s.themesFolder()
	must(t, os.Mkdir(folder, 0750))
	for name, text := range files {
		write(t, filepath.Join(folder, name), text)
	}
	return e, folder
}

// TestThemesList: the list has every file that would be served, with its title
// and the colours of its sample, and nothing else that lies in the folder.
func TestThemesList(t *testing.T) {
	e, folder := themesEngine(t, "", map[string]string{
		"winter.css":                     testTheme,
		"no-title.css":                   ":root { --color-accent: rgb(1 2 3); --radius-ctl: 0; }\n/* later */",
		"Capital.css":                    testTheme,
		"under_line.css":                 testTheme,
		"notes.txt":                      testTheme,
		strings.Repeat("a", 41) + ".css": testTheme,
		"big.css":                        "/* Big */" + strings.Repeat(" ", themeMaxBytes),
	})
	outside := filepath.Join(t.TempDir(), "outside.css")
	write(t, outside, testTheme)
	must(t, os.Symlink(outside, filepath.Join(folder, "link.css")))
	must(t, os.Mkdir(filepath.Join(folder, "folder.css"), 0750))

	answer := queueWant(t, queueCall(t, e, http.MethodGet, "/api/themes", ""), http.StatusOK, "")
	const want = `[{"colors":{"accent":"","ground":"","panel":"","text":""},"name":"no-title","radius":"0","title":"no-title"},` +
		`{"colors":{"accent":"#e0566f","ground":"#0b1f17","panel":"#12291f","text":"#F3EAD7"},"name":"winter","radius":"3px","title":"Winter night"}]`
	if got := asJSON(t, answer["themes"]); got != want || answer["folder"] != folder {
		t.Errorf("the list is %s in %v\nwant %s in %s", got, answer["folder"], want, folder)
	}

	must(t, os.RemoveAll(folder))
	answer = queueWant(t, queueCall(t, e, http.MethodGet, "/api/themes", ""), http.StatusOK, "")
	if got := asJSON(t, answer["themes"]); got != "[]" || answer["folder"] != folder {
		t.Errorf("without a folder the list is %s in %v", got, answer["folder"])
	}

	// What is no folder cannot be listed. The answer says what to do, and the page keeps its own look.
	write(t, folder, "not a folder")
	answer = queueWant(t, queueCall(t, e, http.MethodGet, "/api/themes", ""), http.StatusInternalServerError, "themes_unreadable")
	if want := "The themes folder " + folder + " cannot be read. Check that NightAgent may open it."; answer["error"] != want {
		t.Errorf("an unreadable folder answered %q, want %q", answer["error"], want)
	}
	if sheet := queueCall(t, e, http.MethodGet, "/theme.css?name=winter", ""); sheet.Code != http.StatusOK || sheet.Body.Len() != 0 {
		t.Errorf("without a readable folder theme.css answered %d with %d bytes", sheet.Code, sheet.Body.Len())
	}
}

// TestThemeStyleSheet: theme.css is the chosen file, or an empty style sheet
// when there is none, it is gone or it may not be served. It is never an error,
// so the page is never without its own look.
func TestThemeStyleSheet(t *testing.T) {
	for _, base := range []string{"", "/night"} {
		settings := "ui:\n  theme: winter\n"
		if base != "" {
			settings += "server:\n  base_path: " + base + "\n"
		}
		e, folder := themesEngine(t, settings, map[string]string{"winter.css": testTheme, "other.css": "/* Other */", "big.css": strings.Repeat(" ", themeMaxBytes+1)})
		outside := filepath.Join(t.TempDir(), "outside.css")
		write(t, outside, testTheme)
		must(t, os.Symlink(outside, filepath.Join(folder, "link.css")))
		get := func(target, tag string) *httptest.ResponseRecorder {
			return send(e, http.MethodGet, base+target, "", func(r *http.Request) {
				if tag != "" {
					r.Header.Set("If-None-Match", tag)
				}
			})
		}
		sheet := func(target, want string) string {
			t.Helper()
			response := get(target, "")
			header := response.Header()
			tag := header.Get("ETag")
			if response.Code != http.StatusOK || response.Body.String() != want {
				t.Fatalf("%s%s answered %d %q, want %q", base, target, response.Code, response.Body, want)
			}
			if header.Get("Content-Type") != "text/css; charset=utf-8" || header.Get("Cache-Control") != "no-cache" || tag == "" ||
				header.Get("Content-Security-Policy") != appPolicy || header.Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("%s%s has the headers %v", base, target, header)
			}
			if again := get(target, tag); again.Code != http.StatusNotModified || again.Body.Len() != 0 {
				t.Errorf("%s%s with its tag answered %d", base, target, again.Code)
			}
			return tag
		}
		chosen := sheet("/theme.css", testTheme)
		if sheet("/theme.css?name=other", "/* Other */") == chosen {
			t.Error("two themes have one tag")
		}
		if sheet("/theme.css?name=winter", testTheme) != chosen {
			t.Error("one theme has two tags")
		}
		empty := sheet("/theme.css?name=", "")
		for _, name := range []string{"gone", "big", "link", "Winter", "..%2Fwinter", "winter.css", "winter%2F..%2Fwinter", "%2Fetc%2Fpasswd", strings.Repeat("a", 41)} {
			if sheet("/theme.css?name="+name, "") != empty {
				t.Errorf("the refused theme %s has a tag of its own", name)
			}
		}
		if head := send(e, http.MethodHead, base+"/theme.css", "", nil); head.Code != http.StatusOK || head.Body.Len() != 0 {
			t.Errorf("HEAD answered %d with %d bytes", head.Code, head.Body.Len())
		}
		if base != "" && get("/theme.css", "").Code == http.StatusOK && send(e, http.MethodGet, "/theme.css", "", nil).Code != http.StatusNotFound {
			t.Error("theme.css is served outside the base path")
		}

		// A changed file is served at once, and a file that is gone leaves the built-in look.
		write(t, filepath.Join(folder, "winter.css"), "/* Changed */")
		if sheet("/theme.css", "/* Changed */") == chosen {
			t.Error("a changed theme kept its tag")
		}
		must(t, os.Remove(filepath.Join(folder, "winter.css")))
		sheet("/theme.css", "")
	}
}

// TestThemeSetting: ui.theme goes to the file and back, is written only while
// a theme is chosen, and takes a variable as any other setting does.
func TestThemeSetting(t *testing.T) {
	theme := func(t *testing.T, e *engine) (name, variable any) {
		t.Helper()
		answer := queueWant(t, queueCall(t, e, http.MethodGet, "/api/settings", ""), http.StatusOK, "")
		return answer["values"].(map[string]any)["ui"].(map[string]any)["theme"], answer["environment"].(map[string]any)["ui.theme"]
	}
	save := func(t *testing.T, e *engine, body string) string {
		t.Helper()
		queueWant(t, queueCall(t, e, http.MethodPut, "/api/settings", body), http.StatusOK, "")
		return string(mustRead(t, e.s.file))
	}
	e, _ := themesEngine(t, "budget:\n  max_retries: 3\n", map[string]string{"winter.css": testTheme})
	if name, variable := theme(t, e); name != "" || variable != nil {
		t.Fatalf("an old file has the theme %q, set by %v", name, variable)
	}
	if text := save(t, e, `{"budget":{"max_retries":4}}`); strings.Contains(text, "ui:") || strings.Contains(text, "theme") {
		t.Fatalf("a save without a theme wrote one:\n%s", text)
	}
	if text := save(t, e, `{"ui":{"theme":"winter"}}`); !strings.Contains(text, "ui:\n    theme: winter\n") && !strings.Contains(text, "ui:\n  theme: winter\n") {
		t.Fatalf("the theme is not in the file:\n%s", text)
	}
	if name, _ := theme(t, e); name != "winter" || send(e, http.MethodGet, "/theme.css", "", nil).Body.String() != testTheme {
		t.Errorf("after the save the theme is %q", name)
	}
	if again, err := loadSettings(e.s.file); err != nil || again.str("ui", "theme") != "winter" {
		t.Errorf("the saved file reads as %v, %v", again, err)
	}
	// A theme without a file can be saved: the file may come later.
	save(t, e, `{"ui":{"theme":"not-here-yet"}}`)
	if text := save(t, e, `{"ui":{"theme":""}}`); strings.Contains(text, "ui:") || strings.Contains(text, "theme") {
		t.Fatalf("the built-in look left the setting in the file:\n%s", text)
	}
	for _, name := range []string{"Winter", "../winter", "winter.css", "a b", strings.Repeat("a", 41)} {
		response := queueCall(t, e, http.MethodPut, "/api/settings", `{"ui":{"theme":`+string(encodeJSON(name, false))+`}}`)
		if answer := queueJSON(t, response); response.Code != http.StatusBadRequest || !strings.HasPrefix(answer["error"].(string), "ui.theme must be ") {
			t.Errorf("the name %q answered %d %v", name, response.Code, answer)
		}
	}

	t.Setenv("NIGHTAGENT_UI_THEME", "winter")
	locked, _ := themesEngine(t, "", map[string]string{"winter.css": testTheme})
	if name, variable := theme(t, locked); name != "winter" || variable != "NIGHTAGENT_UI_THEME" {
		t.Errorf("with the variable the theme is %q, set by %v", name, variable)
	}
	if text := save(t, locked, `{"ui":{"theme":""}}`); strings.Contains(text, "theme") || send(locked, http.MethodGet, "/theme.css", "", nil).Body.String() != testTheme {
		t.Errorf("the variable does not win, or it was written to the file:\n%s", text)
	}
}

// TestInstallKeepsAnEditedTheme: the installer puts the themes of the release
// beside the settings file, brings back one that was removed and never
// writes over one that was changed.
func TestInstallKeepsAnEditedTheme(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("install.sh installs on Linux only")
	}
	archive, prefix := t.TempDir(), filepath.Join(t.TempDir(), "installed")
	arch := map[string]string{"amd64": "amd64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		t.Skip("install.sh has no program for " + runtime.GOARCH)
	}
	for _, folder := range []string{"bin", "systemd", "claude", "docs"} {
		must(t, os.Mkdir(filepath.Join(archive, folder), 0755))
	}
	for name, text := range map[string]string{
		"bin/nightagent-linux-" + arch: "program", "bin/node-linux-" + arch: "node", "nightagent.example.yaml": "", "docs/README.md": "",
		"systemd/nightagent.env.example": "", "claude/CLAUDE.md.template": "",
	} {
		write(t, filepath.Join(archive, name), text)
	}
	write(t, filepath.Join(archive, "install.sh"), string(mustRead(t, "install.sh")))
	for _, folder := range []string{"templates", "themes"} {
		must(t, os.CopyFS(filepath.Join(archive, folder), os.DirFS(folder)))
	}
	sums := exec.Command("sh", "-c", "find . -type f ! -name SHA256SUMS | sort | xargs sha256sum > SHA256SUMS")
	sums.Dir = archive
	if out, err := sums.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	install := func() {
		t.Helper()
		if out, err := exec.Command("sh", filepath.Join(archive, "install.sh"), "--prefix", prefix, "--no-systemd").CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	install()
	shipped, err := filepath.Glob("themes/*.css")
	must(t, err)
	for _, file := range shipped {
		if got := string(mustRead(t, filepath.Join(prefix, "config", file))); got != string(mustRead(t, file)) {
			t.Fatalf("%s was not installed as it is in the release", file)
		}
	}
	edited, removed, own := filepath.Join(prefix, "config", shipped[0]), filepath.Join(prefix, "config", shipped[1]), filepath.Join(prefix, "config/themes/mine.css")
	write(t, edited, "/* Mine now */")
	write(t, own, "/* Mine */")
	must(t, os.Remove(removed))
	install()
	if string(mustRead(t, edited)) != "/* Mine now */" || string(mustRead(t, own)) != "/* Mine */" {
		t.Error("the installer wrote over a theme of the owner")
	}
	if string(mustRead(t, removed)) != string(mustRead(t, shipped[1])) {
		t.Error("the installer did not bring a removed theme back")
	}
}
