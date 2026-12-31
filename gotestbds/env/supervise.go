package env

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/smell-of-curry/go-test-bds/internal/leveldat"
)

var (
	serverStarted = regexp.MustCompile(`Server started`)
	// BDS does not always exit after this line, but nothing can reach it.
	portInUse = regexp.MustCompile(`(?i)port .*(in use|occupied)`)
)

// supervisor owns the processes of one environment. It runs detached from the
// command that created it and is the only thing holding the server's console.
type supervisor struct {
	dir string
	log *slog.Logger

	mu    sync.Mutex
	state *state
	bds   *child
	watch *lineWatch
	stdin io.WriteCloser

	// execMu keeps the answers of console commands apart.
	execMu sync.Mutex

	// stop ends the environment. Safe to call more than once.
	stop context.CancelFunc
}

// supervise runs the environment in dir until it is stopped or its server ends.
func supervise(dir string) error {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	s, err := readState(dir)
	if err != nil {
		return err
	}
	if err := ownChildren(); err != nil {
		return fmt.Errorf("take ownership of child processes: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	sv := &supervisor{dir: dir, log: log, state: s, stop: cancel}
	self, err := identify(os.Getpid())
	if err != nil {
		return err
	}
	console, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: sv.console(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(console) }()
	defer srv.Close()
	if err := sv.update(func(s *state) {
		s.Supervisor = self
		s.ConsoleAddress = "http://" + console.Addr().String()
	}); err != nil {
		return err
	}

	err = sv.run(ctx)
	if ctx.Err() != nil {
		// We were asked to stop, so whatever broke off is not a failure.
		err = nil
	}
	if err != nil {
		log.Error("environment ended", "error", err)
	}
	return errors.Join(err, sv.update(func(s *state) {
		s.Info.Status = StatusStopped
		if err != nil {
			s.Info.Error = err.Error()
		}
	}))
}

func (sv *supervisor) update(change func(*state)) error {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	change(sv.state)
	return writeState(sv.dir, sv.state)
}

func (sv *supervisor) run(ctx context.Context) error {
	info := sv.state.Info
	starting, cancel := context.WithTimeout(ctx, sv.state.StartTimeout)
	defer cancel()

	// The first boot only creates the world: experiments and packs have to be
	// in place before the server reads them.
	if err := sv.createWorld(starting); err != nil {
		return err
	}
	if err := leveldat.EnsureExperiments(filepath.Join(info.World, "level.dat")); err != nil {
		return fmt.Errorf("enable experiments: %w", err)
	}
	if err := installPacks(sv.state.Packs, filepath.Join(sv.dir, "packs"), info.World); err != nil {
		return fmt.Errorf("install packs: %w", err)
	}

	joined := regexp.MustCompile(`Player Spawned: ` + regexp.QuoteMeta(info.Bot) + `[ ,]`)
	bds, watch, err := sv.startBDS(info.Logs.BDS, joined)
	defer sv.stopBDS()
	if err != nil {
		return err
	}
	if err := watch.wait(starting, serverStarted, bds, "the server to start"); err != nil {
		return err
	}
	if err := waitOpen(starting, info.Ports.Server, bds); err != nil {
		return err
	}

	bot, err := sv.startBot()
	if bot != nil {
		defer bot.stop(func() error { return askToExit(bot.cmd.Process) }, 10*time.Second)
	}
	if err != nil {
		return err
	}
	// The server decides whether the bot is in, not the bot.
	if err := watch.waitAlso(starting, joined, bds, bot, "the bot to join"); err != nil {
		return err
	}
	viewer, err := sv.startViewer(starting, bds)
	var viewerDone chan struct{}
	if viewer != nil {
		viewerDone = viewer.done
		defer viewer.stop(func() error { return askToExit(viewer.cmd.Process) }, 10*time.Second)
	}
	if err != nil {
		return err
	}
	if err := sv.update(func(s *state) { s.Info.Status = StatusRunning }); err != nil {
		return err
	}
	sv.log.Info("environment running", "name", info.Name)

	// The server is still worth inspecting without its bot or viewer.
	lost := func(c *child) error {
		sv.log.Warn(c.name+" exited", "reason", exitReason(c))
		return sv.update(func(s *state) { s.Info.Error = c.name + " exited: " + exitReason(c) })
	}
	botDone := bot.done
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-bds.done:
			return fmt.Errorf("the server exited: %v", exitReason(bds))
		case <-botDone:
			botDone = nil
			if err := lost(bot); err != nil {
				return err
			}
		case <-viewerDone:
			viewerDone = nil
			// It ends with the bot, whose exit is then the one to report.
			if !bot.running() {
				continue
			}
			if err := lost(viewer); err != nil {
				return err
			}
		}
	}
}

