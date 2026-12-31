package physics

import (
	"testing"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// oneBlock is a world of air with a single block at the origin.
type oneBlock struct{ block world.Block }

func (o oneBlock) Block(pos cube.Pos) world.Block {
	if pos == (cube.Pos{}) {
		return o.block
	}
	return block.Air{}
}

// TestStandingHeight drops a player onto blocks that are not one block high. The
// heights are the ones at which BDS lets a player stand.
func TestStandingHeight(t *testing.T) {
	for _, tc := range []struct {
		block  world.Block
		height float64
	}{
		{block.Stone{}, 1},
		{block.Mud{}, 0.875},
		{block.SoulSand{}, 0.875},
		{block.Hopper{}, 0.6875},
		{block.Composter{}, 0.125},
		{block.BrewingStand{}, 0.875},
		{block.WoodFence{Wood: block.OakWood()}, 1.5},
		{block.Wall{Block: block.Cobblestone{}, Post: true}, 1.5},
	} {
		c := &Computer{Gravity: 0.08, Drag: 0.02, DragBeforeGravity: true}
		pos, vel := mgl64.Vec3{0.5, 2, 0.5}, mgl64.Vec3{}
		for range 60 {
			m := c.TickMovement(playerBox(), pos, vel, cube.Rotation{}, oneBlock{tc.block})
			pos, vel = m.Position(), m.Velocity()
		}
		if !mgl64.FloatEqualThreshold(pos[1], tc.height, 0.01) {
			t.Errorf("%T: stands at %v, want %v", tc.block, pos[1], tc.height)
		}
	}
}
