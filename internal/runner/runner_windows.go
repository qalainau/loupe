//go:build windows

package runner

import (
	"os/exec"
	"strconv"
	"syscall"
)

const createNewProcessGroup = 0x00000200

func newCommand(command string) *exec.Cmd {
	cmd := exec.Command("cmd")
	// Pass the command line through untouched; Go's argument quoting would mangle cmd.exe quoting.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine:       `cmd /C "` + command + `"`,
		CreationFlags: createNewProcessGroup,
	}
	return cmd
}

func killTree(cmd *exec.Cmd) {
	pid := strconv.Itoa(cmd.Process.Pid)
	if err := exec.Command("taskkill", "/T", "/F", "/PID", pid).Run(); err != nil {
		_ = cmd.Process.Kill()
	}
}
