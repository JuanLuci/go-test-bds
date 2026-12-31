package env

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	bdsBinary   = "bedrock_server"
	bdsPlatform = "bin-linux"
	bdsLinkType = "serverBedrockLinux"
	// linkExecutables: Linux can delete a hard link to a running program.
	linkExecutables = true
)

// startTime returns when pid started, in clock ticks since boot, or an error
// when it is gone. A zombie counts as gone: it runs nothing and holds nothing.
func startTime(pid int) (uint64, error) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, err
	}
	// The command name is in parentheses and may itself contain spaces.
	fields := strings.Fields(string(raw[strings.LastIndexByte(string(raw), ')')+1:]))
	if len(fields) < 20 {
		return 0, errors.New("unexpected /proc stat format")
	}
	if fields[0] == "Z" || fields[0] == "X" {
		return 0, os.ErrProcessDone
	}
	return strconv.ParseUint(fields[19], 10, 64)
}

// detach starts the supervisor in its own session, so closing the caller's
// terminal does not reach it.
func detach(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// tieToParent makes the kernel kill cmd when the supervisor dies, however that
// happens. The signal follows the starting thread, see child.start.
func tieToParent(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}

// ownChildren is only needed on Windows.
func ownChildren() error { return nil }

func askToExit(p *os.Process) error { return p.Signal(syscall.SIGTERM) }

func lockFile(f *os.File) error {
	for {
		if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
