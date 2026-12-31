package env

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// endMarker starts a console command that does not exist. The supervisor types
// one after each command: the server works through its console in order and
// quotes unknown commands, so everything logged before that answer includes the
// command's own. Lines with the marker never reach the log.
const endMarker = "gotestbds_end_"

// answerTimeout is how long the server may take to get to a command.
const answerTimeout = 10 * time.Second

// ExecResult is what the server printed while it ran a command.
type ExecResult struct {
	// Output also holds what scripts printed at that moment. What a command
	// sets off for a later tick, such as a script's answer to scriptevent, is
	// in the log after Cursor.
	Output []string `json:"output"`
	// Cursor is the place in the BDS log right after Output, for ReadLog.
	Cursor int64 `json:"cursor"`
}

// Exec types one line into the server's console and returns the answer.
func (m *Manager) Exec(ctx context.Context, name, command string) (ExecResult, error) {
	if err := checkCommand(command); err != nil {
		return ExecResult{}, err
	}
	s, err := m.running(name)
	if err != nil {
		return ExecResult{}, err
	}
	raw, err := s.call(ctx, "/command", command)
	if err != nil {
		return ExecResult{}, err
	}
	var result ExecResult
	return result, json.Unmarshal(raw, &result)
}

func (m *Manager) state(name string) (*state, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	s, err := readState(m.envDir(name))
	if errors.Is(err, errNoState) {
		return nil, fmt.Errorf("no environment named %q", name)
	}
	return s, err
}

func (m *Manager) running(name string) (*state, error) {
	s, err := m.state(name)
	if err != nil {
		return nil, err
	}
	if info := s.live(); info.Status != StatusRunning {
		if info.Error != "" {
			return nil, fmt.Errorf("environment %q is %s: %s", name, info.Status, info.Error)
		}
		return nil, fmt.Errorf("environment %q is %s", name, info.Status)
	}
	return s, nil
}

// command runs on the supervisor's side of Exec.
func (sv *supervisor) command(line string) (ExecResult, error) {
	if err := checkCommand(line); err != nil {
		return ExecResult{}, err
	}
	// One at a time, or two answers would share their lines.
	sv.execMu.Lock()
	defer sv.execMu.Unlock()

	sv.mu.Lock()
	bds, watch, stdin := sv.bds, sv.watch, sv.stdin
	running := bds != nil && sv.state.Info.Status == StatusRunning
	sv.mu.Unlock()
	if !running {
		return ExecResult{}, errors.New("the server is not running")
	}

	marker := endMarker + newToken()
	since, answered := watch.expect(marker)
	defer watch.forget(marker)
	if _, err := io.WriteString(stdin, line+"\n"+marker+"\n"); err != nil {
		return ExecResult{}, err
	}
	select {
	case cursor := <-answered:
		raw, err := readRange(sv.state.Info.Logs.BDS, since, cursor-since)
		return ExecResult{Output: splitLines(raw), Cursor: cursor}, err
	case <-bds.done:
		return ExecResult{}, fmt.Errorf("the server exited: %s", exitReason(bds))
	case <-time.After(answerTimeout):
		return ExecResult{}, fmt.Errorf("the command was sent, but the server did not answer within %s: read the log from cursor %d", answerTimeout, since)
	}
}

// checkCommand keeps one call to one console line.
func checkCommand(line string) error {
	if strings.TrimSpace(line) == "" || strings.ContainsAny(line, "\r\n") {
		return errors.New("want exactly one line of console input")
	}
	return nil
}

// LogPage is a piece of the BDS log.
type LogPage struct {
	Lines []string `json:"lines"`
	// Cursor is where the next page starts.
	Cursor int64 `json:"cursor"`
	// More is set when the log already goes on after this page.
	More bool `json:"more"`
}

// maxLogPage bounds one page, so that a chatty add-on cannot flood its reader.
const maxLogPage = 32 << 10

