//go:build !unix

package userhooks

import "os/exec"

func detach(*exec.Cmd) {}
