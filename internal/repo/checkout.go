package repo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const cloneTimeout = 15 * time.Minute

// Checkout is a source available on disk. Files are read through an os.Root,
// so symlinks in an untrusted repo cannot lead outside of it.
type Checkout struct {
	Source
	Dir    string
	Commit string // HEAD, empty if there is none
	root   *os.Root
}

func (c *Checkout) Close() error { return c.root.Close() }

// ReadFile reads a file by its repo-relative path.
func (c *Checkout) ReadFile(path string) ([]byte, error) { return c.root.ReadFile(path) }

// Open makes the source available: local directories are used in place, URLs
// are shallowly cloned below dataDir, replacing an earlier clone.
func Open(ctx context.Context, src Source, dataDir string) (*Checkout, error) {
	c := &Checkout{Source: src, Dir: src.Location}
	if !src.Local {
		c.Dir = cloneDir(dataDir, src.ID)
		if err := clone(ctx, src.Location, c.Dir); err != nil {
			return nil, err
		}
	}
	// Fails for a plain directory or a repo without commits; both are fine.
	if out, err := git(ctx, c.Dir, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		c.Commit = strings.TrimSpace(string(out))
	}
	root, err := os.OpenRoot(c.Dir)
	if err != nil {
		return nil, err
	}
	c.root = root
	return c, nil
}

// RemoveClone deletes the cached clone of a repo, if there is one.
func RemoveClone(dataDir, id string) error {
	if !ValidID(id) {
		return errors.New("invalid repo id")
	}
	return os.RemoveAll(cloneDir(dataDir, id))
}

func cloneDir(dataDir, id string) string { return filepath.Join(dataDir, "repos", id) }

// clone clones into a temporary sibling first, so a failure keeps the old clone.
func clone(ctx context.Context, url, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, cloneTimeout)
	defer cancel()
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".clone-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if _, err := git(ctx, parent, "clone", "--quiet", "--depth=1", "--single-branch", "--no-tags", "--", url, tmp); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(tmp, dir)
}

func git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	// fsmonitor is a command from the repo's own config; do not run it.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ALLOW_PROTOCOL=https:ssh:git", // also covers redirects
		"GIT_LFS_SKIP_SMUDGE=1",
	)
	cmd.WaitDelay = 5 * time.Second // helpers may keep the pipes open after a kill
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
