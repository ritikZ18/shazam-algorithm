//go:build !unix

package ytdlp

import "os/exec"

// Windows has no process groups in the POSIX sense, and the job-object machinery
// that would give the same guarantee is a larger dependency than this package
// wants. The WaitDelay backstop in ytdlp.go covers the same failure — a child
// that exits without closing its pipes — on every platform; this only loses the
// immediate kill of a grandchild.
//
// Acceptable because the engine's deployment target is Linux in a container. If
// that changes, this is the file that needs the job object.

func isolateProcessGroup(*exec.Cmd) {}

func killProcessGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
