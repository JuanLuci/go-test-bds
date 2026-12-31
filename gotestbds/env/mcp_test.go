package env_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/smell-of-curry/go-test-bds/gotestbds/env"
	"github.com/smell-of-curry/go-test-bds/gotestbds/mcpserver"
)

type object = map[string]any

// agent calls tools the way an MCP client does.
type agent struct {
	t       *testing.T
	session *mcp.ClientSession
}

func connect(t *testing.T, transport mcp.Transport) agent {
	t.Helper()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return agent{t, session}
}

func (a agent) call(tool string, args object) (text string, failed bool) {
	a.t.Helper()
	// Cleanups still call tools after the test's own context has ended.
	result, err := a.session.CallTool(context.WithoutCancel(a.t.Context()), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		a.t.Fatalf("%s: %v", tool, err)
	}
	if len(result.Content) != 1 {
		a.t.Fatalf("%s: %d pieces of content", tool, len(result.Content))
	}
	return result.Content[0].(*mcp.TextContent).Text, result.IsError
}

// must returns the raw answer of a call that has to work.
func (a agent) must(tool string, args object) string {
	a.t.Helper()
	text, failed := a.call(tool, args)
	if failed {
		a.t.Fatalf("%s %v: %s", tool, args, text)
	}
	return text
}

func (a agent) mustFail(want, tool string, args object) {
	a.t.Helper()
	if text, failed := a.call(tool, args); !failed || !strings.Contains(text, want) {
		a.t.Errorf("%s %v: want an error with %q, got %s", tool, args, want, text)
	}
}

func decode[T any](t *testing.T, text string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("%v in %s", err, text)
	}
	return v
}

func TestMCPTools(t *testing.T) {
	m, bdsDir := env.NewTestManager(t)
	client, server := mcp.NewInMemoryTransports()
	go func() { _ = mcpserver.New(m, mcpserver.Options{BDSDir: bdsDir}).Run(t.Context(), server) }()
	a := connect(t, client)

	const name = "mcp"
	in := func(more object) object {
		args := object{"environment": name}
		for key, value := range more {
			args[key] = value
		}
		return args
	}
	pos := object{"x": 1, "y": -2, "z": 3}

	a.mustFail("no environment named", "run_command", in(object{"command": "list"}))
	a.mustFail("invalid property", "start_environment", object{"name": name, "properties": object{"motd": "x\nserver-port=1"}})
	started := decode[env.Info](t, a.must("start_environment", object{"name": name, "properties": object{"motd": "x"}}))
	if started.Name != name || started.Status != env.StatusRunning || started.BotStatus != env.BotOnline {
		t.Fatalf("started: %+v", started)
	}
	if list := a.must("list_environments", nil); !strings.Contains(list, `"name":"mcp"`) {
		t.Errorf("list: %s", list)
	}

	ran := decode[env.ExecResult](t, a.must("run_command", in(object{"command": "say <hi>"})))
	if len(ran.Output) != 1 || ran.Output[0] != "[INFO] console: say <hi>" {
		t.Errorf("run_command: %+v", ran)
	}
	a.must("run_command", in(object{"command": "say later"}))
	page := decode[env.LogPage](t, a.must("read_log", in(object{"cursor": ran.Cursor})))
	if len(page.Lines) != 1 || !strings.Contains(page.Lines[0], "later") {
		t.Errorf("read_log: %+v", page)
	}
	a.mustFail("exactly one line", "run_command", in(object{"command": "say a\nstop"}))

	// The fake bot returns the instruction it was given.
	for _, call := range []struct {
		tool string
		args object
		want string
	}{
		{"get_state", nil, `{"name":"getState"}`},
		{"look_at_block", object{"pos": pos}, `{"block":{"name":"getBlock","pos":{"x":1,"y":-2,"z":3}}}`},
		{"use_block", object{"pos": object{"x": 1, "y": 5, "z": 3}}, `{"opened":null}`},
		{"use_block", object{"pos": object{"x": 1, "y": 0, "z": 3}}, `{"form":{"title":"Hello"},"opened":"form"}`},
		{"get_form", nil, `{"form":{"title":"Hello"}}`},
		{"answer_form", object{"close": true}, `{"sent":true}`},
		{"use_block", object{"pos": pos}, `{"container":{"pos":{"x":1,"y":-2,"z":3},"slots":3},"opened":"container"}`},
		{"get_form", object{"waitMs": 1}, `{"form":null}`},
		{"answer_form", object{"buttonIndex": 0}, `{"sent":true}`},
		{"answer_form", object{"values": []object{{"index": 1, "value": "x"}}}, `{"sent":true}`},
		{"get_inventory", nil, `{"container":{"pos":{"x":1,"y":-2,"z":3},"slots":3},"inventory":{"name":"getInventory"}}`},
		{"move_items", object{"from": object{"inventory": "inventory", "index": 0}, "to": object{"inventory": "container", "index": 5}, "count": 2}, `{"moved":2}`},
		{"bot_action", object{"action": "breakBlock", "parameters": object{"pos": pos}, "timeoutMs": 500}, `{"data":{"name":"breakBlock","pos":{"x":1,"y":-2,"z":3},"timeoutMs":500}}`},
		{"bot_action", object{"action": "jump"}, `{"data":{"name":"jump"}}`},
	} {
		if got := a.must(call.tool, in(call.args)); got != call.want {
			t.Errorf("%s %v: want %s, got %s", call.tool, call.args, call.want, got)
		}
	}

	a.mustFail("container at 1 -2 3 is still open", "use_block", in(object{"pos": pos}))
	a.must("bot_action", in(object{"action": "closeContainer"}))
	a.must("use_block", in(object{"pos": object{"x": 0, "y": 0, "z": 0}}))
	a.mustFail("a form is open", "use_block", in(object{"pos": pos}))
	a.mustFail("main hand is empty", "place_block", in(object{"pos": pos}))
	a.mustFail("has no viewer", "screenshot", in(nil))
	a.mustFail("exactly one of", "answer_form", in(nil))
	a.mustFail("exactly one of", "answer_form", in(object{"button": "Yes", "close": true}))
	a.mustFail(`unknown action "dance"`, "bot_action", in(object{"action": "dance"}))
	// The bot itself would break the block at 0, 0, 0.
	a.mustFail(`breakBlock has no parameter "position", only (pos)`, "bot_action", in(object{"action": "breakBlock", "parameters": object{"position": pos}}))

	a.must("stop_environment", object{"environment": name})
	if list := a.must("list_environments", nil); list != `{"environments":[]}` {
		t.Errorf("after stop: %s", list)
	}
}

