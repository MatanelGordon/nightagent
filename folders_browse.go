package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// The folder picker of Settings: which folders of this machine the page may
// look into and make folders in. It shows names of folders and nothing else.
// Every path is resolved first and then opened below its place with os.Root,
// so a link never leads out of the places.

const (
	browseTime  = 3 * time.Second
	browseRead  = 10000 // the most entries read in one folder
	browseShown = 500   // the most folders shown
)

// folderPlace is a folder that the picker can start from.
type folderPlace struct {
	Name string `json:"name"`
	Path string `json:"path"` // with links resolved
}

// folderPlaces are the Data folder, the folder of the settings file, the home of
// the service account, and the top folders of the machine that are not the
// system's. In a container only volumes count, because the rest does not last.
func folderPlaces(ctx context.Context, s *settings) []folderPlace {
	var places []folderPlace
	add := func(name, path string) {
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		var real string
		err := folderChecks.answer(ctx, "place "+path, func() error {
			info, err := os.Stat(path)
			if err != nil {
				return err
			}
			if !info.IsDir() || syscall.Access(path, mayRead) != nil {
				return fs.ErrPermission
			}
			real = resolvedFolder(path)
			return nil
		})
		if err == nil && !slices.ContainsFunc(places, func(p folderPlace) bool { return p.Path == real }) {
			places = append(places, folderPlace{Name: name, Path: real})
		}
	}
	add("Data folder", folderPath(s, "share"))
	if c := containerOf(s); c != nil {
		for _, volume := range c.Volumes {
			add(volume.Path, volume.Path)
		}
		return places
	}
	add("Configuration", configFolder(s))
	top, _ := os.ReadDir("/") // Without it the picker still has the places above.
	for _, entry := range top {
		if path := "/" + entry.Name(); entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") && !systemFolder(path) {
			add(path, path)
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "/" {
		if _, refused := placeOf(places, resolvedFolder(home)); refused != nil {
			add("Home", home)
		}
	}
	return places
}

// secretFolders are folders that hold keys for NightAgent, which the picker
// leaves out. One that also holds NightAgent's own folders stays visible.
func secretFolders(s *settings) []string { return secretFoldersBy(s, resolvedFolder) }

// secretFoldersBy is secretFolders with another way to resolve links: a load of
// the settings must not wait for a share that does not answer.
func secretFoldersBy(s *settings, resolve func(string) string) []string {
	var found []string
	for _, name := range []string{"NIGHTAGENT_SSH_IDENTITY", "NIGHTAGENT_SSH_KNOWN_HOSTS"} {
		if path := os.Getenv(name); path != "" {
			found = append(found, resolve(absolutePath(filepath.Dir(path))))
		}
	}
	if path := os.Getenv("CREDENTIALS_DIRECTORY"); path != "" {
		found = append(found, resolve(absolutePath(path)))
	}
	return slices.DeleteFunc(found, func(path string) bool {
		return contains(path, resolvedInTime(folderPath(s, "share"))) || contains(path, resolvedInTime(configFolder(s)))
	})
}

var errPlaceRefused = newScheduleError(http.StatusForbidden, "place_refused", "The picker cannot open this folder. Type its path instead.")

// placeOf is the place that holds a resolved path. The deepest one counts, so
// that a hidden folder above it does no harm. A hidden folder below it is refused.
func placeOf(places []folderPlace, real string) (folderPlace, error) {
	var best folderPlace
	for _, place := range places {
		if contains(place.Path, real) && len(place.Path) > len(best.Path) {
			best = place
		}
	}
	if best.Path == "" {
		return best, errPlaceRefused
	}
	rel, err := filepath.Rel(best.Path, real)
	if err != nil {
		return best, err
	}
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		if rel != "." && !shownFolder(name) {
			return best, errPlaceRefused
		}
	}
	return best, nil
}

// shownFolder leaves out hidden folders, and names that JSON or a page would change.
func shownFolder(name string) bool {
	return safeName(name) && utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl)
}

// openPlace opens the place of an absolute path and gives the path below it.
func openPlace(ctx context.Context, s *settings, path string) (*os.Root, string, string, error) {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return nil, "", "", invalidRequest("Send a full path, such as /mnt/nightagent.")
	}
	real := resolvedFolder(filepath.Clean(path))
	place, err := placeOf(folderPlaces(ctx, s), real)
	if err != nil {
		return nil, "", "", err
	}
	for _, secret := range secretFolders(s) {
		if contains(secret, real) {
			return nil, "", "", errPlaceRefused
		}
	}
	rel, err := filepath.Rel(place.Path, real)
	if err != nil {
		return nil, "", "", err
	}
	root, err := os.OpenRoot(place.Path)
	return root, rel, real, err
}

