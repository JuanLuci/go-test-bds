package env

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// Property is one server.properties entry.
type Property struct{ Key, Value string }

// ParseProperty reads key=value.
func ParseProperty(s string) (Property, error) {
	key, value, ok := strings.Cut(s, "=")
	key = strings.TrimSpace(key)
	if !ok || key == "" || strings.ContainsAny(s, "\r\n") {
		return Property{}, fmt.Errorf("invalid property %q: want key=value", s)
	}
	return Property{key, strings.TrimSpace(value)}, nil
}

// ownProperties keep environments apart or let the bot in, so they cannot be
// overridden.
func ownProperties(ports Ports) []Property {
	return []Property{
		{"server-port", strconv.Itoa(ports.Server)},
		{"server-portv6", strconv.Itoa(ports.ServerV6)},
		// With LAN visibility on, every server also binds the default ports
		// 19132 and 19133, whatever server-port says.
		{"enable-lan-visibility", "false"},
		{"level-name", levelName},
		{"online-mode", "false"},
		{"allow-list", "false"},
		{"content-log-console-output-enabled", "true"},
	}
}

// loopback is where the bot and its server meet: both run on this machine.
const loopback = "127.0.0.1"

// defaultProperties keep a test server small, predictable and closed to the
// rest of the network.
func defaultProperties() []Property {
	return []Property{
		// Joining starts with a call to this address, and with online-mode off
		// nothing else checks who calls. An empty value opens it to the network.
		{"server-ip", loopback},
		{"view-distance", "4"},
		{"tick-distance", "4"},
		{"max-threads", "2"},
		{"gamemode", "creative"},
		{"difficulty", "peaceful"},
		{"default-player-permission-level", "member"},
		{"content-log-file-enabled", "true"},
		{"script-debugger-enabled", "false"},
	}
}

func checkProperties(custom []Property) error {
	for _, own := range ownProperties(Ports{}) {
		for _, p := range custom {
			if p.Key == own.Key {
				return fmt.Errorf("property %s is managed by the environment", p.Key)
			}
		}
	}
	return nil
}

// setProperties updates path in place, keeping its comments, and adds missing
// keys at the end. Later values win.
func setProperties(path string, props []Property) error {
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n"), "\n")
	for _, p := range props {
		entry, found := p.Key+"="+p.Value, false
		for i, line := range lines {
			if key, _, ok := strings.Cut(line, "="); ok && strings.TrimSpace(key) == p.Key {
				lines[i], found = entry, true
			}
		}
		if !found {
			lines = append(lines, entry)
		}
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}
