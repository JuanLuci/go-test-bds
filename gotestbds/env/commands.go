package env

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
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
	// Viewer also starts a viewer, so that the bot can take screenshots.
	Viewer bool
	// ViewerDir is the built viewer/ folder of this repository. Empty means
	// DefaultViewerDir.
	ViewerDir string
	// Timeout covers the two server boots, the bot's join and the viewer's
	// start, not the downloads.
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
	var setup *viewerSetup
	if o.Viewer {
		if setup, err = findViewer(o.ViewerDir); err != nil {
			return Info{}, err
		}
	}
	s, err := m.claim(ctx, o)
	if err != nil {
		return Info{}, err
	}
	s.Viewer = setup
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
			reserved[other.Ports.Viewer] = true
		}
		ports, err := pickPorts(reserved, o.Viewer)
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
				ServerAddress:  "http://" + net.JoinHostPort(loopback, strconv.Itoa(ports.Server)),
				ControlAddress: "http://" + net.JoinHostPort(loopback, strconv.Itoa(ports.Control)),
				Bot:            o.Bot,
				Logs: Logs{
					BDS:        filepath.Join(logs, "bds.log"),
					Boot:       filepath.Join(logs, "bds-boot.log"),
					Bot:        filepath.Join(logs, "bot.log"),
					Supervisor: filepath.Join(logs, "supervisor.log"),
				},
			},
		}
		if o.Viewer {
			s.Info.ViewerAddress = viewerBase(ports) + "/?bot=" + url.QueryEscape(o.Bot)
			s.Info.Artifacts = filepath.Join(dir, "artifacts")
			s.Info.Logs.Viewer = filepath.Join(logs, "viewer.log")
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

// prepare fills the environment's folder: server, settings and packs.
func (m *Manager) prepare(ctx context.Context, s *state, o UpOptions) error {
	dir := s.Info.Dir
	var err error
	// Packs first: a wrong path should fail before a long download.
	if s.Packs, err = stagePacks(o.Packs, filepath.Join(dir, "packs")); err != nil {
		return err
	}
	if s.Viewer != nil {
		if err := m.ensureTextures(ctx, s.Viewer); err != nil {
			return err
		}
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
			info := s.live()
			info.BotStatus = s.botStatus(info)
			if info.BotStatus != BotConnecting {
				return info, nil
			}
			// The server saw the bot a moment before it takes instructions.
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
	for _, path := range []string{logs.Boot, logs.BDS, logs.Bot, logs.Viewer, logs.Supervisor} {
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
		// The supervisor shuts the server down cleanly. It gives the
		// viewer and the bot 10 seconds each, and the server 30, before it
		// resorts to killing them.
		if _, err := s.call(context.Background(), "/stop", ""); err == nil {
			s.Supervisor.waitGone(60 * time.Second)
		}
	}
	// Whatever is left lost its supervisor or did not listen to it.
	if s, err = readState(dir); err != nil {
		return err
	}
	var errs []error
	for _, p := range []process{s.Supervisor, s.Browser, s.BotProcess, s.BDS} {
		if err := p.kill(); err != nil {
			errs = append(errs, fmt.Errorf("stop process %d: %w", p.PID, err))
		} else if !p.waitGone(10 * time.Second) {
			errs = append(errs, fmt.Errorf("process %d is still running", p.PID))
		}
	}
	if err := errors.Join(errs...); err != nil || keep {
		return err
	}
	// Windows can hold on to a program's files for seconds after it ended, for
	// instance while a virus scanner reads them.
	return retryFor(10*time.Second, func() error { return os.RemoveAll(dir) })
}

// call asks the supervisor for something and returns its answer.
func (s *state) call(ctx context.Context, path, body string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout+5*time.Second)
	defer cancel()
	status, answer, err := post(ctx, s.ConsoleAddress+path, s.ConsoleToken, body)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, errors.New(strings.TrimSpace(string(answer)))
	}
	return answer, nil
}
