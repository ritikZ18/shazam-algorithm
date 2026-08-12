//go:build unix

package ytdlp

import (
	"os/exec"
	"syscall"
)

// Killing yt-dlp is not enough, and this is not a theoretical concern.
//
// yt-dlp spawns ffmpeg to transcode, so the process tree is at least two deep for
// every download this package performs. exec.CommandContext signals only the
// direct child, which leaves ffmpeg running — and because it inherited the stdout
// pipe, the read side never sees EOF. Wait then blocks until ffmpeg finishes on
// its own, which is exactly the case the timeout existed to prevent: the deadline
// fires, the caller is told nothing, and the concurrency slot stays occupied for
// the full length of the transcode.
//
// Putting the child in its own process group makes the whole tree addressable, so
// cancelling reaches the grandchildren too.

func isolateProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// killProcessGroup signals the child and everything it started.
func killProcessGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	// A negative PID addresses the process group. Falling back to the single
	// process if that fails: Setpgid could have been refused, and killing one
	// thing beats killing nothing.
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}
