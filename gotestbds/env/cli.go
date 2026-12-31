package env

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const usage = `usage: gotestbds env <command> [flags]

  up    --name <id> [--pack <path>]...   start a server, a fresh world and a bot
        [--viewer]                       and a viewer, for screenshots
  list                                   show every environment
  exec  --name <id> <console command>    run a server command and print the answer
  down  --name <id> [--keep]             stop the environment and delete it

Results are JSON on stdout. Errors are {"error": "..."} on stderr with exit code 1.
Run a command with -h for its flags.
`

// superviseCommand is what `up` starts in the background. Not for people.
const superviseCommand = "supervise"

// Main runs `gotestbds env` with the arguments after "env" and returns the exit
// code.
func Main(args []string, stdout, stderr io.Writer) int {
	result, err := run(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		printJSON(stderr, map[string]string{"error": err.Error()})
		return 1
	}
	if result != nil {
		printJSON(stdout, result)
	}
	return 0
}

func printJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// listFlag is a repeatable string flag.
type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ", ") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

func run(args []string, stderr io.Writer) (any, error) {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return nil, errors.New("missing command")
	}
	command, args := args[0], args[1:]
	set := flag.NewFlagSet("gotestbds env "+command, flag.ContinueOnError)
	set.SetOutput(stderr)
	root := set.String("root", "", "folder for environments and downloaded servers (default $GOTESTBDS_ENV_ROOT or the user cache)")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch command {
	case "up":
		var o UpOptions
		var packs, properties listFlag
		set.StringVar(&o.Name, "name", "", "environment name")
		set.Var(&packs, "pack", "pack folder, or .mcpack/.mcaddon/.zip file (repeatable)")
		set.Var(&properties, "property", "extra server.properties entry, key=value (repeatable)")
		set.StringVar(&o.BDSVersion, "bds-version", DefaultBDSVersion, "server version, or latest")
		set.StringVar(&o.BDSDir, "bds-dir", "", "use this unpacked server instead of downloading one")
		set.StringVar(&o.Bot, "bot-name", "TestBot", "display name of the bot")
		set.BoolVar(&o.Viewer, "viewer", false, "also start a viewer, so that the bot can take screenshots")
		set.StringVar(&o.ViewerDir, "viewer-dir", "", "built viewer folder of this repository (default $"+viewerDirEnv+", or viewer beside the folder of this program)")
		set.DurationVar(&o.Timeout, "timeout", 3*time.Minute, "limit for the server to boot, the bot to join and the viewer to start")
		m, err := parse(set, args, root, 0)
		if err != nil {
			return nil, err
		}
		o.Packs = packs
		for _, entry := range properties {
			p, err := ParseProperty(entry)
			if err != nil {
				return nil, err
			}
			o.Properties = append(o.Properties, p)
		}
		return m.Up(ctx, o)
	case "list":
		m, err := parse(set, args, root, 0)
		if err != nil {
			return nil, err
		}
		return m.List()
	case "exec":
		name := set.String("name", "", "environment name")
		m, err := parse(set, args, root, -1)
		if err != nil {
			return nil, err
		}
		return m.Exec(ctx, *name, strings.Join(set.Args(), " "))
	case "down":
		name := set.String("name", "", "environment name")
		keep := set.Bool("keep", false, "keep the folder with the world and logs")
		m, err := parse(set, args, root, 0)
		if err != nil {
			return nil, err
		}
		return nil, m.Down(ctx, *name, *keep)
	case superviseCommand:
		if len(args) != 1 {
			return nil, errors.New("supervise is started by env up")
		}
		return nil, supervise(args[0])
	case "help", "-h", "--help":
		fmt.Fprint(stderr, usage)
		return nil, nil
	default:
		fmt.Fprint(stderr, usage)
		return nil, fmt.Errorf("unknown command %q", command)
	}
}

// parse reads the flags and rejects stray arguments unless want is negative.
func parse(set *flag.FlagSet, args []string, root *string, want int) (*Manager, error) {
	if err := set.Parse(args); err != nil {
		return nil, err
	}
	if want >= 0 && set.NArg() != want {
		return nil, fmt.Errorf("unexpected argument %q", set.Arg(0))
	}
	return NewManager(*root)
}
