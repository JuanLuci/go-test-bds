// Package env gives each caller its own Bedrock Dedicated Server, world and
// bot, so several agents can test add-ons on one machine without sharing
// ports, logs or a world.
//
// An environment is a folder below the root (see DefaultRoot) plus a detached
// supervisor process that owns the server's console and the bot. The commands
// in this package only ever talk to that supervisor or read its state file, so
// they can be run from unrelated processes.
package env

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// Status is the lifecycle stage of an environment.
type Status string

const (
	// StatusStarting covers everything before the bot has joined.
	StatusStarting Status = "starting"
	// StatusRunning means the server is up and saw the bot join.
	StatusRunning Status = "running"
	// StatusStopped means nothing is running any more, only the folder is left.
	StatusStopped Status = "stopped"
)

// BotStatus tells whether the bot can take instructions.
type BotStatus string

const (
	// BotOnline means the bot is in the world.
	BotOnline BotStatus = "online"
	// BotConnecting means the bot is joining, for the first time or again.
	BotConnecting BotStatus = "connecting"
	// BotLost means the bot is gone and does not come back.
	BotLost BotStatus = "lost"
)

// levelName is the world folder name inside every environment.
const levelName = "world"

// Ports are the ports reserved for one environment.
type Ports struct {
	Server   int `json:"server"`
	ServerV6 int `json:"serverV6"`
	Control  int `json:"control"`
	Viewer   int `json:"viewer,omitempty"`
}

// Logs are the absolute paths of an environment's log files.
type Logs struct {
	// BDS is the server's console output, including script errors.
	BDS string `json:"bds"`
	// Boot is the console output of the short first boot that creates the world.
	Boot       string `json:"boot"`
	Bot        string `json:"bot"`
	Supervisor string `json:"supervisor"`
	// Viewer is the output of the browser that takes the screenshots.
	Viewer string `json:"viewer,omitempty"`
}

// Info is what the commands print about an environment.
type Info struct {
	Name       string    `json:"name"`
	Status     Status    `json:"status"`
	Error      string    `json:"error,omitempty"`
	BDSVersion string    `json:"bdsVersion"`
	Dir        string    `json:"dir"`
	World      string    `json:"world"`
	CreatedAt  time.Time `json:"createdAt"`
	Ports      Ports     `json:"ports"`
	// ServerAddress is the address the bot dialled.
	ServerAddress string `json:"serverAddress"`
	// ControlAddress is the base URL of the bot's instruction API.
	ControlAddress string `json:"controlAddress"`
	// ViewerAddress is a page that shows what the bot sees, and Artifacts the
	// folder its screenshots go to. Both are empty without a viewer.
	ViewerAddress string `json:"viewerAddress,omitempty"`
	Artifacts     string `json:"artifacts,omitempty"`
	Bot           string `json:"bot"`
	// BotStatus tells whether the bot takes instructions, BotRunning only
	// whether its process is there.
	BotStatus  BotStatus `json:"botStatus"`
	BotRunning bool      `json:"botRunning"`
	Logs       Logs      `json:"logs"`
	PIDs       PIDs      `json:"pids"`
}

// PIDs are the processes that belong to an environment. Zero means not running.
type PIDs struct {
	Supervisor int `json:"supervisor"`
	BDS        int `json:"bds"`
	Bot        int `json:"bot"`
	Viewer     int `json:"viewer,omitempty"`
}

// state is the content of state.json. `up` writes it once to claim the name and
// the ports; from then on the supervisor is the only writer.
type state struct {
	Info Info `json:"info"`

	// Processes are matched by start time as well as id, because an id is
	// reused after its process ends and `down` must never stop a stranger.
	Creator    process `json:"creator"`
	Supervisor process `json:"supervisor"`
	BDS        process `json:"bds"`
	BotProcess process `json:"bot"`
	// Browser renders the bot's view and takes the screenshots.
	Browser process `json:"browser"`

	// ConsoleAddress and ConsoleToken reach the supervisor.
	ConsoleAddress string `json:"consoleAddress"`
	ConsoleToken   string `json:"consoleToken"`

	Packs        []installedPack `json:"packs"`
	Viewer       *viewerSetup    `json:"viewer,omitempty"`
	StartTimeout time.Duration   `json:"startTimeout"`
}

// Manager runs commands against the environments below one root folder.
type Manager struct {
	Root string
}

