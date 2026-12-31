package actor

import (
	"testing"
)

// TestSelectionBox: the bot aims at the part of an add-on's block
// that can be selected, and cannot reach a block that has none.
func TestSelectionBox(t *testing.T) {
	selection := func(enabled uint8, origin, size [3]float32) map[string]any {
		return map[string]any{"minecraft:selection_box": map[string]any{
			"enabled": enabled,
			"origin":  []any{origin[0], origin[1], origin[2]},
			"size":    []any{size[0], size[1], size[2]},
		}}
	}
	// A post of 6 pixels in the middle of the block, below its centre.
	a, _, _, pos, _ := customMiningFixture(t, selection(1, [3]float32{-1, 0, -1}, [3]float32{2, 6, 2}))
	if _, target, _ := a.BlockFromViewDirection(); target == pos {
		t.Fatal("the centre of the block is above the post")
	}
	a.LookAtBlock(pos)
	if _, target, _ := a.BlockFromViewDirection(); target != pos {
		t.Fatalf("looks at %v, not at the post at %v", target, pos)
	}
	if _, _, _, at := posFromRotation(6, a.Rotation(), a.EyePos(), a.world); at[1]-pos.Vec3()[1] > 0.376 {
		t.Fatalf("aims at %v, above the post", at)
	}

	a, _, _, pos, _ = customMiningFixture(t, selection(0, [3]float32{-8, 0, -8}, [3]float32{16, 16, 16}))
	if _, err := a.AbleToInteractWithBlock(a.world.Block(pos), pos); err == nil {
		t.Fatal("reached a block that cannot be selected")
	}
}
