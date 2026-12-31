package instruction

import (
	"context"

	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
	"github.com/smell-of-curry/go-test-bds/gotestbds/bot"
)

// containerJSON is the serializable shape of the open container.
type containerJSON struct {
	Type  string              `json:"type"`
	Items []inventoryItemJSON `json:"items"`
}

// GetContainer returns the slots of the container the bot has open, or null when none is open.
type GetContainer struct {
	result any
}

// Name returns the instruction name.
func (*GetContainer) Name() string {
	return "getContainer"
}

// Run collects the filled slots of the open container.
func (g *GetContainer) Run(_ context.Context, b *bot.Bot) error {
	return execute(b, func(a *actor.Actor) error {
		// A nil pointer still encodes as "data": null.
		var out *containerJSON
		if c, ok := a.CurrentContainer(); ok {
			out = &containerJSON{Type: c.TypeName(), Items: collectInventoryItems(a, c.Inventory())}
		}
		g.result = out
		return nil
	})
}

// Data returns the container payload (or null) from the last successful Run.
func (g *GetContainer) Data() any {
	return g.result
}
