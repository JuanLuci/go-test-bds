package env

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

// process identifies one process for good: ids are reused, but not together
// with the start time.
type process struct {
	PID     int    `json:"pid"`
	Started uint64 `json:"started"`
}

// identify records a process that is known to be running.
func identify(pid int) (process, error) {
	started, err := startTime(pid)
	if err != nil {
		return process{}, fmt.Errorf("identify process %d: %w", pid, err)
	}
	return process{PID: pid, Started: started}, nil
}

func (p process) alive() bool {
	if p.PID == 0 {
		return false
	}
	started, err := startTime(p.PID)
	return err == nil && started == p.Started
}

// kill ends the process if it is still the one that was recorded.
func (p process) kill() error {
	if !p.alive() {
		return nil
	}
	handle, err := os.FindProcess(p.PID)
	if err != nil {
		return err
	}
	// Windows refuses to kill a process that is already ending.
	if err := handle.Kill(); err != nil && !p.waitGone(5*time.Second) {
		return err
	}
	return nil
}

// waitGone waits until the process has ended.
func (p process) waitGone(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for p.alive() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true
}

// child is a process the supervisor started and will not outlive.
type child struct {
	name string // for messages, such as "the server"
	cmd  *exec.Cmd
	id   process
	done chan struct{}
	err  error // valid once done is closed
}

func startChild(name string, cmd *exec.Cmd) (*child, error) {
	c := &child{name: name, cmd: cmd, done: make(chan struct{})}
	tieToParent(cmd)
	// A grandchild holding the output open must not block Wait for ever.
	cmd.WaitDelay = 5 * time.Second
	started := make(chan error, 1)
	go func() {
		// Linux ties a parent-death signal to the thread that started the
		// child, so that thread has to live as long as the child does.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := cmd.Start()
		if err == nil {
			// Nobody has reaped it yet, so the id is certainly still its own.
			if c.id, err = identify(cmd.Process.Pid); err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}
		started <- err
		if err != nil {
			return
		}
		c.err = cmd.Wait()
		close(c.done)
	}()
	if err := <-started; err != nil {
		return nil, err
	}
	return c, nil
}

func (c *child) running() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// stop asks the child to exit and kills it when it does not.
func (c *child) stop(ask func() error, patience time.Duration) {
	if !c.running() {
		return
	}
	if ask() == nil {
		select {
		case <-c.done:
			return
		case <-time.After(patience):
		}
	}
	_ = c.cmd.Process.Kill()
	<-c.done
}

// withLock runs fn while holding an exclusive lock on path. The system drops
// the lock when the holder dies, so a crash cannot leave it stuck.
func withLock(ctx context.Context, path string, fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	locked := make(chan error, 1)
	go func() { locked <- lockFile(f) }()
	select {
	case err := <-locked:
		defer f.Close()
		if err != nil {
			return fmt.Errorf("lock %s: %w", path, err)
		}
		return fn()
	case <-ctx.Done():
		go func() {
			<-locked
			_ = f.Close()
		}()
		return fmt.Errorf("waiting for lock %s: %w", path, ctx.Err())
	}
}
