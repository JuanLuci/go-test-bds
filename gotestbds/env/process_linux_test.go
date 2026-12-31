package env

import (
	"bufio"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const leaderless = "GOTESTBDS_TEST_LEADERLESS"

// init plays the process of TestZombieWithThreadsIsNotGone. Only here is it sure
// to run on the main thread, which it ends while another one keeps a port open.
func init() {
	if os.Getenv(leaderless) == "" {
		return
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go func() {
		_, port, _ := net.SplitHostPort(l.Addr().String())
		_, _ = os.Stdout.WriteString(port + "\n")
		_, _ = os.Stdin.Read(make([]byte, 1)) // until the test ends it
		os.Exit(0)
	}()
	time.Sleep(200 * time.Millisecond)
	_, _, _ = syscall.RawSyscall(syscall.SYS_EXIT, 0, 0, 0)
}

// A killed process whose main thread went first looks like a zombie while its
// other threads still hold its ports.
func TestZombieWithThreadsIsNotGone(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), leaderless+"=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	id, err := identify(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	stat := "/proc/" + strconv.Itoa(id.PID) + "/stat"
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if raw, _ := os.ReadFile(stat); strings.Contains(string(raw), ") Z ") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the main thread did not end")
		}
	}
	if !portServed(port) || !id.alive() {
		t.Fatalf("port served: %v, alive: %v, want both", portServed(port), id.alive())
	}
	_ = stdin.Close()
	// Nobody has waited for it yet, so from here on it is a real zombie.
	if !id.waitGone(5 * time.Second) {
		t.Fatal("still alive after its last thread ended")
	}
	if portServed(port) {
		t.Fatal("gone, but its port is still served")
	}
}

// Linux holds a port for a minute after its last connection. A server that gets
// such a port starts, but nobody can join it.
func TestPortOfAClosedConnectionIsNotFree(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	client, err := net.Dial("tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	// The side that closes first is the one that keeps its port.
	_ = server.Close()
	_, _ = client.Read(make([]byte, 1))
	_ = client.Close()
	_ = l.Close()
	if port := l.Addr().(*net.TCPAddr).Port; portFree(port) {
		t.Errorf("port %d was used a moment ago and counts as free", port)
	}
}
