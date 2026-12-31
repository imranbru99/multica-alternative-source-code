//go:build unix

package hitch

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// group puts a command into a group of its own, so that everything it has started ends with it.
func group(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
}

// sweep ends what a command has left behind.
func sweep(c *exec.Cmd) { _ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }

func lock(f *os.File) error {
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("another hitch already uses this state folder")
	}
	return nil
}
