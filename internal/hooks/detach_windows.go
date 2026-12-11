//go:build windows

package hooks

import (
	"os/exec"
	"syscall"
)

const createNewProcessGroup = 0x00000200

func SpawnDetached(bin string, args []string) error {
	if Disabled() {
		return nil
	}
	cmd := exec.Command(bin, args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNewProcessGroup,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}
