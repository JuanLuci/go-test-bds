package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/smell-of-curry/go-test-bds/gotestbds/env"
	"github.com/smell-of-curry/go-test-bds/gotestbds/instruction"
)

// maxWait bounds how long a tool lets the bot wait, below the limit after which
// common clients give up on a call.
const maxWait = 50 * time.Second

type target struct {
	Environment string `json:"environment" jsonschema:"name given to start_environment"`
}

type blockPos struct {
	X int `json:"x"`
	Y int `json:"y"`
	Z int `json:"z"`
}

type blockTarget struct {
	target
	Pos blockPos `json:"pos" jsonschema:"block coordinates"`
}

type slot struct {
	Inventory string `json:"inventory" jsonschema:"inventory, container (the block that is open), offhand, armour or ui"`
	Index     int    `json:"index" jsonschema:"slot number from 0; 0-8 of inventory are the hotbar"`
}

type startInput struct {
	Name       string            `json:"name" jsonschema:"new name, 1-32 letters, digits, - or _"`
	Packs      []string          `json:"packs,omitempty" jsonschema:"paths to pack folders, folders of packs, or .mcpack, .mcaddon and .zip files"`
	Properties map[string]string `json:"properties,omitempty" jsonschema:"extra server.properties entries, such as gamemode or level-seed"`
	Bot        string            `json:"bot,omitempty" jsonschema:"player name of the bot, TestBot by default"`
	Viewer     bool              `json:"viewer,omitempty" jsonschema:"also start a viewer, which screenshot needs; it renders in a browser, so leave it out unless pictures matter"`
}

type stopInput struct {
	target
	Keep bool `json:"keep,omitempty" jsonschema:"keep the world and logs; the name stays taken until the next stop"`
}

type commandInput struct {
	target
	Command string `json:"command" jsonschema:"one line, without a leading slash"`
}

type logInput struct {
	target
	Cursor int64 `json:"cursor,omitempty" jsonschema:"cursor from an earlier read_log or run_command; 0 is the start of the log"`
}

type formInput struct {
	target
	WaitMs int `json:"waitMs,omitempty" jsonschema:"wait up to this long for a form to open"`
}

type answerInput struct {
	target
	Button      string                `json:"button,omitempty" jsonschema:"press the menu or modal button with this text"`
	ButtonIndex *int                  `json:"buttonIndex,omitempty" jsonschema:"press the menu or modal button with this number, from 0"`
	Values      *[]instruction.Option `json:"values,omitempty" jsonschema:"fill in and submit a custom form; index is the element's place in the form, and elements left out keep their default"`
	Close       bool                  `json:"close,omitempty" jsonschema:"close the form without an answer"`
}

type moveInput struct {
	target
	From  slot `json:"from"`
	To    slot `json:"to"`
	Count int  `json:"count"`
}

type screenshotInput struct {
	target
	Label string `json:"label,omitempty" jsonschema:"used in the file name"`
}

type actionInput struct {
	target
	Action     string         `json:"action"`
	Parameters map[string]any `json:"parameters,omitempty"`
	TimeoutMs  int            `json:"timeoutMs,omitempty" jsonschema:"20000 by default"`
}

// environment is the part of env.Info that an agent can use.
type environment struct {
	Name       string     `json:"name"`
	Status     env.Status `json:"status"`
	Error      string     `json:"error,omitempty"`
	BDSVersion string     `json:"bdsVersion"`
	Bot        string     `json:"bot"`
	// BotStatus is online, connecting or lost. Only an online bot takes actions.
	BotStatus env.BotStatus `json:"botStatus"`
	World     string        `json:"world"`
	Log       string        `json:"log"`
}

func describe(i env.Info) environment {
	return environment{i.Name, i.Status, i.Error, i.BDSVersion, i.Bot, i.BotStatus, i.World, i.Logs.BDS}
}

type object = map[string]any

