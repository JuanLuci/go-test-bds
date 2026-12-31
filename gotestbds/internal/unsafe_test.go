package internal

import (
	"testing"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// TestStackToItemGoesByTheServersNumbers gives items the numbers that dragonfly
// has for others, as happens with an add-on loaded.
func TestStackToItemGoesByTheServersNumbers(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	local := func(i world.Item) int32 {
		id, _, ok := world.ItemRuntimeID(i)
		if !ok {
			t.Fatalf("%T is not registered", i)
		}
		return id
	}
	shrub, glass := local(block.DeadBush{}), local(block.Glass{})
	names := NewItemNames([]protocol.ItemEntry{
		{Name: "example:helmet", RuntimeID: int16(shrub)},
		{Name: "minecraft:iron_pickaxe", RuntimeID: int16(glass)},
		{Name: "minecraft:glass", RuntimeID: 31000},
	})
	for _, tc := range []struct {
		id, block int32
		want      string
	}{
		{id: shrub, want: "example:helmet"},
		{id: glass, want: "minecraft:iron_pickaxe"},
		{id: 31000, block: -1839574651, want: "minecraft:glass"},
		// An index into the server's palette, which has another block there.
		{id: 31000, block: int32(world.BlockRuntimeID(block.Stone{})), want: "minecraft:glass"},
	} {
		stack := protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: tc.id}, BlockRuntimeID: tc.block, Count: 3}
		got := names.StackToItem(stack)
		if name, _ := got.Item().EncodeItem(); name != tc.want || got.Count() != 3 {
			t.Errorf("ID %d with block %d is %v, want %s", tc.id, tc.block, got, tc.want)
		}
	}
	if _, tool := names.StackToItem(protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: glass}, Count: 1}).Item().(item.Pickaxe); !tool {
		t.Error("the pickaxe is not a pickaxe")
	}
	if got := names.StackToItem(protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: 5}, Count: 1}); !got.Empty() {
		t.Errorf("an ID that the server never listed is %v", got)
	}
}
