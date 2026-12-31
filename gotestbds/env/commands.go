package env

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// UpOptions describes a new environment.
type UpOptions struct {
	// Name identifies the environment in the other commands.
	Name string
	// Packs are folders or .mcpack, .mcaddon and .zip files to enable.
	Packs []string
	// Properties are extra server.properties entries.
	Properties []Property
	// BDSVersion is a version number or "latest". Empty means DefaultBDSVersion.
	BDSVersion string
	// BDSDir uses an already unpacked server instead of downloading one.
	BDSDir string
	// Bot is the bot's display name.
	Bot string
	// Timeout covers the two server boots and the bot's join, not the download.
	Timeout time.Duration
}

// Up creates an environment and returns once the server has seen its bot join.
// When it fails nothing is left behind.
func (m *Manager) Up(ctx context.Context, o UpOptions) (info Info, err error) {
	if bdsBinary == "" {
		return Info{}, ownChildren()
	}
	if err := errors.Join(checkName(o.Name), checkProperties(o.Properties)); err != nil {
		return Info{}, err
	}
	if o.Bot == "" {
		return Info{}, errors.New("the bot needs a name")
	}
	s, err := m.claim(ctx, o)
	if err != nil {
		return Info{}, err
	}
	dir := s.Info.Dir
	defer func() {
		if err != nil {
			// The logs go with the folder, so quote what matters from them.
			err = fmt.Errorf("%w%s", err, logTail(s.Info.Logs))
			err = errors.Join(err, m.remove(dir, false))
		}
	}()
	if err := m.prepare(ctx, s, o); err != nil {
		return Info{}, err
	}
	supervisor, err := startSupervisor(s)
	if err != nil {
		return Info{}, err
	}
	return waitRunning(ctx, dir, supervisor)
}

// claim reserves the name and the ports. Both happen under one lock so that
// agents starting at the same moment cannot end up with the same port.
func (m *Manager) claim(ctx context.Context, o UpOptions) (*state, error) {
	var s *state
	err := withLock(ctx, filepath.Join(m.Root, "envs.lock"), func() error {
		dir := m.envDir(o.Name)
		if _, err := os.Lstat(dir); err == nil {
			return fmt.Errorf("environment %q already exists: remove it with env down --name %s", o.Name, o.Name)
		}
		known, err := m.List()
		if err != nil {
			return err
		}
		reserved := map[int]bool{}
		for _, other := range known {
			reserved[other.Ports.Server] = true
			reserved[other.Ports.ServerV6] = true
			reserved[other.Ports.Control] = true
		}
		ports, err := pickPorts(reserved)
		if err != nil {
			return err
		}
		creator, err := identify(os.Getpid())
		if err != nil {
			return err
		}
		logs := filepath.Join(dir, "logs")
		s = &state{
			Creator:      creator,
			ConsoleToken: newToken(),
			StartTimeout: o.Timeout,
			Info: Info{
				Name:           o.Name,
				Status:         StatusStarting,
				Dir:            dir,
				World:          filepath.Join(dir, "bds", "worlds", levelName),
				CreatedAt:      time.Now().UTC().Truncate(time.Second),
				Ports:          ports,
				ServerAddress:  "http://" + net.JoinHostPort(serverHost(), strconv.Itoa(ports.Server)),
				ControlAddress: "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(ports.Control)),
				Bot:            o.Bot,
				Logs: Logs{
					BDS:        filepath.Join(logs, "bds.log"),
					Boot:       filepath.Join(logs, "bds-boot.log"),
					Bot:        filepath.Join(logs, "bot.log"),
					Supervisor: filepath.Join(logs, "supervisor.log"),
				},
			},
		}
		for _, sub := range []string{logs, filepath.Join(dir, "bot")} {
			if err := os.MkdirAll(sub, 0o755); err != nil {
				return err
			}
		}
		return writeState(dir, s)
	})
	return s, err
}

// serverHost is the address the bot dials. On Windows the bot cannot join a
// local BDS through 127.0.0.1 yet (#5), while the machine's own address works.
func serverHost() string {
	if runtime.GOOS == "windows" {
		// Connecting a UDP socket sends nothing; it only selects the route.
		if conn, err := net.Dial("udp4", "192.0.2.1:9"); err == nil {
			defer conn.Close()
			if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
				return addr.IP.String()
			}
		}
	}
	return "127.0.0.1"
}

// prepare fills the environment's folder: server, settings and packs.
func (m *Manager) prepare(ctx context.Context, s *state, o UpOptions) error {
	dir := s.Info.Dir
	var err error
	// Packs first: a wrong path should fail before a long download.
	if s.Packs, err = stagePacks(o.Packs, filepath.Join(dir, "packs")); err != nil {
		return err
	}
	source, version, link := o.BDSDir, "custom", false
	if source == "" {
		if o.BDSVersion == "" {
			o.BDSVersion = DefaultBDSVersion
		}
		if source, version, err = m.ensureBDS(ctx, o.BDSVersion); err != nil {
			return err
		}
		link = true
	}
	s.Info.BDSVersion = version
	bds := filepath.Join(dir, "bds")
	if err := cloneBDS(source, bds, link); err != nil {
		return fmt.Errorf("copy the server: %w", err)
	}
	props := append(defaultProperties(), o.Properties...)
	props = append(props, ownProperties(s.Info.Ports)...)
	if err := setProperties(filepath.Join(bds, "server.properties"), props); err != nil {
		return err
	}
	return errors.Join(ctx.Err(), writeState(dir, s))
}