// brokenPack throws whenever a player uses a block, and logs on every tick so
// that answers have to be told apart from noise.
func brokenPack(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"manifest.json": `{
  "format_version": 2,
  "header": {"name": "broken", "description": "", "uuid": "aaaaaaaa-0000-4000-8000-000000000003", "version": [1, 0, 0], "min_engine_version": [1, 21, 0]},
  "modules": [{"type": "script", "language": "javascript", "entry": "scripts/main.js", "uuid": "aaaaaaaa-0000-4000-8000-000000000004", "version": [1, 0, 0]}],
  "dependencies": [{"module_name": "@minecraft/server", "version": "2.0.0"}]
}`,
		"scripts/main.js": `import { system, world } from "@minecraft/server";
system.runInterval(() => console.warn("noise"), 1);
world.afterEvents.playerInteractWithBlock.subscribe(({ block }) => {
  throw new Error("cannot handle " + block.typeId);
});`,
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestLiveMCP plays through a real server using nothing but the tools of
// `gotestbds mcp`: load packs, place a block, use it, answer its form, move
// items and read a script error. The server judges every step. It needs
// GOTESTBDS_LIVE_BINARY and GOTESTBDS_LIVE_EXAMPLE_PACK (testdata/example-pack).
func TestLiveMCP(t *testing.T) {
	binary, pack := os.Getenv("GOTESTBDS_LIVE_BINARY"), os.Getenv("GOTESTBDS_LIVE_EXAMPLE_PACK")
	if binary == "" || pack == "" {
		t.Skip("set GOTESTBDS_LIVE_BINARY and GOTESTBDS_LIVE_EXAMPLE_PACK to run against a real BDS")
	}
	cmd := exec.Command(binary, "mcp", "--root", t.TempDir())
	cmd.Stderr = os.Stderr
	a := connect(t, &mcp.CommandTransport{Command: cmd})

	const name = "live"
	with := func(more object) object {
		args := object{"environment": name}
		for key, value := range more {
			args[key] = value
		}
		return args
	}
	run := func(format string, args ...any) string {
		t.Helper()
		result := decode[env.ExecResult](t, a.must("run_command", with(object{"command": fmt.Sprintf(format, args...)})))
		return strings.Join(result.Output, "\n")
	}
	eventually := func(what string, check func() (string, bool)) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			last, ok := check()
			if ok {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: last answer %s", what, last)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	// says waits until the server answers a command with want.
	says := func(want, command string) {
		t.Helper()
		eventually(command, func() (string, bool) {
			answer := run("%s", command)
			return answer, strings.Contains(answer, want)
		})
	}

	a.must("start_environment", object{"name": name, "packs": []string{pack, brokenPack(t)}})
	t.Cleanup(func() {
		if list := a.must("list_environments", nil); strings.Contains(list, name) {
			if t.Failed() {
				page := decode[env.LogPage](t, a.must("read_log", with(nil)))
				t.Logf("server log:\n%s", strings.Join(page.Lines, "\n"))
			}
			a.must("stop_environment", with(nil))
		}
	})

	// Every command gets its own answer, whatever the add-on prints meanwhile.
	for i := range 50 {
		answer := run("scoreboard objectives add only_%d dummy", i)
		if n := strings.Count(answer, "Added new objective"); n != 1 || !strings.Contains(answer, fmt.Sprintf("'only_%d'", i)) {
			t.Errorf("answer %d: %s", i, answer)
		}
	}

	// A platform in the sky, whatever world this is.
	run("tp TestBot 0.5 200 0.5")
	says("blocks filled", "fill -4 199 -4 4 199 4 stone")
	run("tp TestBot 0.5 200 0.5")
	eventually("the bot to stand on the platform", func() (string, bool) {
		state := a.must("get_state", with(nil))
		at := decode[struct{ Position struct{ X, Y, Z float64 } }](t, state).Position
		return state, at.Y > 199.9 && at.Y < 200.1 && at.X > 0 && at.X < 1
	})

	// Place a block by hand.
	run("clear TestBot")
	says("Gave", "give TestBot bookshelf 1")
	eventually("the bookshelf to reach the bot", func() (string, bool) {
		items := a.must("get_inventory", with(nil))
		return items, strings.Contains(items, "bookshelf")
	})
	a.must("place_block", with(object{"pos": object{"x": 0, "y": 200, "z": 2}}))
	says("Successfully found the block", "testforblock 0 200 2 bookshelf")

	// The add-on's chest is a block like any other, and asks a question on first
	// use.
	chest := object{"x": 2, "y": 200, "z": 0}
	run("clear TestBot")
	says("Gave", "give TestBot example:chest 1")
	eventually("the chest to reach the bot's hand", func() (string, bool) {
		items := a.must("get_inventory", with(nil))
		return items, strings.Contains(items, "example:chest")
	})
	a.must("place_block", with(object{"pos": chest}))
	says("Successfully found the block", "testforblock 2 200 0 example:chest")
	eventually("the chest to reach the bot", func() (string, bool) {
		block := a.must("look_at_block", with(object{"pos": chest}))
		return block, strings.Contains(block, `"example:chest"`)
	})
	run("clear TestBot")
	says("Gave", "give TestBot diamond 5")
	before := decode[env.ExecResult](t, a.must("run_command", with(object{"command": "list"}))).Cursor
	if form := a.must("use_block", with(object{"pos": chest})); !strings.Contains(form, "Example add-on") {
		t.Fatalf("form: %s", form)
	}
	a.mustFail("a form is open", "use_block", with(object{"pos": chest}))
	a.must("answer_form", with(object{"button": "Got it"}))
	says("TestBot", "testfor @a[tag=example:welcomed]")

	// Now it opens.
	eventually("the chest to open", func() (string, bool) {
		opened := a.must("use_block", with(object{"pos": chest}))
		return opened, strings.Contains(opened, `"pos":{"x":2,"y":200,"z":0},"slots":27`)
	})
	a.mustFail("container at 2 200 0 is still open", "use_block", with(object{"pos": chest}))
	a.mustFail("CannotPlaceItem", "move_items", with(object{
		"from": object{"inventory": "inventory", "index": 0}, "to": object{"inventory": "container", "index": 27}, "count": 1,
	}))
	a.must("move_items", with(object{
		"from": object{"inventory": "inventory", "index": 0}, "to": object{"inventory": "container", "index": 7}, "count": 3,
	}))
	says("TestBot", "testfor @a[hasitem={item=diamond,quantity=2}]")
	a.must("bot_action", with(object{"action": "closeContainer"}))

	// The broken pack's error is in the log, after the moment it was caused.
	eventually("the script error", func() (string, bool) {
		var lines []string
		for cursor := before; ; {
			page := decode[env.LogPage](t, a.must("read_log", with(object{"cursor": cursor})))
			lines, cursor = append(lines, page.Lines...), page.Cursor
			if !page.More {
				break
			}
		}
		log := strings.Join(lines, "\n")
		return log, strings.Contains(log, "cannot handle example:chest")
	})

	a.mustFail("has no viewer", "screenshot", with(nil))
	a.must("stop_environment", with(nil))
	if list := a.must("list_environments", nil); list != `{"environments":[]}` {
		t.Errorf("after stop: %s", list)
	}
}
