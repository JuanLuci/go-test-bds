package env

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExecReturnsItsOwnAnswer(t *testing.T) {
	s := newSandbox(t)
	info := s.mustUp(t, "exec")
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			command := fmt.Sprintf("say number-%d", i)
			result, err := s.Exec(t.Context(), "exec", command)
			if want := []string{"[INFO] console: " + command}; err != nil || !slices.Equal(result.Output, want) {
				t.Errorf("want %q, got %q, %v", want, result.Output, err)
			}
		})
	}
	wg.Wait()

	last, err := s.Exec(t.Context(), "exec", "say last")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(info.Logs.BDS)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), endMarker) {
		t.Errorf("the log shows the supervisor's own commands:\n%s", raw)
	}
	if last.Cursor != int64(len(raw)) {
		t.Errorf("cursor is %d, but the answer ends at %d", last.Cursor, len(raw))
	}

	if _, err := s.Exec(t.Context(), "exec", "say a\nsay b"); err == nil {
		t.Error("two lines were accepted as one command")
	}
	if _, err := s.Exec(t.Context(), "exec", "stop"); err == nil || !strings.Contains(err.Error(), "the server exited") {
		t.Errorf("stop: %v", err)
	}
}

func TestReadLogPages(t *testing.T) {
	s := newSandbox(t)
	info := s.mustUp(t, "log")
	var want []string
	for i := range 5 {
		line := fmt.Sprintf("say %d %s", i, strings.Repeat("x", 10_000))
		if _, err := s.Exec(t.Context(), "log", line); err != nil {
			t.Fatal(err)
		}
		want = append(want, "[INFO] console: "+line)
	}
	// Reading has to work after a crash, when it matters most.
	if err := s.Down(t.Context(), "log", true); err != nil {
		t.Fatal(err)
	}

	var got []string
	var cursor int64
	for pages := 1; ; pages++ {
		page, err := s.ReadLog("log", cursor)
		if err != nil {
			t.Fatal(err)
		}
		if page.Cursor-cursor > maxLogPage {
			t.Errorf("page %d has %d bytes", pages, page.Cursor-cursor)
		}
		got, cursor = append(got, page.Lines...), page.Cursor
		if !page.More {
			if pages < 2 {
				t.Error("everything came in one page")
			}
			break
		}
	}
	raw, err := os.ReadFile(info.Logs.BDS)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, splitLines(raw)) {
		t.Error("the pages together are not the log")
	}
	for _, line := range want {
		if !slices.Contains(got, line) {
			t.Errorf("missing %.30q", line)
		}
	}

	if page, err := s.ReadLog("log", cursor); err != nil || len(page.Lines) != 0 || page.Cursor != cursor || page.More {
		t.Errorf("at the end: %+v, %v", page, err)
	}
	for _, outside := range []int64{-1, cursor + 1} {
		if _, err := s.ReadLog("log", outside); err == nil {
			t.Errorf("cursor %d was accepted", outside)
		}
	}
}

// The server and its log outlive the bot, so an agent has to be told which of
// them is gone.
func TestInstructWithoutABot(t *testing.T) {
	s := newSandbox(t)
	if info := s.mustUp(t, "alone"); info.BotStatus != BotOnline {
		t.Errorf("after up the bot is %q", info.BotStatus)
	}
	if _, err := s.Instruct(t.Context(), "alone", "rejoin", nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Instruct(t.Context(), "alone", "getState", nil, 0); err == nil || !strings.Contains(err.Error(), "joining again") {
		t.Errorf("while the bot joins: %v", err)
	}
	requireBotStatus(t, s, BotConnecting)
	if _, err := s.Instruct(t.Context(), "alone", "disconnect", nil, 0); err == nil {
		t.Fatal("the fake bot survived disconnect")
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, err := s.Instruct(t.Context(), "alone", "getState", nil, 0)
		if err != nil && strings.Contains(err.Error(), "is gone: the bot exited: exit status 4") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("got %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := s.Exec(t.Context(), "alone", "say still here"); err != nil {
		t.Error(err)
	}
	requireBotStatus(t, s, BotLost)
}

func requireBotStatus(t *testing.T, s sandbox, want BotStatus) {
	t.Helper()
	list, err := s.List()
	if err != nil || len(list) != 1 || list[0].BotStatus != want {
		t.Errorf("want one environment with a bot that is %s, got %+v, %v", want, list, err)
	}
}

// Output arrives in arbitrary pieces, and a crash may not end its last line.
func TestLineWatchPieces(t *testing.T) {
	var out bytes.Buffer
	ready := regexp.MustCompile("ready")
	w := newLineWatch(&out, ready)
	marker := endMarker + "1"
	since, answered := w.expect(marker)
	for _, piece := range []string{"rea", "dy\r\nansw", "er\nUnknown command: gotestbds_", "end_1. Please check\nlat", "er"} {
		if _, err := w.Write([]byte(piece)); err != nil {
			t.Fatal(err)
		}
	}
	if since != 0 || <-answered != int64(len("ready\r\nanswer\n")) {
		t.Error("the marker is not where it appeared")
	}
	select {
	case <-w.seen[ready]:
	default:
		t.Error("a line in two pieces was not recognised")
	}
	w.flush()
	if got := out.String(); got != "ready\r\nanswer\nlater" {
		t.Errorf("got %q", got)
	}
}

// NewTestManager is for the tests in package env_test, which cannot be in this
// package because mcpserver imports it.
func NewTestManager(t *testing.T) (m *Manager, bdsDir string) {
	s := newSandbox(t)
	return s.Manager, s.bdsDir
}
