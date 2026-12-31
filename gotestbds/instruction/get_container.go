package instruction

import (
	"context"

	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
	"github.com/smell-of-curry/go-test-bds/gotestbds/bot"
)

// containerJSON is the serializable shape of the open container.
type containerJSON struct {
	Type string `json:"type"`
	// Pos is absent for the container of an entity.
	Pos *Vec3JSON `json:"pos,omitempty"`
	// Slots is zero until the server has sent the content.
	Slots int                 `json:"slots"`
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
			out = &containerJSON{Type: c.TypeName(), Slots: c.Slots(), Items: collectInventoryItems(a, c.Inventory())}
			if at, ok := c.Block(); ok {
				out.Pos = &Vec3JSON{X: float64(at.X()), Y: float64(at.Y()), Z: float64(at.Z())}
			}
		}
		g.result = out
		return nil
	})
}

// Data returns the container payload (or null) from the last successful Run.
func (g *GetContainer) Data() any {
	return g.result
}
