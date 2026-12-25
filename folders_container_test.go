package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const mountInfo = `690 583 0:62 / / rw,relatime master:267 - overlay overlay rw,lowerdir=/var/lib/docker
700 690 0:71 / /proc rw,nosuid - proc proc rw
701 690 8:1 /var/lib/docker/containers/abc/hosts /etc/hosts rw,relatime - ext4 /dev/sda1 rw
702 690 8:1 /var/lib/docker/volumes/nightagent_share/_data /share rw,relatime master:1 - ext4 /dev/sda1 rw
703 690 8:1 /srv/my\040notes /mnt/my\040notes rw,relatime - ext4 /dev/sda1 rw
704 690 0:80 / /mnt/nas rw,relatime - nfs4 10.0.0.2:/data rw
broken line
`

func TestMounts(t *testing.T) {
	mounts := parseMounts(mountInfo)
	if len(mounts) != 6 {
		t.Fatalf("mounts: %+v", mounts)
	}
	if want := (mountPoint{Root: "/srv/my notes", Path: "/mnt/my notes", Type: "ext4"}); mounts[4] != want {
		t.Errorf("escaped: %+v", mounts[4])
	}
	for path, want := range map[string]string{"/share/inbox": "/share", "/shared": "/", "/mnt/nas/a": "/mnt/nas", "/mnt": "/"} {
		if got, ok := mountOf(mounts, path); !ok || got.Path != want {
			t.Errorf("mount of %s: %+v", path, got)
		}
	}
	for kind, network := range map[string]bool{"nfs4": true, "cifs": true, "fuse.sshfs": true, "9p": true, "ext4": false, "overlay": false, "fuse.fuse-overlayfs": false} {
		if (networkType(kind) != "") != network {
			t.Errorf("%s on the network: %v", kind, !network)
		}
	}
}

func TestContainerRuntime(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("NIGHTAGENT_CONTAINER", "no")
	if got := realContainerRuntime(); got != "" {
		t.Errorf("turned off: %q", got)
	}
	t.Setenv("NIGHTAGENT_CONTAINER", "docker")
	if _, err := os.Stat("/run/.containerenv"); err != nil && realContainerRuntime() != "Docker" {
		t.Errorf("marked by the image: %q", realContainerRuntime())
	}
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	if got := realContainerRuntime(); got != "Kubernetes" {
		t.Errorf("in Kubernetes: %q", got)
	}
}

// volumesInTemp lets a volume be in the temporary folder of the tests, which is
// below a system folder, whose volumes are left out.
func volumesInTemp(t *testing.T) {
	t.Helper()
	systems := systemFolders
	systemFolders = []string{"etc"}
	t.Cleanup(func() { systemFolders = systems })
}

func TestFoldersInContainer(t *testing.T) {
	s := testSettings(t, nil)
	dir := filepath.Dir(s.file)
	share, extra, keys := s.path("share"), filepath.Join(dir, "extra"), filepath.Join(dir, "keys")
	for _, path := range []string{extra, keys} {
		must(t, os.Mkdir(path, 0700))
	}
	t.Setenv("NIGHTAGENT_SSH_IDENTITY", filepath.Join(keys, "id"))
	inContainer(t,
		mountPoint{Root: "/", Path: "/", Type: "overlay"},
		mountPoint{Root: "/etc/hosts", Path: "/etc/hosts", Type: "ext4"},
		mountPoint{Root: "/var/lib/docker/volumes/nightagent_share/_data", Path: share, Type: "ext4"},
		mountPoint{Root: "/srv/extra", Path: extra, Type: "ext4"},
		mountPoint{Root: "/srv/keys", Path: keys, Type: "ext4"},
	)
	volumesInTemp(t)
	e := idleEngine(t, s)
	view := foldersCall(t, e, "GET", "/api/folders", "")
	want := []containerVolume{{Path: share, Name: "nightagent_share"}, {Path: extra, Host: "/srv/extra"}}
	if view.Container == nil || view.Container.Runtime != "Docker" || !reflect.DeepEqual(view.Container.Volumes, want) || view.Restart != "docker compose restart nightagent" {
		t.Fatalf("container: %+v, restart %q", view.Container, view.Restart)
	}
	for _, r := range view.Folders {
		if len(r.Issues) != 0 {
			t.Errorf("%s on the volume: %+v", r.Key, r.Issues)
		}
	}
	lost := filepath.Join(dir, "lost")
	if text := folderNamed(t, checkDraft(t, e, map[string]string{"inbox": lost}), "inbox").problem(); !strings.Contains(text, "not on a volume") || !strings.Contains(text, share+" or "+extra) {
		t.Errorf("outside the volumes: %q", text)
	}
	if r := folderNamed(t, checkDraft(t, e, map[string]string{"inbox": filepath.Join(extra, "inbox")}), "inbox"); !r.CanCreate || r.problem() != "" {
		t.Errorf("on the other volume: %+v", r)
	}
	moved := checkDraft(t, e, map[string]string{"share": lost})
	if folderNamed(t, moved, "share").problem() == "" || strings.Contains(folderNamed(t, moved, "inbox").problem(), "volume") {
		t.Errorf("only the Data folder says that it is not on a volume: %+v", moved.Folders)
	}
	places := browse(t, e, "").Places
	if len(places) != 2 || places[0].Path != share || places[1].Path != extra {
		t.Errorf("places in a container: %+v", places)
	}
	if response := send(e, "GET", "/api/fs/dirs?path="+dir, "", nil); response.Code != 403 {
		t.Errorf("browse outside the volumes: %d %s", response.Code, response.Body)
	}
}