type browsedFolder struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Writable bool   `json:"writable"`
}

type browseView struct {
	Path     string          `json:"path"`
	Place    string          `json:"place"` // the path of the place it is in
	Places   []folderPlace   `json:"places"`
	Folders  []browsedFolder `json:"folders"`
	More     bool            `json:"more,omitempty"`
	Writable bool            `json:"writable"`
}

// browseFolders lists the folders in path. A path that does not exist gives its
// nearest folder, so that the picker opens near what was typed.
func browseFolders(ctx context.Context, s *settings, path string) (browseView, error) {
	if path == "" {
		path = folderPath(s, "share")
	}
	for filepath.IsAbs(path) && filepath.Dir(path) != path {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		path = filepath.Dir(path)
	}
	root, rel, real, err := openPlace(ctx, s, path)
	if err != nil {
		return browseView{}, err
	}
	defer func() { _ = root.Close() }()
	dir, err := root.Open(rel)
	if err != nil {
		return browseView{}, browseError(err)
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.ReadDir(browseRead)
	if err != nil && !errors.Is(err, io.EOF) {
		return browseView{}, browseError(err)
	}
	view := browseView{Path: real, Places: folderPlaces(ctx, s), Folders: []browsedFolder{}, More: len(entries) == browseRead, Writable: syscall.Access(real, mayWrite) == nil}
	place, err := placeOf(view.Places, real)
	if err != nil {
		return browseView{}, err
	}
	view.Place = place.Path
	secrets := secretFolders(s)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		child := filepath.Join(real, entry.Name())
		if !entry.IsDir() || !shownFolder(entry.Name()) || slices.Contains(secrets, child) {
			continue
		}
		if len(view.Folders) == browseShown {
			view.More = true
			break
		}
		view.Folders = append(view.Folders, browsedFolder{Name: entry.Name(), Path: child, Writable: syscall.Access(child, mayWrite) == nil})
	}
	return view, nil
}

func browseError(err error) error {
	switch {
	case errors.Is(err, syscall.ENOTDIR):
		return newScheduleError(http.StatusConflict, "not_folder", "This is a file, not a folder.")
	case errors.Is(err, fs.ErrPermission):
		return deniedFolder()
	}
	return err
}

// deniedFolder is the 403 for a folder that the service account may not open.
func deniedFolder() *scheduleError {
	return newScheduleError(http.StatusForbidden, "denied", "NightAgent runs as "+serviceAccount()+" and may not open this folder.")
}

// createFolder makes a folder, and those above it that are missing, inside one
// of the places.
func createFolder(ctx context.Context, s *settings, path string) (string, error) {
	root, rel, real, err := openPlace(ctx, s, path)
	if errors.Is(err, errPlaceRefused) {
		return "", newScheduleError(http.StatusForbidden, "place_refused", "NightAgent does not create folders there. Create it yourself and give "+serviceAccount()+" write access.")
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	if info, err := root.Lstat(rel); err == nil {
		if info.IsDir() {
			return "", newScheduleError(http.StatusConflict, "exists", "This folder is already there.")
		}
		return "", newScheduleError(http.StatusConflict, "not_folder", "A file with this name is already there.")
	}
	err = root.MkdirAll(rel, 0750)
	if errors.Is(err, syscall.ENOTDIR) {
		return "", newScheduleError(http.StatusConflict, "not_folder", "A file is in the way of this folder.")
	}
	if errors.Is(err, fs.ErrPermission) {
		return "", newScheduleError(http.StatusForbidden, "denied", "NightAgent runs as "+serviceAccount()+" and may not create a folder there.")
	}
	if err != nil {
		return "", err
	}
	return real, nil
}

// inFolderTime runs work on a folder that a person chose, which can be on a
// share that does not answer.
func inFolderTime[T any](ctx context.Context, key string, do func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, browseTime)
	defer cancel()
	var result, none T
	err := folderChecks.answer(ctx, key, func() (err error) { result, err = do(ctx); return err })
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, errFoldersBusy):
		return none, newScheduleError(http.StatusServiceUnavailable, "no_answer", "This folder does not answer. Check that the disk or the network share is there.")
	case err != nil:
		return none, err
	}
	return result, nil
}
