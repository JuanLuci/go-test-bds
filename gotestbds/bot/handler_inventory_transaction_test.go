package bot

import (
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// TestInventoryTransaction has the packet that BDS sends when a script sets a
// slot: the change, and an action of another source that balances it.
func TestInventoryTransaction(t *testing.T) {
	b := NewBot(&floodConn{closed: make(chan struct{})}, nil)
	stack := func(network int32, id int32, count uint16) protocol.ItemInstance {
		return protocol.ItemInstance{StackNetworkID: id, Stack: protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: network}, Count: count}}
	}
	inv := b.a.Inventory()
	if err := inv.SetItem(1, stack(5, 1, 1)); err != nil {
		t.Fatal(err)
	}
	err := new(InventoryTransactionHandler).Handle(&packet.InventoryTransaction{Actions: []protocol.InventoryAction{
		{SourceType: protocol.InventoryActionSourceContainer, WindowID: protocol.Option(int8(protocol.WindowIDInventory)), InventorySlot: 0, NewItem: stack(7, 2, 3)},
		{SourceType: protocol.InventoryActionSourceCreative, InventorySlot: 1, OldItem: stack(7, 0, 3)},
	}}, b, b.a)
	if err != nil {
		t.Fatal(err)
	}
	if got := inv.RawStack(0); got.NetworkID != 7 || got.Count != 3 {
		t.Errorf("slot 0 has %+v, want the new item", got)
	}
	if got := inv.RawStack(1); got.NetworkID != 5 {
		t.Errorf("slot 1 has %+v, want it as it was", got)
	}
}
