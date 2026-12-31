package bot

import (
	"errors"
	"fmt"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
)

// InventoryTransactionHandler takes over the slots that the server changed by
// itself. BDS sends this, and no InventorySlot, when a script changes a player's
// inventory container.
type InventoryTransactionHandler struct{}

// Handle ...
func (*InventoryTransactionHandler) Handle(p packet.Packet, b *Bot, a *actor.Actor) error {
	var errs []error
	for _, action := range p.(*packet.InventoryTransaction).Actions {
		// The other sources are the far side of the change, such as "out of nowhere".
		id, ok := action.WindowID.Value()
		if action.SourceType != protocol.InventoryActionSourceContainer || !ok {
			continue
		}
		inv := b.invByID(uint32(id))
		if inv == nil {
			errs = append(errs, fmt.Errorf("unknown windowID %d", id))
			continue
		}
		errs = append(errs, inv.SetItem(int(action.InventorySlot), action.NewItem))
	}
	return errors.Join(errs...)
}