func (s *server) addTools(out *mcp.Server) {
	add(out, "start_environment", "Start a Bedrock server with a fresh world, the given packs and a bot that has joined it. Takes about 20 seconds, longer the first time because the server is downloaded. Errors from loading the packs are at the start of read_log.",
		func(ctx context.Context, in startInput) (any, error) {
			o := env.UpOptions{
				Name: in.Name, Packs: in.Packs, Bot: in.Bot, Timeout: bootTimeout,
				BDSVersion: s.options.BDSVersion, BDSDir: s.options.BDSDir,
				Viewer: in.Viewer, ViewerDir: s.options.ViewerDir,
			}
			if o.Bot == "" {
				o.Bot = "TestBot"
			}
			for _, key := range slices.Sorted(maps.Keys(in.Properties)) {
				p, err := env.ParseProperty(key + "=" + in.Properties[key])
				if err != nil {
					return nil, err
				}
				o.Properties = append(o.Properties, p)
			}
			info, err := s.envs.Up(ctx, o)
			if err != nil {
				return nil, err
			}
			return describe(info), nil
		})
	add(out, "stop_environment", "Stop an environment's server and bot, and delete its world and logs.",
		func(ctx context.Context, in stopInput) (any, error) {
			return object{"stopped": in.Environment}, s.envs.Down(ctx, in.Environment, in.Keep)
		})
	add(out, "list_environments", "List the environments on this machine, including those of other agents.",
		func(context.Context, struct{}) (any, error) {
			infos, err := s.envs.List()
			list := make([]environment, len(infos))
			for i, info := range infos {
				list[i] = describe(info)
			}
			return object{"environments": list}, err
		})
	add(out, "run_command", "Run a command in the server console and return what the server printed. What scripts do later, for example in answer to scriptevent, is in read_log from the returned cursor on.",
		func(ctx context.Context, in commandInput) (any, error) {
			return s.envs.Exec(ctx, in.Environment, in.Command)
		})
	add(out, "read_log", "Read the server log, which has script errors and console output, from a cursor on. Returns the cursor for the next call; more means that there is already more to read.",
		func(_ context.Context, in logInput) (any, error) {
			return s.envs.ReadLog(in.Environment, in.Cursor)
		})

	add(out, "get_state", "The bot's position, rotation, health, game mode, held slot and loaded chunks.",
		func(ctx context.Context, in target) (any, error) {
			return s.bot(ctx, in, "getState", nil)
		})
	add(out, "look_at_block", "Turn the bot towards a block and return the block as the bot sees it.",
		func(ctx context.Context, in blockTarget) (any, error) {
			block, err := s.bot(ctx, in.target, "getBlock", object{"pos": in.Pos})
			if err != nil {
				return nil, err
			}
			_, err = s.bot(ctx, in.target, "lookAtBlock", object{"pos": in.Pos})
			return object{"block": block}, err
		})
	add(out, "place_block", "Place the block in the bot's hand at a position within reach, against a block that is already there. Use run_command to give the bot a block, or to set one anywhere with setblock.",
		func(ctx context.Context, in blockTarget) (any, error) {
			_, err := s.bot(ctx, in.target, "placeBlock", object{"pos": in.Pos})
			return object{"sent": true}, err
		})
	add(out, "use_block", "Right-click a block within reach, with whatever the bot holds. Returns the form or container that opened; opened is null when neither did within a moment, and then run_command or read_log tell whether the click did something else. Fails while a form or container is still open.",
		func(ctx context.Context, in blockTarget) (any, error) {
			// BDS ignores a click on a block that the bot does not look at.
			if _, err := s.bot(ctx, in.target, "lookAtBlock", object{"pos": in.Pos}); err != nil {
				return nil, err
			}
			return s.useBlock(ctx, in)
		})
	add(out, "get_form", "The form that the bot has open, or null.",
		func(ctx context.Context, in formInput) (any, error) {
			if in.WaitMs <= 0 {
				form, err := s.bot(ctx, in.target, "getForm", nil)
				return object{"form": form}, err
			}
			wait := min(time.Duration(in.WaitMs)*time.Millisecond, maxWait)
			form, err := s.wait(ctx, in.target, "waitForForm", nil, wait)
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return object{"form": nil}, nil
			}
			return object{"form": form}, err
		})
	add(out, "answer_form", "Answer the open form in one way: button, buttonIndex, values or close.", s.answerForm)
	add(out, "get_inventory", "The bot's items, and those of the container it has open, or null. This is the bot's copy: BDS does not tell a client when a script changes the player's inventory, so check such a change with run_command.",
		func(ctx context.Context, in target) (any, error) {
			own, err := s.bot(ctx, in, "getInventory", nil)
			if err != nil {
				return nil, err
			}
			container, err := s.bot(ctx, in, "getContainer", nil)
			return object{"inventory": own, "container": container}, err
		})
	add(out, "move_items", "Move items between slots and wait for the server to accept or refuse it. Open the container first with use_block, and close it with bot_action closeContainer.",
		func(ctx context.Context, in moveInput) (any, error) {
			_, err := s.bot(ctx, in.target, "inventoryAction",
				object{"action": instruction.Move, "source": in.From, "destination": in.To, "count": in.Count})
			return object{"moved": in.Count}, err
		})
	add(out, "screenshot", "Take a picture of the bot and its surroundings and return the path of the image file. Needs an environment that was started with viewer.",
		func(ctx context.Context, in screenshotInput) (any, error) {
			picture, err := s.wait(ctx, in.target, "screenshot", object{"label": in.Label}, maxWait)
			if err != nil && strings.Contains(err.Error(), "no subscriber attached") {
				return nil, fmt.Errorf("environment %q has no viewer: start one with viewer set to true", in.Environment)
			}
			return picture, err
		})
	add(out, "bot_action", "Have the bot do anything else it can, such as walking, breaking a block, chatting or attacking. Positions are {x,y,z}. Actions and their parameters: "+actionList()+".",
		func(ctx context.Context, in actionInput) (any, error) {
			if err := checkAction(in.Action, in.Parameters); err != nil {
				return nil, err
			}
			data, err := s.wait(ctx, in.target, in.Action, in.Parameters, min(time.Duration(in.TimeoutMs)*time.Millisecond, maxWait))
			return object{"data": data}, err
		})
}

