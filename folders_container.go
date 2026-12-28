package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Where the folders really are: the mounts of this machine, and whether
// NightAgent runs in a container, where only a volume outlives the container.

// mountPoint is one line of /proc/self/mountinfo.
type mountPoint struct {
	Root string // the folder of the file system that is mounted
	Path string
	Type string
}

// mountPoints lists what is mounted. It is empty where the system has no such
// list, such as on macOS. Tests replace it.
var mountPoints = func() []mountPoint {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	return parseMounts(string(b))
}

// parseMounts reads "36 35 98:0 /folder /mounted-at opts [tags] - type source opts".
func parseMounts(text string) []mountPoint {
	var found []mountPoint
	for _, line := range strings.Split(text, "\n") {
		words := strings.Fields(line)
		dash := slices.Index(words, "-")
		if dash < 6 || len(words) < dash+2 {
			continue
		}
		found = append(found, mountPoint{Root: unescapeMount(words[3]), Path: unescapeMount(words[4]), Type: words[dash+1]})
	}
	return found
}

var mountEscape = regexp.MustCompile(`\\[0-7]{3}`)

// unescapeMount turns \040 and the like back into the character.
func unescapeMount(text string) string {
	return mountEscape.ReplaceAllStringFunc(text, func(code string) string {
		n, err := strconv.ParseUint(code[1:], 8, 8)
		if err != nil {
			return code
		}
		return string([]byte{byte(n)})
	})
}

// mountOf is the mount that holds path. A later mount hides an earlier one at
// the same place.
func mountOf(mounts []mountPoint, path string) (mountPoint, bool) {
	var best mountPoint
	found := false
	for _, mount := range mounts {
		if contains(mount.Path, path) && (!found || len(mount.Path) >= len(best.Path)) {
			best, found = mount, true
		}
	}
	return best, found
}

// networkType names the file system of a mount that another machine serves, or "".
func networkType(kind string) string {
	switch {
	case slices.Contains([]string{"nfs", "nfs4", "cifs", "smb3", "smbfs", "9p", "ceph", "glusterfs", "afs"}, kind):
		return kind
	case strings.HasPrefix(kind, "fuse.") && kind != "fuse.fuse-overlayfs" && kind != "fuse.lxcfs":
		return kind
	}
	return ""
}

// containerView is what the page says about the container.
type containerView struct {
	Runtime string            `json:"runtime"`
	Volumes []containerVolume `json:"volumes"`
}

// containerVolume is a folder that outlives the container. Name is the name of
// a Docker volume; Host is the folder on the host for any other mount, as far
// as the container can see it.
type containerVolume struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
	Host string `json:"host,omitempty"`
}

// containerRuntime names what runs the container that NightAgent is in, or "".
// The image sets NIGHTAGENT_CONTAINER; "no" says that it is an ordinary
// machine, for a system container that looks like Docker. Tests replace it.
var containerRuntime = func() string {
	exists := func(path string) bool { _, err := os.Stat(path); return err == nil }
	marked := os.Getenv("NIGHTAGENT_CONTAINER")
	switch {
	case marked == "no":
		return ""
	case os.Getenv("KUBERNETES_SERVICE_HOST") != "":
		return "Kubernetes"
	case exists("/run/.containerenv"):
		return "Podman"
	case marked != "" || exists("/.dockerenv"):
		return "Docker"
	}
	return ""
}

var dockerVolume = regexp.MustCompile(`/volumes/([^/]+)/_data$`)

// containerOf describes the container, or is nil on an ordinary machine. The
// folder of the settings file is no place for data, so its volume is left out.
func containerOf(s *settings) *containerView {
	runtime := containerRuntime()
	if runtime == "" {
		return nil
	}
	view := &containerView{Runtime: runtime, Volumes: []containerVolume{}}
	own, secrets := folderPath(s, "share"), secretFolders(s)
	for _, mount := range mountPoints() {
		secret := slices.ContainsFunc(secrets, func(path string) bool { return contains(path, mount.Path) || contains(mount.Path, path) })
		settingsFile := contains(mount.Path, configFolder(s)) && !contains(mount.Path, own)
		if mount.Path == "/" || systemFolder(mount.Path) || secret || settingsFile || !mount.folder() {
			continue
		}
		volume := containerVolume{Path: mount.Path}
		if name := dockerVolume.FindStringSubmatch(mount.Root); name != nil {
			volume.Name = name[1]
		} else if mount.Root != "/" {
			volume.Host = mount.Root
		}
		view.Volumes = append(view.Volumes, volume)
	}
	return view
}

// folder says whether a folder is mounted there, not a single file. It does not
// ask a network share, which may not answer.
func (m mountPoint) folder() bool {
	if networkType(m.Type) != "" {
		return true
	}
	info, err := os.Stat(m.Path)
	return err == nil && info.IsDir()
}

// onVolume says whether path outlives the container.
func (c *containerView) onVolume(path string) bool {
	return slices.ContainsFunc(c.Volumes, func(volume containerVolume) bool { return contains(volume.Path, path) })
}

// riskKeep is how long an answer of dataAtRisk is used again.
const riskKeep = 30 * time.Second

// dataAtRisk says whether the Data folder is lost with the container, as its
// row in Settings does. The answer is kept for riskKeep, and a folder that
// does not answer keeps the last one.
func (e *engine) dataAtRisk(ctx context.Context, s *settings) bool {
	c := containerOf(s)
	if c == nil {
		return false
	}
	path := folderPath(s, "share")
	e.risk.Lock()
	defer e.risk.Unlock()
	if e.risk.path == path && time.Since(e.risk.at) < riskKeep {
		return e.risk.value
	}
	if e.risk.path != path {
		e.risk.value = false
	}
	found := lookAtFolders(ctx, []string{path})[path]
	if found.state != folderNoAnswer {
		e.risk.value = !c.onVolume(found.real)
	}
	e.risk.at, e.risk.path = time.Now(), path
	return e.risk.value
}

// volumeHint names the volumes that a folder can be on.
func (c *containerView) volumeHint() string {
	if len(c.Volumes) == 0 {
		return ""
	}
	paths := make([]string, 0, len(c.Volumes))
	for _, volume := range c.Volumes {
		paths = append(paths, volume.Path)
	}
	return " Choose a folder inside " + strings.Join(paths, " or ") + "."
}

// systemFolders are the top folders that belong to the system, on Linux and macOS.
var systemFolders = []string{
	"bin", "boot", "dev", "etc", "lib", "lib32", "lib64", "libx32", "lost+found", "proc", "root", "run", "sbin", "snap", "sys", "tmp", "usr", "var",
	"Applications", "Library", "System", "cores", "private",
}

func systemFolder(path string) bool {
	top, _, _ := strings.Cut(strings.TrimPrefix(filepath.ToSlash(path), "/"), "/")
	return slices.Contains(systemFolders, top)
}

func configFolder(s *settings) string {
	return absolutePath(filepath.Dir(s.file))
}

// absolutePath is path from the root. It stays as written when the working
// folder is gone, which filepath.Abs needs.
func absolutePath(path string) string {
	if absolute, err := filepath.Abs(path); err == nil {
		return absolute
	}
	return path
}
