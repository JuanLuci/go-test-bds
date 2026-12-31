// Package mcpserver lets an agent test an add-on through the Model Context
// Protocol. Its tools start an environment (see package env), play in it
// through the bot and read what the server says.
//
// It speaks over stdin and stdout only, so nothing else can connect to it. No
// tool runs a shell command: the programs it starts are the server, this binary
// and the viewer, and none of them can be chosen by a tool.
package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/smell-of-curry/go-test-bds/gotestbds/env"
)

const usage = `usage: gotestbds mcp [flags]

Serves the Model Context Protocol on stdin and stdout, for an agent to start.

`

const instructions = `Tests Minecraft Bedrock add-ons on a real dedicated server, with a bot as the player.

Start an environment with the add-on's packs, act through the bot, then judge by what the server says: run_command answers and read_log, which has the script errors. A bot tool that succeeds only means the bot did its part.
Packs are copied when an environment starts. After changing a file, stop the environment and start it again.
Environments keep running when this connection ends. Stop the ones you started.`

// Options are what the person who configures the server decides. Tools cannot
// change them.
type Options struct {
	// BDSVersion and BDSDir are passed on to env.UpOptions.
	BDSVersion string
	BDSDir     string
	// ViewerDir is where start_environment finds the viewer. Empty means
	// env.DefaultViewerDir.
	ViewerDir string
}

// Main runs `gotestbds mcp` with the arguments after "mcp" and returns the exit
// code. Only protocol messages go to stdout.
func Main(args []string, stderr io.Writer) int {
	set := flag.NewFlagSet("gotestbds mcp", flag.ContinueOnError)
	set.SetOutput(stderr)
	set.Usage = func() {
		fmt.Fprint(stderr, usage)
		set.PrintDefaults()
	}
	var o Options
	root := set.String("root", "", "folder for environments and downloaded servers (default $GOTESTBDS_ENV_ROOT or the user cache)")
	set.StringVar(&o.BDSVersion, "bds-version", env.DefaultBDSVersion, "server version, or latest")
	set.StringVar(&o.BDSDir, "bds-dir", "", "use this unpacked server instead of downloading one")
	set.StringVar(&o.ViewerDir, "viewer-dir", "", "built viewer folder, as for env up")
	if err := set.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 1
	}
	if set.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected argument %q\n", set.Arg(0))
		return 1
	}
	m, err := env.NewManager(*root)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := New(m, o).Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

type server struct {
	envs    *env.Manager
	options Options
}

// New returns a server whose tools work on the environments of m.
func New(m *env.Manager, o Options) *mcp.Server {
	s := &server{envs: m, options: o}
	out := mcp.NewServer(&mcp.Implementation{Name: "gotestbds", Title: "Minecraft Bedrock add-on tests", Version: "0.1.0"},
		&mcp.ServerOptions{Instructions: instructions})
	s.addTools(out)
	return out
}

// add registers a tool that answers with one compact JSON text. A returned
// error reaches the agent as a failed call with the error's text.
func add[In any](s *mcp.Server, name, description string, run func(context.Context, In) (any, error)) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: description},
		func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			result, err := run(ctx, in)
			if err != nil {
				return nil, nil, err
			}
			var text bytes.Buffer
			enc := json.NewEncoder(&text)
			enc.SetEscapeHTML(false)
			if err := enc.Encode(result); err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(bytes.TrimSpace(text.Bytes()))}}}, nil, nil
		})
}

// bootTimeout is the default limit of `env up`.
const bootTimeout = 3 * time.Minute
