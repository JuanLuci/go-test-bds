package instruction

import (
	"context"
	"time"

	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
	"github.com/smell-of-curry/go-test-bds/gotestbds/bot"
)

// hoverWait is how long the server gets to say whether an entity can be
// interacted with. A player looks at an entity at least as long before clicking.
const hoverWait = 300 * time.Millisecond

// Interact presses the use button once, as a player does. It clicks the block or
// entity the bot looks at. If nothing takes that click, or nothing is in reach, it
// uses the held item in the air.
type Interact struct{}

// Name is the name of the instruction.
func (*Interact) Name() string {
	return "interact"
}

// Run is the function that runs the instruction.
func (*Interact) Run(ctx context.Context, b *bot.Bot) error {
	var asked bool
	if err := execute(b, func(a *actor.Actor) (err error) {
		asked, err = a.HoverEntity()
		return err
	}); err != nil {
		return err
	}
	if asked {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(hoverWait):
		}
	}
	return execute(b, (*actor.Actor).Use)
}