func exitReason(c *child) string {
	if c.err != nil {
		return c.err.Error()
	}
	return "exit status 0"
}

func (sv *supervisor) createWorld(ctx context.Context) error {
	info := sv.state.Info
	bds, watch, err := sv.startBDS(info.Logs.Boot)
	defer sv.stopBDS()
	if err != nil {
		return err
	}
	if err := watch.wait(ctx, serverStarted, bds, "the first server boot"); err != nil {
		return err
	}
	// No pack is in the world yet, so here a closed port cannot be a pack's fault.
	return waitOpen(ctx, info.Ports.Server, bds)
}

// openPatience is how long a server that says it has started may take to open
// its port. BDS opens it before it says so.
const openPatience = 10 * time.Second

// waitOpen waits until the server's port takes connections. BDS also writes
// "Server started" when it could not open its port, and mentions no error.
func waitOpen(ctx context.Context, port int, bds *child) error {
	ctx, cancel := context.WithTimeout(ctx, openPatience)
	defer cancel()
	address := net.JoinHostPort(loopback, strconv.Itoa(port))
	dialer := net.Dialer{Timeout: time.Second}
	for {
		conn, err := dialer.DialContext(ctx, "tcp4", address)
		if err == nil {
			return conn.Close()
		}
		select {
		case <-bds.done:
			return fmt.Errorf("waiting for the server's port: the server exited: %s", exitReason(bds))
		case <-ctx.Done():
			return fmt.Errorf("the server started without opening its port %d, so no bot can join. "+
				"This is a fault of the environment, not of a pack: run env up again", port)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// startBDS starts the server and watches its output for the given patterns.
func (sv *supervisor) startBDS(logPath string, patterns ...*regexp.Regexp) (*child, *lineWatch, error) {
	file, err := os.Create(logPath)
	if err != nil {
		return nil, nil, err
	}
	dir := filepath.Join(sv.dir, "bds")
	watch := newLineWatch(file, append(patterns, serverStarted, portInUse)...)
	cmd := exec.Command(filepath.Join(dir, bdsBinary))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+dir)
	cmd.Stdout, cmd.Stderr = watch, watch
	// The pipe stays open for as long as the server runs: its console must not
	// reach the end of input.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = file.Close()
		return nil, nil, err
	}
	bds, err := startChild("the server", cmd)
	if err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("start the server: %w", err)
	}
	go func() {
		<-bds.done
		watch.flush()
		_ = file.Close()
	}()
	sv.mu.Lock()
	sv.bds, sv.watch, sv.stdin = bds, watch, stdin
	sv.mu.Unlock()
	return bds, watch, sv.update(func(s *state) { s.BDS = bds.id })
}

func (sv *supervisor) stopBDS() {
	sv.mu.Lock()
	bds, stdin := sv.bds, sv.stdin
	sv.bds, sv.stdin = nil, nil
	sv.mu.Unlock()
	if bds == nil {
		return
	}
	bds.stop(func() error {
		_, err := io.WriteString(stdin, "stop\n")
		return err
	}, 30*time.Second)
	_ = stdin.Close()
}

// botEnv drops GOTESTBDS_* settings that would point every environment's bot at
// the same viewer, recording or server. What is left cannot collide.
func botEnv() []string {
	keep := map[string]bool{
		"GOTESTBDS_CONTROL_TOKEN":              true,
		"GOTESTBDS_LOG_LEVEL":                  true,
		"GOTESTBDS_ITEM_INTERACTION_TRANSPORT": true,
		"GOTESTBDS_STACK_DIR":                  true,
	}
	var out []string
	for _, entry := range os.Environ() {
		if key, _, _ := strings.Cut(entry, "="); !strings.HasPrefix(key, "GOTESTBDS_") || keep[key] {
			out = append(out, entry)
		}
	}
	return out
}

