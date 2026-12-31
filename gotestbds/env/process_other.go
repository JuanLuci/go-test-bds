//go:build !linux && !windows

package env

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// Mojang ships the dedicated server for Linux and Windows only. This file keeps
// the rest of the module building elsewhere.
const (
	bdsBinary       = ""
	bdsPlatform     = ""
	bdsLinkType     = ""
	linkExecutables = false
)

var errUnsupported = errors.New("environments need Linux or Windows: there is no Bedrock Dedicated Server for this system")

func startTime(int) (uint64, error) { return 0, errUnsupported }
func detach(*exec.Cmd) error        { return errUnsupported }
func tieToParent(*exec.Cmd)         {}
func ownChildren() error            { return errUnsupported }
func askToExit(p *os.Process) error { return p.Kill() }
func lockFile(*os.File) error       { return errUnsupported }

func bindLikeBDS(string, string, syscall.RawConn) error { return nil }
