//go:build !windows

package localcheck

import "os/exec"

func hideWindow(cmd *exec.Cmd) {}
