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
// when it is gone. A zombie counts as gone once its last thread has ended: until
// then the process still holds its files and ports, whatever its state says.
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
	if threads := fields[17]; fields[0] == "X" || fields[0] == "Z" && (threads == "0" || threads == "1") {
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

// bindLikeBDS makes a listener as strict as the one of BDS. For a minute after a
// connection has closed, Linux gives its port only to a program that sets
// SO_REUSEADDR. Go does, BDS does not, and then runs without its port.
func bindLikeBDS(_, _ string, c syscall.RawConn) error {
	var failed error
	err := c.Control(func(fd uintptr) {
		failed = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 0)
	})
	return errors.Join(err, failed)
}

func lockFile(f *os.File) error {
	for {
		if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
