//go:build !unix

package ask

import "os/exec"

func ownProcessGroup(*exec.Cmd) {}