// openWait is how long use_block waits for something to open. An add-on answers
// a click from a script, some ticks later.
const openWait = 1500 * time.Millisecond

// container is the part of getContainer's data that use_block looks at.
type container struct {
	Pos   *blockPos `json:"pos"`
	Slots int       `json:"slots"`
}

// useBlock clicks a block and returns what opened.
func (s *server) useBlock(ctx context.Context, in blockTarget) (any, error) {
	// A player cannot click past an open screen. BDS ignores such a click, and
	// the old container would pass for the new one.
	name, screen, _, err := s.screen(ctx, in.target)
	if err != nil {
		return nil, err
	}
	switch name {
	case "form":
		return nil, errors.New("a form is open: answer or close it with answer_form first")
	case "container":
		var open container
		if err := json.Unmarshal(screen, &open); err != nil {
			return nil, err
		}
		where := "of an entity"
		if open.Pos != nil {
			where = fmt.Sprintf("at %d %d %d", open.Pos.X, open.Pos.Y, open.Pos.Z)
		}
		return nil, fmt.Errorf("the container %s is still open: close it with bot_action closeContainer first", where)
	}
	if _, err := s.bot(ctx, in.target, "interactWithBlock", object{"pos": in.Pos, "face": 1, "clickPos": [3]float64{0.5, 1, 0.5}}); err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(openWait); ; {
		name, screen, complete, err := s.screen(ctx, in.target)
		if err != nil {
			return nil, err
		}
		late := time.Now().After(deadline)
		if name != "" && (complete || late) {
			return object{"opened": name, name: screen}, nil
		}
		if late {
			return object{"opened": nil}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// screen returns what the bot has open: "form", "container" or "". A container
// is complete once the server has sent its content.
func (s *server) screen(ctx context.Context, t target) (name string, data json.RawMessage, complete bool, err error) {
	if data, err = s.bot(ctx, t, "getForm", nil); err != nil || !isNull(data) {
		return "form", data, true, err
	}
	if data, err = s.bot(ctx, t, "getContainer", nil); err != nil || isNull(data) {
		return "", nil, false, err
	}
	var open container
	err = json.Unmarshal(data, &open)
	return "container", data, open.Slots > 0, err
}

func isNull(data json.RawMessage) bool {
	return len(data) == 0 || string(data) == "null"
}

func (s *server) answerForm(ctx context.Context, in answerInput) (any, error) {
	type answer struct {
		action string
		params any
	}
	var answers []answer
	if in.Button != "" {
		answers = append(answers, answer{"clickFormButton", object{"text": in.Button}})
	}
	if in.ButtonIndex != nil {
		answers = append(answers, answer{"clickFormButton", object{"index": *in.ButtonIndex}})
	}
	if in.Values != nil {
		answers = append(answers, answer{"customFormRespond", object{"options": *in.Values}})
	}
	if in.Close {
		answers = append(answers, answer{"dismissForm", nil})
	}
	if len(answers) != 1 {
		return nil, errors.New("give exactly one of button, buttonIndex, values or close")
	}
	_, err := s.bot(ctx, in.target, answers[0].action, answers[0].params)
	return object{"sent": true}, err
}

func (s *server) bot(ctx context.Context, t target, action string, params any) (json.RawMessage, error) {
	return s.wait(ctx, t, action, params, 0)
}

// wait gives the instruction its own limit. Zero leaves it to the bot.
func (s *server) wait(ctx context.Context, t target, action string, params any, limit time.Duration) (json.RawMessage, error) {
	return s.envs.Instruct(ctx, t.Environment, action, params, limit)
}

// parameters names what each instruction takes, read from the struct that
// decodes it.
var parameters = func() map[string][]string {
	pull := instruction.DefaultPull(nil)
	all := map[string][]string{}
	for _, name := range pull.Names() {
		i, _ := pull.Instruction(name)
		all[name] = nil
		for _, field := range reflect.VisibleFields(reflect.TypeOf(i).Elem()) {
			if tag, _, _ := strings.Cut(field.Tag.Get("json"), ","); tag != "" && tag != "-" && tag != "_" {
				all[name] = append(all[name], tag)
			}
		}
	}
	return all
}()

func actionList() string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(parameters)) {
		out = append(out, name+"("+strings.Join(parameters[name], ", ")+")")
	}
	return strings.Join(out, ", ")
}

// checkAction catches what the bot would let pass: it ignores a parameter it
// does not know, so a misspelt position means 0, 0, 0.
func checkAction(action string, given map[string]any) error {
	known, ok := parameters[action]
	if !ok {
		return fmt.Errorf("unknown action %q: want one of %s", action, actionList())
	}
	for name := range given {
		if !slices.Contains(known, name) {
			return fmt.Errorf("%s has no parameter %q, only (%s)", action, name, strings.Join(known, ", "))
		}
	}
	return nil
}
