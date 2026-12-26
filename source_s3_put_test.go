package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// drop deletes an object, as another program does.
func (f *fakeS3) drop(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, key)
}

// all gives every object as "key=body".
func (f *fakeS3) all(prefix string) []string {
	var found []string
	for _, key := range f.keys(prefix) {
		found = append(found, strings.TrimPrefix(key, prefix)+"="+string(f.object(key)))
	}
	return found
}

// localFiles is a folder with the files, given as name and content in turns.
func localFiles(t *testing.T, pairs ...string) string {
	t.Helper()
	dir := t.TempDir()
	for i := 0; i < len(pairs); i += 2 {
		write(t, filepath.Join(dir, pairs[i]), pairs[i+1])
	}
	return dir
}

// Two NightAgents put a new prompt with the same name at the same time. The
// winner's prompt and files stay as they are, and nothing of the loser does.
func TestS3EnqueueTwoInstances(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const name, inbox = "1a-new.md", "team/inbox/"
	engineOn := func(t *testing.T, fake *fakeS3) *engine {
		s := quietSettings(t, nil)
		return withSources(t, s, nightS3(t, s, fake, "bucket"))
	}
	for step, at := range map[string]string{
		"before the first file":  "1a-new.files/a.txt",
		"before the second file": "1a-new.files/b.txt",
		"before the prompt":      name,
	} {
		for kind, files := range map[string][]string{
			"the same names": {"a.txt", "winner a", "b.txt", "winner b"},
			"the same bytes": {"a.txt", "loser a", "b.txt", "loser b"},
			"other names":    {"c.txt", "winner c"},
			"no files":       nil,
		} {
			t.Run(kind+" "+step, func(t *testing.T) {
				fake := newFakeS3(t)
				loser, winner := engineOn(t, fake), engineOn(t, fake)
				winnerFiles := ""
				var want []string
				if files != nil {
					winnerFiles = localFiles(t, files...)
				}
				for i := 0; i < len(files); i += 2 {
					want = append(want, "1a-new.files/"+files[i]+"="+files[i+1])
				}
				want = append(want, name+"=Winner")
				raced := false
				var won error
				fake.before = func(method, key string) {
					if method == http.MethodPut && key == inbox+at && !raced {
						raced = true
						won = winner.enqueuePrompt(ctx, "bucket", name, []byte("Winner"), winnerFiles, false)
					}
				}
				err := loser.enqueuePrompt(ctx, "bucket", name, []byte("Loser"), localFiles(t, "a.txt", "loser a", "b.txt", "loser b"), false)
				if !raced {
					t.Fatal("there was no race")
				}
				got := fake.all(inbox)
				if won != nil { // The other one was first with a file, so it keeps the name.
					want = []string{"1a-new.files/a.txt=loser a", "1a-new.files/b.txt=loser b", name + "=Loser"}
					if !errors.Is(won, fs.ErrExist) || err != nil {
						t.Fatalf("errors = %v, %v", won, err)
					}
				} else if !errors.Is(err, fs.ErrExist) {
					t.Fatalf("the loser got %v", err)
				}
				if !slices.Equal(got, want) {
					t.Fatalf("objects = %q, want %q", got, want)
				}
			})
		}
	}
}

func TestS3EnqueueFailures(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const prompt, a, b = "team/inbox/1a-new.md", "team/inbox/1a-new.files/a.txt", "team/inbox/1a-new.files/b.txt"
	enqueue := func(t *testing.T, fake *fakeS3) error {
		s := quietSettings(t, nil)
		e := withSources(t, s, nightS3(t, s, fake, "bucket"))
		return e.enqueuePrompt(ctx, "bucket", "1a-new.md", []byte("New"), localFiles(t, "a.txt", "a", "b.txt", "b"), false)
	}
	for _, key := range []string{a, b, prompt} {
		t.Run("a lost answer for "+key, func(t *testing.T) {
			fake := newFakeS3(t)
			fake.dropPutReply[key] = 1
			if err := enqueue(t, fake); err != nil {
				t.Fatalf("enqueue = %v", err)
			}
			if keys := fake.keys("team/"); !slices.Equal(keys, []string{a, b, prompt}) {
				t.Fatalf("objects = %q", keys)
			}
		})
		t.Run("a refusal of "+key, func(t *testing.T) {
			fake := newFakeS3(t)
			fake.fail("PUT "+key, 10, http.StatusForbidden, "AccessDenied")
			if err := enqueue(t, fake); err == nil {
				t.Fatal("enqueue did not fail")
			}
			if keys := fake.keys("team/"); len(keys) != 0 {
				t.Fatalf("objects = %q", keys)
			}
		})
	}
	for _, known := range []bool{true, false} {
		t.Run(fmt.Sprintf("a prompt written without any answer, looked up %t", known), func(t *testing.T) {
			fake := newFakeS3(t)
			fake.dropPutReply[prompt] = 1
			puts := 0
			fake.before = func(method, key string) {
				if method != http.MethodPut || key != prompt {
					return
				}
				if puts++; puts == 2 {
					fake.fail("PUT "+prompt, 1, http.StatusServiceUnavailable, "")
					if !known {
						fake.fail("HEAD "+prompt, 10, http.StatusServiceUnavailable, "")
					}
				}
			}
			if err := enqueue(t, fake); (err == nil) != known {
				t.Fatalf("enqueue = %v", err)
			}
			if keys := fake.keys("team/"); !slices.Equal(keys, []string{a, b, prompt}) {
				t.Fatalf("objects = %q", keys)
			}
		})
	}
	t.Run("files of another request that is not done", func(t *testing.T) {
		fake := newFakeS3(t)
		const theirs = "team/inbox/1a-new.files/c.txt"
		fake.before = func(method, key string) {
			if method == http.MethodPut && key == b {
				fake.put(theirs, "theirs")
			}
		}
		if err := enqueue(t, fake); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("enqueue = %v", err)
		}
		if keys := fake.keys("team/"); !slices.Equal(keys, []string{theirs}) {
			t.Fatalf("objects = %q", keys)
		}
	})
	t.Run("storage without conditional writes", func(t *testing.T) {
		fake := newFakeS3(t)
		fake.ignoreIfNone = true
		must(t, enqueue(t, fake))
		fake.put(prompt, "Theirs")
		if err := enqueue(t, fake); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("second enqueue = %v", err)
		}
		if got := fake.all("team/inbox/"); !slices.Equal(got, []string{"1a-new.files/a.txt=a", "1a-new.files/b.txt=b", "1a-new.md=Theirs"}) {
			t.Fatalf("objects = %q", got)
		}
	})
}

