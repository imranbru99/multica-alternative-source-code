//go:build !unix

package hitch

import (
	"os"
	"os/exec"
)

func group(*exec.Cmd) {}
func sweep(*exec.Cmd) {}

func lock(*os.File) error { return nil }