func (sv *supervisor) startBot() (*child, error) {
	info := sv.state.Info
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	file, err := os.Create(info.Logs.Bot)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	args := []string{
		"--address", info.ServerAddress,
		"--name", info.Bot,
		"--bots", "1",
		"--control", "127.0.0.1:" + strconv.Itoa(info.Ports.Control),
	}
	if sv.state.Viewer != nil {
		args = append(args, viewerArgs(sv.state)...)
	}
	cmd := exec.Command(self, args...)
	// The runner writes its config.toml to the working directory.
	cmd.Dir = filepath.Join(sv.dir, "bot")
	cmd.Env = botEnv()
	cmd.Stdout, cmd.Stderr = file, file
	bot, err := startChild("the bot", cmd)
	if err != nil {
		return nil, fmt.Errorf("start the bot: %w", err)
	}
	return bot, sv.update(func(s *state) { s.BotProcess = bot.id })
}

// console is the supervisor's own API, used by `env exec` and `env down`.
func (sv *supervisor) console() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /command", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		result, err := sv.command(string(body))
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		_ = json.NewEncoder(w).Encode(result)
	})
	mux.HandleFunc("POST /stop", func(http.ResponseWriter, *http.Request) { sv.stop() })
	token := []byte(sv.state.ConsoleToken)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), token) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// lineWatch writes output through to a file, line by line, and notes which
// patterns appeared. Lines that only answer an end marker are left out.
type lineWatch struct {
	out io.Writer

	mu      sync.Mutex
	partial []byte
	// written is the length of the file.
	written int64
	seen    map[*regexp.Regexp]chan struct{}
	matched map[*regexp.Regexp]bool
	// markers receive the length of the file at the moment they appear.
	markers map[string]chan int64
}

func newLineWatch(out io.Writer, patterns ...*regexp.Regexp) *lineWatch {
	w := &lineWatch{
		out:     out,
		seen:    map[*regexp.Regexp]chan struct{}{},
		matched: map[*regexp.Regexp]bool{},
		markers: map[string]chan int64{},
	}
	for _, p := range patterns {
		w.seen[p] = make(chan struct{})
	}
	return w
}

func (w *lineWatch) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.partial = append(w.partial, p...)
	for {
		end := bytes.IndexByte(w.partial, '\n')
		if end < 0 {
			return len(p), nil
		}
		if err := w.line(w.partial[:end+1]); err != nil {
			return 0, err
		}
		w.partial = w.partial[end+1:]
	}
}

func (w *lineWatch) line(line []byte) error {
	if bytes.Contains(line, []byte(endMarker)) {
		for marker, answered := range w.markers {
			if bytes.Contains(line, []byte(marker)) {
				answered <- w.written
				delete(w.markers, marker)
			}
		}
		return nil
	}
	for pattern, seen := range w.seen {
		if !w.matched[pattern] && pattern.Match(line) {
			w.matched[pattern] = true
			close(seen)
		}
	}
	n, err := w.out.Write(line)
	w.written += int64(n)
	return err
}

// flush writes what the server left without a line break, such as the last
// words of a crash.
func (w *lineWatch) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.partial) > 0 {
		_ = w.line(w.partial)
		w.partial = nil
	}
}

// expect returns the current length of the file, and a channel that receives it
// again once marker appears in the output.
func (w *lineWatch) expect(marker string) (int64, <-chan int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	answered := make(chan int64, 1)
	w.markers[marker] = answered
	return w.written, answered
}

func (w *lineWatch) forget(marker string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.markers, marker)
}

func (w *lineWatch) wait(ctx context.Context, pattern *regexp.Regexp, bds *child, what string) error {
	return w.waitAlso(ctx, pattern, bds, nil, what)
}

// waitAlso waits for a pattern and fails early when the server, or the other
// child if there is one, ends first.
func (w *lineWatch) waitAlso(ctx context.Context, pattern *regexp.Regexp, bds, other *child, what string) error {
	var otherDone <-chan struct{}
	if other != nil {
		otherDone = other.done
	}
	select {
	case <-w.seen[pattern]:
		return nil
	case <-w.seen[portInUse]:
		return fmt.Errorf("waiting for %s: a server port was taken by another program", what)
	case <-bds.done:
		return fmt.Errorf("waiting for %s: the server exited: %s", what, exitReason(bds))
	case <-otherDone:
		return fmt.Errorf("waiting for %s: %s exited: %s", what, other.name, exitReason(other))
	case <-ctx.Done():
		return fmt.Errorf("waiting for %s: %w", what, ctx.Err())
	}
}
