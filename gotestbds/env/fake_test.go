package env

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sandertv/gophertunnel/minecraft/nbt"
)

// The test binary plays every part: `up` starts os.Executable() as supervisor
// and bot, and the server folder given to it holds a copy named like BDS. The
// processes, ports, files and signals are therefore real; only the game is not.
func TestMain(m *testing.M) {
	switch {
	case filepath.Base(os.Args[0]) == bdsBinary:
		os.Exit(fakeBDS())
	case strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "node":
		os.Exit(fakeViewer())
	case len(os.Args) > 1 && os.Args[1] == "env":
		os.Exit(Main(os.Args[2:], os.Stdout, os.Stderr))
	case len(os.Args) > 1 && os.Args[1] == "--address":
		os.Exit(fakeBot())
	}
	os.Exit(m.Run())
}

// fakeBDS mimics what environments rely on: it works in the current directory,
// binds the configured ports plus the default one when LAN visibility is on,
// creates a missing world and stops on "stop" or the end of its input.
func fakeBDS() int {
	props := map[string]string{"enable-lan-visibility": "true"}
	raw, err := os.ReadFile("server.properties")
	if err != nil {
		fmt.Println(err)
		return 1
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			props[key] = strings.TrimSpace(value)
		}
	}
	if props["fake-crash"] == "true" {
		fmt.Println("[ERROR] fake crash")
		return 7
	}
	listen := func(network, address string) net.Listener {
		l, err := net.Listen(network, address)
		if err != nil {
			fmt.Printf("[ERROR] Port [%s] may be in use by another process.\n", address)
		}
		return l
	}
	// BDS starts without its port when it cannot have it, and says nothing.
	var game net.Listener
	if props["fake-port"] == "" {
		if game = listen("tcp4", ":"+props["server-port"]); game == nil {
			return 1
		}
	}
	if props["enable-lan-visibility"] == "true" && listen("tcp4", ":19132") == nil {
		return 1
	}
	world := filepath.Join("worlds", props["level-name"])
	if _, err := os.Stat(world); err != nil {
		if err := writeLevelDat(world); err != nil {
			fmt.Println(err)
			return 1
		}
		fmt.Println("[INFO] created", world)
	}
	for _, kind := range []packKind{behaviorPack, resourcePack} {
		if raw, err := os.ReadFile(filepath.Join(world, "world_"+string(kind)+"_packs.json")); err == nil {
			fmt.Printf("[INFO] %s packs %s\n", kind, strings.Join(strings.Fields(string(raw)), ""))
		}
	}
	fmt.Println("[INFO] Server started.")
	go func() {
		if props["fake-port"] == "closed" {
			return
		}
		if game == nil {
			time.Sleep(time.Second)
			game = listen("tcp4", ":"+props["server-port"])
		}
		for {
			conn, err := game.Accept()
			if err != nil {
				return
			}
			go func() {
				name, err := bufio.NewReader(conn).ReadString('\n')
				if err != nil {
					return // only looked whether the port is open
				}
				fmt.Printf("[INFO] Player Spawned: %s xuid: , pfid: 0\n", strings.TrimSpace(name))
			}()
		}
	}()
	if props["fake-stray"] == "true" {
		// Nothing records this one, and nothing ends it with the server.
		stray := exec.Command(os.Args[0], "-test.run=^TestHelperSleep$")
		stray.Args[0] = "stray" // under its own name it would be another server
		stray.Env = append(os.Environ(), "GOTESTBDS_TEST_SLEEP=1")
		if err := stray.Start(); err != nil {
			fmt.Println(err)
			return 1
		}
	}
	runs := 0
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		if in.Text() == "stop" {
			fmt.Println("[INFO] Quit correctly")
			return 0
		}
		fmt.Println("[INFO] console:", in.Text())
		if body, ok := strings.CutPrefix(in.Text(), "scriptevent gotestbds:run "); ok {
			runs++
			fakeRun(body, strconv.Itoa(runs), props)
		}
	}
	return 0
}

// fakeRun prints what the E2E pack prints about a run.
func fakeRun(body, number string, props map[string]string) {
	var request struct {
		RunID string `json:"runId"`
	}
	_ = json.Unmarshal([]byte(body), &request)
	time.Sleep(200 * time.Millisecond)
	verdict, count := "PASS", "4 passed, 0 failed, 0 skipped"
	switch number {
	case props["fake-silent-run"]:
		return
	case props["fake-fail-run"]:
		verdict, count = "FAIL chest: empty", "3 passed, 1 failed, 0 skipped"
	case props["fake-skip-run"]:
		count = "3 passed, 0 failed, 1 skipped"
	case props["fake-foreign-run"]:
		request.RunID = "somebody-else"
	}
	fmt.Printf("[INFO] [tests] run %s complete: %s\n[INFO] GOTESTBDS_E2E_RESULT: %s\n", request.RunID, count, verdict)
}

