package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A claim says that nobody else has a prompt, and the run says which text of it
// ran. These tests begin a start after one that died with its claim, when its
// run has other texts of the prompt than the claimed one.
const identityName = "1a-work.md"

// identityStart is the start after the run "night", which has these texts.
func identityStart(texts ...string) sourceStart {
	return sourceStart{
		Token: "next", Instance: "instance",
		Committed: map[string]bool{"night": true},
		Took:      map[string]map[string]bool{"night": {identityName: true}},
		Texts:     map[string]map[string][]string{"night": {identityName: texts}},
	}
}

// identityFolder is a folder source with a claim of the run "night" on a prompt
// with the text "B".
func identityFolder(t *testing.T) (src source, inbox string) {
	t.Helper()
	ctx := context.Background()
	root, inbox := sharedInbox(t, map[string]string{identityName: "B"})
	_, src = folderClaimEngine(t, root)
	lease, err := src.Begin(ctx, sourceStart{Token: "night", Instance: "instance"})
	must(t, err)
	_, entry, err := src.Read(ctx, sourceEntry{Name: identityName})
	must(t, err)
	lost, err := claimCollectedSource(ctx, src, lease, []sourceEntry{entry})
	must(t, err)
	if len(lost) != 0 || len(claimFiles(t, inbox)) != 1 {
		t.Fatalf("lost = %+v, claims %q", lost, claimFiles(t, inbox))
	}
	src.(interface{ abandon(sourceLease) }).abandon(lease)
	return src, inbox
}

// identityBegin begins the next start and ends it again with nothing taken.
func identityBegin(t *testing.T, src source, start sourceStart) []sourceEntry {
	t.Helper()
	ctx := context.Background()
	lease, err := src.Begin(ctx, start)
	must(t, err)
	listed, err := src.List(ctx)
	must(t, err)
	src.Finish(ctx, lease, false, nil)
	return listed
}

func TestSourceFolderIdentityOlderTextRan(t *testing.T) {
	older, same := digest([]byte("A")), digest([]byte("B"))
	for _, test := range []struct {
		name  string
		texts []string
		stays bool
	}{
		{"only an older text ran", []string{older}, true},
		{"both texts ran", []string{older, same}, false},
		{"an older text ran, and one that was not recorded", []string{older, ""}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			src, inbox := identityFolder(t)
			listed := identityBegin(t, src, identityStart(test.texts...))
			if !test.stays {
				if names := inboxNames(t, inbox); len(names) != 0 {
					t.Fatalf("inbox = %q, want it empty", names)
				}
				return
			}
			if names := inboxNames(t, inbox); !slices.Equal(names, []string{identityName}) {
				t.Fatalf("inbox = %q, want the prompt without a claim", names)
			}
			if len(listed) != 1 || listed[0].Held {
				t.Fatalf("listed = %+v, want the prompt free", listed)
			}
		})
	}
}

// A prompt that was being removed, and whose name a newer one has by now, is
// deleted only when its own text ran.
func TestSourceFolderIdentityAside(t *testing.T) {
	for what, test := range map[string]struct {
		text  string
		stays bool
	}{"an older text ran": {"A", true}, "its text ran": {"B", false}} {
		t.Run(what, func(t *testing.T) {
			src, inbox := identityFolder(t)
			aside := filepath.Join(inbox, asidePrefix+"instance-1")
			must(t, os.Mkdir(aside, 0700))
			must(t, os.Rename(filepath.Join(inbox, identityName), filepath.Join(aside, identityName)))
			write(t, filepath.Join(inbox, identityName), "Newer")
			identityBegin(t, src, identityStart(digest([]byte(test.text))))
			want := []string{identityName}
			if test.stays {
				want = []string{filepath.Base(aside), identityName}
			}
			if names := inboxNames(t, inbox); !slices.Equal(names, want) {
				t.Fatalf("inbox = %q, want %q", names, want)
			}
			if test.stays && fileText(t, filepath.Join(aside, identityName)) != "B" {
				t.Fatal("the prompt aside has another text")
			}
		})
	}
}

// A run of an earlier release did not record its texts. The claim decides then,
// since it must not be held for ever.
func TestSourceFolderIdentityUnknownText(t *testing.T) {
	src, inbox := identityFolder(t)
	identityBegin(t, src, identityStart(""))
	if names := inboxNames(t, inbox); len(names) != 0 {
		t.Fatalf("inbox = %q, want it empty", names)
	}
}

// The steps from the default inbox have their digest too, or a claim of it could
// never be compared.
func TestSourceFolderIdentityDefaultInbox(t *testing.T) {
	s := quietSettings(t, nil)
	prompts(t, s, map[string]string{identityName: "B"})
	r, err := triggered(idleEngine(t, s), "manual")
	must(t, err)
	if got := r.Steps[0].SourceDigest; got != digest([]byte("B")) {
		t.Fatalf("the step has the source digest %q", got)
	}
}
