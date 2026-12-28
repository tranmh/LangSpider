package repo

import (
	"context"
	"io/fs"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// maxFileSize excludes generated bundles and data files.
const maxFileSize = 1 << 20

// List returns the repo-relative paths of the files worth analysing, sorted.
// It includes files of all types, as resolvers need manifests and want to tell
// assets from missing files.
func (c *Checkout) List(ctx context.Context) ([]string, error) {
	paths, err := c.gitFiles(ctx)
	fromGit := err == nil && len(paths) > 0
	// No files at all also means the directory is itself ignored by an outer repo.
	if !fromGit {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if paths, err = c.walk(ctx); err != nil {
			return nil, err
		}
	}
	slices.Sort(paths)
	paths = slices.Compact(paths) // unmerged files are listed once per stage

	goDirs := map[string]bool{}
	for _, p := range paths {
		if strings.HasSuffix(p, ".go") {
			goDirs[path.Dir(p)] = true
		}
	}
	return slices.DeleteFunc(paths, func(p string) bool {
		if excluded(p) || !fromGit && inBuildOutput(p, goDirs) {
			return true
		}
		// Drops symlinks, submodules and files deleted from the work tree.
		info, err := c.root.Lstat(p)
		return err != nil || !info.Mode().IsRegular() || info.Size() > maxFileSize
	}), nil
}

// gitFiles lists tracked and untracked but not ignored files. It fails if the
// directory is not in a git work tree.
func (c *Checkout) gitFiles(ctx context.Context) ([]string, error) {
	out, err := git(ctx, c.Dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), nil
}

func (c *Checkout) walk(ctx context.Context) ([]string, error) {
	var paths []string
	err := fs.WalkDir(c.root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if p == "." {
				return err
			}
			return nil // unreadable directory: skip it
		}
		if d.IsDir() {
			if skipDir[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		paths = append(paths, p)
		return nil
	})
	return paths, err
}

var skipDir = map[string]bool{".git": true, "vendor": true, "node_modules": true, "dist": true}

// excluded reports whether p is third-party, generated or not storable.
func excluded(p string) bool {
	if !utf8.ValidString(p) || strings.HasSuffix(p, ".min.js") {
		return true
	}
	dirs := strings.Split(p, "/")
	return slices.ContainsFunc(dirs[:len(dirs)-1], func(d string) bool { return skipDir[d] })
}

// inBuildOutput reports whether p is below a directory called "build". Outside
// git that is taken for build output, unless it has Go files directly in it, as
// "build" is a common Go package name. In a git work tree .gitignore excludes
// the output, and what remains are usually build scripts.
func inBuildOutput(p string, goDirs map[string]bool) bool {
	for dir := path.Dir(p); dir != "."; dir = path.Dir(dir) {
		if path.Base(dir) == "build" && !goDirs[dir] {
			return true
		}
	}
	return false
}