func writeLevelDat(world string) error {
	if err := os.MkdirAll(world, 0o755); err != nil {
		return err
	}
	body, err := nbt.MarshalEncoding(map[string]any{"LevelName": "fake"}, nbt.LittleEndian)
	if err != nil {
		return err
	}
	raw := binary.LittleEndian.AppendUint32(nil, 10)
	raw = binary.LittleEndian.AppendUint32(raw, uint32(len(body)))
	return os.WriteFile(filepath.Join(world, "level.dat"), append(raw, body...), 0o644)
}

// fakeBot joins and serves the control API like the real one. Instructions
// succeed and return what they were given, except those it is told to fail. A
// click on a block below zero opens a container there, on one at zero a form.
func fakeBot() int {
	args := map[string]string{}
	for i := 1; i+1 < len(os.Args); i += 2 {
		args[os.Args[i]] = os.Args[i+1]
	}
	if args["--name"] == "Broken" {
		fmt.Println("bot cannot join")
		return 3
	}
	conn, err := net.Dial("tcp", strings.TrimPrefix(args["--address"], "http://"))
	if err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Fprintln(conn, args["--name"])
	var mu sync.Mutex
	joining := false // the real one drops a bot from its list while it joins again
	http.HandleFunc("GET /bots", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		bots := []map[string]any{}
		if !joining {
			bots = append(bots, map[string]any{"name": args["--name"], "online": true})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"bots": bots})
	})
	open := map[string]any{} // answers of getForm and getContainer
	http.HandleFunc("POST /bots/"+args["--name"]+"/instruction", func(w http.ResponseWriter, r *http.Request) {
		var given map[string]any
		_ = json.NewDecoder(r.Body).Decode(&given)
		answer := map[string]any{"status": "success", "data": given}
		mu.Lock()
		defer mu.Unlock()
		if joining && given["name"] != "disconnect" {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "error", "message": "unknown bot"})
			return
		}
		switch given["name"] {
		case "rejoin":
			joining = true
		case "getForm", "getContainer":
			answer["data"] = open[given["name"].(string)]
		case "interactWithBlock":
			if pos := given["pos"].(map[string]any); pos["y"].(float64) < 0 {
				open["getContainer"] = map[string]any{"pos": pos, "slots": 3}
			} else if pos["y"].(float64) == 0 {
				open["getForm"] = map[string]any{"title": "Hello"}
			}
		case "closeContainer", "dismissForm":
			clear(open)
		case "disconnect":
			os.Exit(4)
		case "placeBlock":
			answer = map[string]any{"status": "error", "message": "main hand is empty"}
		case "waitForForm":
			answer = map[string]any{"status": "timeout", "message": "timed out waiting for form"}
		case "screenshot":
			if args["--viewer-address"] == "" {
				answer = map[string]any{"status": "error", "message": "viewer: no subscriber attached"}
			}
		}
		_ = json.NewEncoder(w).Encode(answer)
	})
	if address := args["--viewer-address"]; address != "" {
		go func() { fmt.Println(http.ListenAndServe(address, http.HandlerFunc(fakeStream))) }()
	}
	fmt.Println(http.ListenAndServe(args["--control"], nil))
	return 1
}

// fakeStream stays open like the bot's view does.
func fakeStream(w http.ResponseWriter, r *http.Request) {
	fmt.Fprintf(w, "view of %s\n", r.URL.Query().Get("bot"))
	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

// fakeViewer stands in for Node.js running the capture program: it watches the
// bot it is given until the bot is gone. The script tells it to fail instead.
func fakeViewer() int {
	if raw, err := os.ReadFile(os.Args[1]); err != nil || len(raw) > 0 {
		fmt.Println(string(raw), err)
		return 1
	}
	if os.Args[2] != "--stream" || os.Args[4] != "--bot" || os.Args[6] != "--stills" {
		fmt.Println("unexpected arguments", os.Args)
		return 1
	}
	res, err := http.Get(os.Args[3] + "/stream?bot=" + os.Args[5])
	if err != nil {
		fmt.Println(err)
		return 1
	}
	view := bufio.NewReader(res.Body)
	first, _ := view.ReadString('\n')
	fmt.Printf("capture: stills attached at %s: %s", os.Args[3], first)
	_, _ = view.ReadString('\n')
	return 0
}