// ReadLog returns the BDS log from cursor on. Zero is its beginning. It also
// works after the server has stopped, for as long as the environment exists.
func (m *Manager) ReadLog(name string, cursor int64) (LogPage, error) {
	s, err := m.state(name)
	if err != nil {
		return LogPage{}, err
	}
	stat, err := os.Stat(s.Info.Logs.BDS)
	if errors.Is(err, os.ErrNotExist) {
		return LogPage{}, fmt.Errorf("environment %q has not started its server yet", name)
	}
	if err != nil {
		return LogPage{}, err
	}
	if cursor < 0 || cursor > stat.Size() {
		return LogPage{}, fmt.Errorf("cursor %d is outside the log, which ends at %d", cursor, stat.Size())
	}
	raw, err := readRange(s.Info.Logs.BDS, cursor, min(stat.Size()-cursor, maxLogPage))
	if err != nil {
		return LogPage{}, err
	}
	// End on a whole line, unless a single one fills the page.
	if end := bytes.LastIndexByte(raw, '\n'); end >= 0 {
		raw = raw[:end+1]
	}
	next := cursor + int64(len(raw))
	return LogPage{Lines: splitLines(raw), Cursor: next, More: next < stat.Size()}, nil
}

func readRange(path string, from, length int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw := make([]byte, length)
	n, err := f.ReadAt(raw, from)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return raw[:n], err
}

func splitLines(raw []byte) []string {
	text := strings.TrimRight(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	if text == "" {
		return []string{}
	}
	return strings.Split(text, "\n")
}

// Instruct has the environment's bot carry out one instruction and returns its
// data. A zero timeout leaves the limit to the bot. An instruction that ran out
// of time fails with an error that wraps context.DeadlineExceeded.
func (m *Manager) Instruct(ctx context.Context, name, action string, params any, timeout time.Duration) (json.RawMessage, error) {
	s, err := m.running(name)
	if err != nil {
		return nil, err
	}
	if info := s.live(); !info.BotRunning {
		return nil, fmt.Errorf("the bot of environment %q is gone: %s", name, info.Error)
	}
	body, err := instructionBody(action, params, timeout)
	if err != nil {
		return nil, err
	}
	address := s.Info.ControlAddress + "/bots/" + url.PathEscape(s.Info.Bot) + "/instruction"
	code, raw, err := post(ctx, address, os.Getenv("GOTESTBDS_CONTROL_TOKEN"), body)
	if err != nil {
		return nil, fmt.Errorf("the bot does not answer: %w", err)
	}
	if code == http.StatusNotFound || code == http.StatusConflict {
		return nil, fmt.Errorf("%s: the bot is not on the server: it is joining again, or about to give up", action)
	}
	var answer struct {
		Status  string          `json:"status"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("%s: %s", action, bytes.TrimSpace(raw))
	}
	switch answer.Status {
	case "success":
		return answer.Data, nil
	case "timeout":
		return nil, fmt.Errorf("%s: %s: %w", action, answer.Message, context.DeadlineExceeded)
	}
	return nil, fmt.Errorf("%s: %s", action, answer.Message)
}

// instructionBody puts the envelope fields of the control API next to the
// instruction's own parameters.
func instructionBody(action string, params any, timeout time.Duration) (string, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return "", err
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "", fmt.Errorf("parameters of %s: %w", action, err)
	}
	if fields == nil { // no parameters
		fields = map[string]any{}
	}
	fields["name"] = action
	if timeout > 0 {
		fields["timeoutMs"] = timeout.Milliseconds()
	}
	raw, err = json.Marshal(fields)
	return string(raw), err
}

// post sends body to one of the environment's own loopback addresses.
func post(ctx context.Context, address, token, body string) (status int, answer []byte, err error) {
	return request(ctx, http.MethodPost, address, token, body)
}

func request(ctx context.Context, method, address, token, body string) (status int, answer []byte, err error) {
	req, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	// A proxy from the environment has no business with a loopback address.
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	answer, err = io.ReadAll(res.Body)
	return res.StatusCode, answer, err
}