// DefaultRoot returns $GOTESTBDS_ENV_ROOT, or a folder in the user's cache.
func DefaultRoot() (string, error) {
	if root := os.Getenv("GOTESTBDS_ENV_ROOT"); root != "" {
		return root, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "gotestbds"), nil
}

// NewManager returns a manager for root. An empty root means DefaultRoot.
func NewManager(root string) (*Manager, error) {
	if root == "" {
		var err error
		if root, err = DefaultRoot(); err != nil {
			return nil, err
		}
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	return &Manager{Root: root}, nil
}

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

func checkName(name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("invalid environment name %q: use 1-32 letters, digits, - or _", name)
	}
	return nil
}

func (m *Manager) envsDir() string           { return filepath.Join(m.Root, "envs") }
func (m *Manager) envDir(name string) string { return filepath.Join(m.envsDir(), name) }

func statePath(dir string) string { return filepath.Join(dir, "state.json") }

// errNoState marks a folder whose creator died before writing its state.
var errNoState = errors.New("environment has no state")

func readState(dir string) (*state, error) {
	var raw []byte
	err := retryBriefly(func() (err error) {
		raw, err = os.ReadFile(statePath(dir))
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errNoState
	}
	if err != nil {
		return nil, err
	}
	s := &state{}
	if err := json.Unmarshal(raw, s); err != nil {
		return nil, fmt.Errorf("parse %s: %w", statePath(dir), err)
	}
	return s, nil
}

// writeState replaces state.json in one step so readers never see half a file.
func writeState(dir string, s *state) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := statePath(dir) + ".tmp"
	// The file holds the console token, so only its owner may read it.
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return retryBriefly(func() error { return os.Rename(tmp, statePath(dir)) })
}

// retryBriefly retries file operations that Windows refuses while another
// process has the file open. A missing file is a final answer.
func retryBriefly(op func() error) error { return retryFor(time.Second, op) }

func retryFor(patience time.Duration, op func() error) error {
	deadline := time.Now().Add(patience)
	for {
		err := op()
		if err == nil || errors.Is(err, fs.ErrNotExist) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// live returns the environment's info as it is now rather than as last written:
// a supervisor that was killed could not update its own state.
func (s *state) live() Info {
	info := s.Info
	info.PIDs = PIDs{}
	if s.Supervisor.alive() {
		info.PIDs.Supervisor = s.Supervisor.PID
	}
	if s.BDS.alive() {
		info.PIDs.BDS = s.BDS.PID
	}
	if s.BotProcess.alive() {
		info.PIDs.Bot = s.BotProcess.PID
	}
	if s.Browser.alive() {
		info.PIDs.Viewer = s.Browser.PID
	}
	info.BotRunning = info.PIDs.Bot != 0
	preparing := s.Supervisor.PID == 0 && s.Creator.alive()
	if info.PIDs.Supervisor == 0 && !preparing {
		info.Status = StatusStopped
	}
	return info
}

// botStatus asks the bot itself: its process outlives a connection.
func (s *state) botStatus(info Info) BotStatus {
	if !info.BotRunning {
		if info.Status == StatusStarting {
			return BotConnecting
		}
		return BotLost
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, raw, err := request(ctx, http.MethodGet, info.ControlAddress+"/bots", os.Getenv("GOTESTBDS_CONTROL_TOKEN"), "")
	var answer struct {
		Bots []struct {
			Name   string `json:"name"`
			Online bool   `json:"online"`
		} `json:"bots"`
	}
	if err == nil && json.Unmarshal(raw, &answer) == nil {
		for _, b := range answer.Bots {
			if b.Name == info.Bot && b.Online {
				return BotOnline
			}
		}
	}
	return BotConnecting
}

// List returns every environment below the root, sorted by name.
func (m *Manager) List() ([]Info, error) {
	entries, err := os.ReadDir(m.envsDir())
	if errors.Is(err, fs.ErrNotExist) {
		return []Info{}, nil
	}
	if err != nil {
		return nil, err
	}
	infos := []Info{}
	for _, entry := range entries {
		s, err := readState(m.envDir(entry.Name()))
		if errors.Is(err, errNoState) {
			continue
		}
		if err != nil {
			return nil, err
		}
		info := s.live()
		info.BotStatus = s.botStatus(info)
		infos = append(infos, info)
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })
	return infos, nil
}

func newToken() string {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}
