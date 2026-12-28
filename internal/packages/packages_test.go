package packages_test

import (
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"langspider/internal/extract"
	"langspider/internal/lang"
	"langspider/internal/manifest"
	"langspider/internal/packages"
	"langspider/internal/resolve"
)

func build(t *testing.T, fsys fs.FS) packages.Graph {
	t.Helper()
	read := func(p string) ([]byte, error) { return fs.ReadFile(fsys, p) }
	var paths, sources []string
	if err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			paths = append(paths, p)
			if lang.ForPath(p) != nil {
				sources = append(sources, p)
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	files, err := extract.Files(t.Context(), sources, read, nil)
	if err != nil {
		t.Fatal(err)
	}
	manifests := manifest.Parse(paths, read)
	imports := resolve.Imports(resolve.Repo{Paths: paths, Files: files, Manifests: manifests, Read: read})
	return packages.Build(paths, files, imports, manifests, read)
}

func describe(g packages.Graph) string {
	var out strings.Builder
	name := map[packages.Key]string{}
	for _, p := range g.Packages {
		name[p.Key] = p.Name
		switch {
		case p.Builtin:
			fmt.Fprintf(&out, "builtin %s\n", p.Name)
		case p.External:
			fmt.Fprintf(&out, "external %s %s\n", p.Name, p.Version)
		default:
			var files []string
			for f, key := range g.OfFile {
				if key == p.Key {
					files = append(files, f)
				}
			}
			slices.Sort(files)
			fmt.Fprintf(&out, "%s: %s\n", p.Name, strings.Join(files, " "))
		}
	}
	builtin := map[packages.Key]bool{}
	for _, p := range g.Packages {
		builtin[p.Key] = p.Builtin
	}
	for _, d := range g.Dependencies {
		if !builtin[d.To] {
			fmt.Fprintf(&out, "%s -> %s %d/%d\n", d.From.Name, d.To.Name, d.Weight, d.Files)
		}
	}
	for _, d := range g.Declarations {
		fmt.Fprintf(&out, "declares %s %s %s in %s\n", d.Package.Name, d.Version, d.Scope, d.Manifest)
	}
	return out.String()
}

// TestFixtures compares the package graph of each fixture with its golden file.
// Run with UPDATE_GOLDEN=1 to rewrite them, and check the difference by hand.
func TestFixtures(t *testing.T) {
	for _, name := range []string{"go", "js", "python", "php", "c", "cpp", "csharp"} {
		got := describe(build(t, os.DirFS("../../testdata/"+name)))
		golden := "testdata/" + name + ".txt"
		if os.Getenv("UPDATE_GOLDEN") != "" {
			if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, want)
		}
	}
}
