package env

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	bdsBinary   = "bedrock_server.exe"
	bdsPlatform = "bin-win"
	bdsLinkType = "serverBedrockWindows"
	// linkExecutables: Windows refuses to delete any hard link to a program
	// that is running, so one environment could not be removed while another
	// is up.
	linkExecutables = false
)

// startTime returns when pid was created, or an error when it is gone.
func startTime(pid int) (uint64, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	// The id stays valid while anyone holds a handle to the ended process.
	if event, err := windows.WaitForSingleObject(h, 0); err != nil || event == windows.WAIT_OBJECT_0 {
		return 0, os.ErrProcessDone
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), nil
}

// detach starts the supervisor with a hidden console of its own. Without one,
// each console program it starts would open a window.
func detach(cmd *exec.Cmd) error {
	const flags = windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP
	// A terminal or CI runner may kill its whole job when the command returns.
	// Leaving the job needs its permission, so fall back to staying in it.
	retry := *cmd
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags | windows.CREATE_BREAKAWAY_FROM_JOB}
	if cmd.Start() == nil {
		return nil
	}
	*cmd = retry
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags}
	return cmd.Start()
}

func tieToParent(*exec.Cmd) {}

// ownChildren puts this process in a job that Windows kills as a whole once the
// process ends, however that happens. Children join the job by themselves. The
// handle is left open on purpose: closing it is what ends the job.
func ownChildren() error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return err
	}
	return windows.AssignProcessToJobObject(job, windows.CurrentProcess())
}

// askToExit has no gentle form for a process without a window.
func askToExit(p *os.Process) error { return p.Kill() }

func lockFile(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
}

// bindLikeBDS has nothing to change: Go leaves the options of a listener alone here.
func bindLikeBDS(string, string, syscall.RawConn) error { return nil }