// A move of files, as a rename does it, removes only what it copied itself.
func TestS3MoveFiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const from, to = "team/inbox/from.files/", "team/inbox/to.files/"
	tests := []struct {
		name  string
		setup func(*fakeS3)
		want  []string
	}{
		{"another file is at the target by now", func(f *fakeS3) {
			f.before = func(method, key string) {
				if method == http.MethodPut && key == to+"b.txt" {
					f.put(key, "theirs")
				}
			}
		}, []string{"from.files/a.txt=a", "from.files/b.txt=b", "to.files/b.txt=theirs"}},
		{"an original changes meanwhile", func(f *fakeS3) {
			f.before = func(method, key string) {
				if method == http.MethodDelete && key == from+"b.txt" {
					f.before = nil
					f.put(key, "newer")
				}
			}
		}, []string{"from.files/a.txt=a", "from.files/b.txt=newer"}},
		{"an original cannot be removed", func(f *fakeS3) {
			f.fail("DELETE "+from+"b.txt", 10, http.StatusForbidden, "AccessDenied")
		}, []string{"from.files/a.txt=a", "from.files/b.txt=b"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := newFakeS3(t)
			src := testS3Source(t, fake)
			fake.put(from+"a.txt", "a")
			fake.put(from+"b.txt", "b")
			test.setup(fake)
			if err := src.MoveFiles(ctx, "from.md", "to.md"); err == nil {
				t.Fatal("the move did not fail")
			}
			if got := fake.all("team/inbox/"); !slices.Equal(got, test.want) {
				t.Fatalf("objects = %q, want %q", got, test.want)
			}
		})
	}
}

// In a folder the files get their name with one rename and the prompt with one
// link, so of two NightAgents the later one touches nothing of the other.
func TestSourceFolderEnqueueTwoInstances(t *testing.T) {
	inbox, link := t.TempDir(), linkPrompt
	t.Cleanup(func() { linkPrompt = link })
	one, two := &folderSource{inbox: inbox}, &folderSource{inbox: inbox}
	ctx := context.Background()
	var other error
	linkPrompt = func(from, to string) error {
		linkPrompt = link
		other = two.putPrompt(ctx, "1a-new.md", []byte("Two"), localFiles(t, "a.txt", "two", "c.txt", "two"), nil)
		return link(from, to)
	}
	must(t, one.putPrompt(ctx, "1a-new.md", []byte("One"), localFiles(t, "a.txt", "one"), nil))
	if !errors.Is(other, fs.ErrExist) {
		t.Fatalf("the second one got %v", other)
	}
	entries, err := os.ReadDir(inbox)
	must(t, err)
	files, err := os.ReadDir(filepath.Join(inbox, "1a-new.files"))
	must(t, err)
	body, err := os.ReadFile(filepath.Join(inbox, "1a-new.files", "a.txt"))
	if err != nil || string(body) != "one" || len(entries) != 2 || len(files) != 1 {
		t.Fatalf("a.txt = %q, %v; %d entries and %d files", body, err, len(entries), len(files))
	}
}

// An output that became a link after the run is not followed.
func TestS3PublishRefusesLinks(t *testing.T) {
	fake := newFakeS3(t)
	src := testS3Source(t, fake)
	dir := t.TempDir()
	private, answer := filepath.Join(dir, "private.txt"), filepath.Join(dir, "answer.md")
	write(t, private, "private")
	must(t, os.Symlink(private, answer))
	err := src.Publish(context.Background(), outputSet{Run: "run", Step: "one.md", Files: []outputFile{{Rel: "results/run/one.md", Path: answer}}})
	if err == nil || len(fake.keys("")) != 0 {
		t.Fatalf("Publish = %v, objects %q", err, fake.keys(""))
	}
}
