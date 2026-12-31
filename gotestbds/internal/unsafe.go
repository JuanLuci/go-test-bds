package internal

import (
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// ItemNames maps the network IDs of items to their names, as the server numbered
// them. The numbers are its own: with an add-on loaded, and in another version,
// they mean other items than in the table that dragonfly brings along.
type ItemNames map[int32]string

// NewItemNames reads the list of items that the server sends in the join sequence.
func NewItemNames(items []protocol.ItemEntry) ItemNames {
	names := make(ItemNames, len(items))
	for _, entry := range items {
		names[int32(entry.RuntimeID)] = entry.Name
	}
	return names
}

// AddonItem stands in for an item that only the server knows. It has a name, and
// nothing that a tool, a food or a block would have.
type AddonItem struct{ name string }

// EncodeItem returns the item's identifier.
func (i AddonItem) EncodeItem() (name string, meta int16) { return i.name, 0 }

// StackToItem converts stack from network.
//
// Only the item's own ID counts. The block ID of a block item is a hash or an
// index into the server's palette, which an add-on's blocks shift.
func (names ItemNames) StackToItem(it protocol.ItemStack) item.Stack {
	name, known := names[it.NetworkID]
	if !known {
		return item.Stack{}
	}
	t, ok := world.ItemByName(name, int16(it.MetadataValue))
	if !ok {
		t = AddonItem{name}
	}
	//noinspection SpellCheckingInspection
	if nbter, ok := t.(world.NBTer); ok && len(it.NBTData) != 0 {
		t = nbter.DecodeNBT(it.NBTData).(world.Item)
	}
	s := item.NewStack(t, int(it.Count))
	return item.ReadNBT(it.NBTData, &s)
}
