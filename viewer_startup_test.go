package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// runMainEnv makes the test binary behave as the bot itself.
const runMainEnv = "GOTESTBDS_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// startupLimit is far below any real baseline download and far above what the
// bot needs to reach its first packet.
const startupLimit = 20 * time.Second

// The baseline used to be fetched before anything else ran: until it arrived the
// log stayed empty, the control API was closed and the server saw no bot.
func TestViewerAssetsDoNotHoldUpStartup(t *testing.T) {
	for _, tc := range []struct {
		name string
		// download answers the bot's attempt to reach the asset host.
		download func(net.Conn)
		wantLog  string
	}{
		{"download hangs", func(net.Conn) {}, "downloading the vanilla baseline"},
		{"download fails", func(c net.Conn) { _ = c.Close() }, "viewer assets unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxy := listenTCP(t, tc.download)
			server, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()

			log := &syncBuffer{}
			cmd := exec.Command(os.Args[0],
				"--address", server.LocalAddr().String(),
				"--control", "127.0.0.1:0",
				"--viewer", "--viewer-address", "127.0.0.1:0")
			cmd.Dir = t.TempDir() // config.toml, artefacts and cache land here
			cmd.Env = append(os.Environ(), runMainEnv+"=1", "GOTESTBDS_CONTROL_TOKEN=",
				"HTTPS_PROXY=http://"+proxy, "https_proxy=http://"+proxy, "NO_PROXY=", "no_proxy=")
			cmd.Stdout, cmd.Stderr = log, log
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				if t.Failed() {
					t.Logf("bot log:\n%s", log)
				}
			}()
			deadline := time.Now().Add(startupLimit)

			_ = server.SetReadDeadline(deadline)
			if _, _, err := server.ReadFrom(make([]byte, 2048)); err != nil {
				t.Errorf("the bot never dialed the server: %v", err)
			}

			control := regexp.MustCompile(`msg="control listening".* address=(\S+)`)
			var addr string
			for addr == "" && time.Now().Before(deadline) {
				if m := control.FindStringSubmatch(log.String()); m != nil {
					addr = m[1]
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if addr == "" {
				t.Error("the control API never opened")
			} else if resp, err := http.Get("http://" + addr + "/bots"); err != nil {
				t.Errorf("control API: %v", err)
			} else {
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Errorf("GET /bots: status %d", resp.StatusCode)
				}
			}

			for !strings.Contains(log.String(), tc.wantLog) {
				if time.Now().After(deadline) {
					t.Errorf("the log never says %q", tc.wantLog)
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

// listenTCP accepts connections for the length of the test and passes each to
// serve. Connections that serve leaves open stay open.
func listenTCP(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		var held []net.Conn
		defer func() {
			for _, c := range held {
				_ = c.Close()
			}
		}()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			held = append(held, c)
			serve(c)
		}
	}()
	return ln.Addr().String()
}

// syncBuffer collects a running process's output while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
