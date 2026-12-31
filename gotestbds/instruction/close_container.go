package instruction

import (
	"context"
	"fmt"

	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
	"github.com/smell-of-curry/go-test-bds/gotestbds/bot"
)

// CloseContainer closes the open container.
type CloseContainer struct{}

// Name ...
func (*CloseContainer) Name() string {
	return "closeContainer"
}

// Run ...
func (*CloseContainer) Run(_ context.Context, b *bot.Bot) error {
	return execute(b, func(a *actor.Actor) error {
		c, ok := a.CurrentContainer()
		if !ok {
			return fmt.Errorf("no container is open")
		}
		return c.Close()
	})
}
