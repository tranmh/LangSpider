package repo

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseSourceRejects(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		"", "  ", "-", "--upload-pack=touch /tmp/x", "-u https://example.com/a/b",
		"http://example.com/a/b", "file:///etc", "ftp://example.com/a", "ext::sh -c id",
		"https://", "https://example.com", "https://example.com/", "https:///a/b",
		"https://user:secret@example.com/a/b", "https://ghp_token@example.com/a/b",
		"ssh://git:secret@example.com/a/b", "ssh://-oProxyCommand=id/a", "ssh://-oX@example.com/a",
		"-oProxyCommand=id@example.com:a/b", "git@-oProxyCommand=id:a/b", "git@example.com:-a",
		"https://example.com/a/b?x=1", "https://example.com/a/b#frag", "https://example.com/%zz",
		"/does/not/exist", "example.com/a/b", file,
	} {
		src, err := ParseSource(s)
		if err == nil {
			t.Errorf("%q accepted: %+v", s, src)
		} else if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "ghp_token") {
			t.Errorf("%q: error leaks credentials: %v", s, err)
		}
	}
}

func TestParseSourceURLs(t *testing.T) {
	same := []string{
		"https://github.com/Acme/My.Repo",
		"https://GitHub.com/Acme/My.Repo.git",
		"https://github.com/Acme/My.Repo/",
		"ssh://git@github.com/Acme/My.Repo.git",
		"git@github.com:Acme/My.Repo.git",
		" git://github.com/Acme/My.Repo ",
	}
	first, err := ParseSource(same[0])
	if err != nil {
		t.Fatal(err)
	}
	// Pinned: changing the derivation orphans ingested repos.
	if first.ID != "my-repo-fc000565f7" || first.Name != "My.Repo" || first.Local {
		t.Errorf("got %+v", first)
	}
	for _, s := range same {
		src, err := ParseSource(s)
		if err != nil || src.ID != first.ID || src.Location != strings.TrimSpace(s) {
			t.Errorf("%q: got %+v, %v", s, src, err)
		}
	}
	for _, s := range []string{"https://github.com/other/My.Repo", "https://gitlab.com/Acme/My.Repo", "https://example.com/-/???"} {
		if src, err := ParseSource(s); err == nil && src.ID == first.ID {
			t.Errorf("%q has the same id", s)
		}
	}
}

func TestIDForm(t *testing.T) {
	for _, name := range []string{"a", "Ünï/../x", "...", strings.Repeat("long-", 30), "-x-"} {
		if id := makeID(name, "key"); !ValidID(id) || len(id) > 60 {
			t.Errorf("%q gives invalid id %q", name, id)
		}
	}
	for _, id := range []string{"", "..", ".", "a/b", "../a", "-a", "a.b", "A", "a\n"} {
		if ValidID(id) {
			t.Errorf("%q is accepted as id", id)
		}
	}
	if RemoveClone(t.TempDir(), "..") == nil {
		t.Error("RemoveClone accepts ..")
	}
}

func TestLocalSourceThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	a, err1 := ParseSource(dir)
	b, err2 := ParseSource(link)
	if err1 != nil || err2 != nil || a != b || !a.Local {
		t.Errorf("got %+v and %+v (%v, %v)", a, b, err1, err2)
	}
}

func writeTree(t *testing.T, dir string, files ...string) {
	t.Helper()
	for _, f := range files {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func list(t *testing.T, dir string) (*Checkout, []string) {
	t.Helper()
	src, err := ParseSource(dir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Open(t.Context(), src, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	paths, err := c.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return c, paths
}

func TestList(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir,
		"main.go", "ü n.js", "lib.min.js", "vendor/v.go", "a/vendor/v.go", "node_modules/m/i.js",
		"web/dist/out.js", "web/build/out.js", "internal/build/build.go", "internal/build/sub/x.js",
		"ignored/x.go", ".gitignore")
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("ignored/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "huge.js"), make([]byte, maxFileSize+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "link.js")); err != nil {
		t.Fatal(err)
	}
	tracked := []string{".gitignore", "internal/build/build.go", "internal/build/sub/x.js", "main.go", "ü n.js"}

	// Without git, .gitignore does not apply and build/ counts as output.
	c, got := list(t, dir)
	if want := slices.Insert(slices.Clone(tracked), 1, "ignored/x.go"); !slices.Equal(got, want) {
		t.Errorf("walk: got %q, want %q", got, want)
	}
	if c.Commit != "" {
		t.Errorf("commit of a plain directory: %q", c.Commit)
	}
	if _, err := c.ReadFile("link.js"); err == nil {
		t.Error("read through a symlink leaving the repo")
	}

	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	run("add", "main.go")
	run("commit", "-q", "-m", "x")
	writeTree(t, dir, "deleted.go")
	run("add", "deleted.go")
	os.Remove(filepath.Join(dir, "deleted.go"))
	c, got = list(t, dir)
	if want := slices.Insert(slices.Clone(tracked), 4, "web/build/out.js"); !slices.Equal(got, want) {
		t.Errorf("git: got %q, want %q", got, want)
	}
	if len(c.Commit) != 40 {
		t.Errorf("commit = %q", c.Commit)
	}
}