func startSupervisor(s *state) (process, error) {
	self, err := os.Executable()
	if err != nil {
		return process{}, err
	}
	log, err := os.Create(s.Info.Logs.Supervisor)
	if err != nil {
		return process{}, err
	}
	defer log.Close()
	cmd := exec.Command(self, "env", superviseCommand, s.Info.Dir)
	cmd.Dir = s.Info.Dir
	cmd.Stdout, cmd.Stderr = log, log
	if err := detach(cmd); err != nil {
		return process{}, fmt.Errorf("start the supervisor: %w", err)
	}
	id, err := identify(cmd.Process.Pid)
	// Reap it if it ends while this command still runs.
	go func() { _ = cmd.Wait() }()
	return id, err
}

func waitRunning(ctx context.Context, dir string, supervisor process) (Info, error) {
	for {
		// Look at the process before the file: a supervisor writes its verdict
		// and then exits, never the other way round.
		alive := supervisor.alive()
		s, err := readState(dir)
		if err != nil {
			return Info{}, err
		}
		switch {
		case s.Info.Status == StatusRunning:
			return s.live(), nil
		case s.Info.Status == StatusStopped && s.Info.Error != "":
			return Info{}, errors.New(s.Info.Error)
		case s.Info.Status == StatusStopped:
			return Info{}, errors.New("the environment was stopped while it was starting")
		case !alive:
			return Info{}, errors.New("the supervisor died")
		}
		select {
		case <-ctx.Done():
			return Info{}, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// logTail quotes the end of each log that has content.
func logTail(logs Logs) string {
	const keep = 2000
	var out strings.Builder
	for _, path := range []string{logs.Boot, logs.BDS, logs.Bot, logs.Supervisor} {
		raw, err := os.ReadFile(path)
		if err != nil || len(raw) == 0 {
			continue
		}
		if len(raw) > keep {
			raw = raw[len(raw)-keep:]
		}
		fmt.Fprintf(&out, "\n--- %s ---\n%s", filepath.Base(path), strings.TrimSpace(string(raw)))
	}
	return out.String()
}

// Down stops what the environment started and removes its folder. With keep the
// folder stays, and with it the name, until the next Down.
func (m *Manager) Down(ctx context.Context, name string, keep bool) error {
	if err := checkName(name); err != nil {
		return err
	}
	dir := m.envDir(name)
	if _, err := os.Lstat(dir); err != nil {
		return fmt.Errorf("no environment named %q", name)
	}
	s, err := readState(dir)
	if errors.Is(err, errNoState) {
		// Either another command is claiming the name right now, or it died
		// doing so. Holding the lock rules out the first.
		return withLock(ctx, filepath.Join(m.Root, "envs.lock"), func() error {
			if _, err := readState(dir); err == nil {
				return fmt.Errorf("environment %q is still being prepared", name)
			}
			return os.RemoveAll(dir)
		})
	}
	if err != nil {
		return err
	}
	if s.Supervisor.PID == 0 && s.Creator.alive() {
		return fmt.Errorf("environment %q is still being prepared by process %d", name, s.Creator.PID)
	}
	return m.remove(dir, keep)
}

// remove ends every process recorded for the environment, and only those.
func (m *Manager) remove(dir string, keep bool) error {
	s, err := readState(dir)
	if errors.Is(err, errNoState) {
		return nil // another down was faster
	}
	if err != nil {
		return err
	}
	if s.Supervisor.alive() {
		// The supervisor shuts the server down cleanly. It gives the bot 10
		// and the server 30 seconds before it resorts to killing them.
		if s.call(context.Background(), "/stop", "") == nil {
			s.Supervisor.waitGone(50 * time.Second)
		}
	}
	// Whatever is left lost its supervisor or did not listen to it.
	if s, err = readState(dir); err != nil {
		return err
	}
	var errs []error
	for _, p := range []process{s.Supervisor, s.BotProcess, s.BDS} {
		if err := p.kill(); err != nil {
			errs = append(errs, fmt.Errorf("stop process %d: %w", p.PID, err))
		} else if !p.waitGone(10 * time.Second) {
			errs = append(errs, fmt.Errorf("process %d is still running", p.PID))
		}
	}
	if err := errors.Join(errs...); err != nil || keep {
		return err
	}
	return retryBriefly(func() error { return os.RemoveAll(dir) })
}

// Exec types one line into the server's console. The answer appears in the BDS
// log, which is the only place the server writes it to.
func (m *Manager) Exec(ctx context.Context, name, command string) error {
	if err := errors.Join(checkName(name), checkCommand(command)); err != nil {
		return err
	}
	s, err := readState(m.envDir(name))
	if errors.Is(err, errNoState) {
		return fmt.Errorf("no environment named %q", name)
	}
	if err != nil {
		return err
	}
	if !s.Supervisor.alive() {
		return fmt.Errorf("environment %q is not running", name)
	}
	return s.call(ctx, "/command", command)
}

func (s *state) call(ctx context.Context, path, body string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.ConsoleAddress+path, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", s.ConsoleToken)
	// A proxy from the environment has no business with a loopback address.
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(res.Body, 1<<12))
		return errors.New(strings.TrimSpace(string(message)))
	}
	return nil
}
