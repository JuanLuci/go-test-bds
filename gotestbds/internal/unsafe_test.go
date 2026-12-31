package internal

import (
	"testing"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// TestStackToItemWithBlockHash decodes a block item whose block ID is a hash, as
// BDS sends it by default, and one whose block ID is in the local table.
func TestStackToItemWithBlockHash(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	id, meta, ok := world.ItemRuntimeID(block.Glass{})
	if !ok {
		t.Fatal("glass is not registered")
	}
	for name, blockID := range map[string]int32{
		"hash":  -1839574651,
		"local": int32(world.BlockRuntimeID(block.Glass{})),
	} {
		stack := protocol.ItemStack{Count: 3, BlockRuntimeID: blockID}
		stack.NetworkID, stack.MetadataValue = id, uint32(meta)
		got := StackToItem(stack)
		if _, isGlass := got.Item().(block.Glass); !isGlass || got.Count() != 3 {
			t.Errorf("%s: got %v", name, got)
		}
		stack.BlockRuntimeID = 1839574651
		if _, isGlass := StackToItem(stack).Item().(block.Glass); !isGlass {
			t.Errorf("positive hash: got %v", StackToItem(stack))
		}
	}
}
