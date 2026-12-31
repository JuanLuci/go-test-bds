package physics

import (
	"math"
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
		c := &Computer{Gravity: 0.08, Drag: 0.02}
		pos, vel, onGround := mgl64.Vec3{0.5, 2, 0.5}, mgl64.Vec3{}, false
		for range 60 {
			m := c.TickMovement(playerBox(), pos, vel, onGround, Walk{}, oneBlock{tc.block})
			pos, vel, onGround = m.Position(), m.Velocity(), m.OnGround()
		}
		if !mgl64.FloatEqualThreshold(pos[1], tc.height, 0.01) {
			t.Errorf("%T: stands at %v, want %v", tc.block, pos[1], tc.height)
		}
	}
}

// lowBlock is an add-on's block without grip, on top of a block with it.
type lowBlock struct {
	block.Stone
	height float64
}

func (lowBlock) Friction() float64 { return 0.98 }
func (b lowBlock) CollisionBoxes() ([]cube.BBox, bool) {
	return []cube.BBox{cube.Box(0, 0, 0, 1, b.height, 1)}, true
}

type lowBlocks float64

func (l lowBlocks) Block(pos cube.Pos) world.Block {
	switch pos[1] {
	case 0:
		return lowBlock{height: float64(l)}
	case -1:
		return block.Stone{}
	}
	return block.Air{}
}

// TestFrictionOfLowBlocks: BDS lets a player slip on a block from two pixels up.
func TestFrictionOfLowBlocks(t *testing.T) {
	for pixels, first := range map[float64]float64{1: 0.098, 2: 0.0225, 4: 0.0225, 8: 0.0225, 12: 0.0225, 16: 0.0225} {
		c := &Computer{Gravity: 0.08, Drag: 0.02}
		pos := mgl64.Vec3{0.5, pixels / 16, 0.5}
		m := c.TickMovement(playerBox(), pos, mgl64.Vec3{0, -0.0784}, true, Walk{Direction: mgl64.Vec2{0, 1}, Speed: 0.1}, lowBlocks(pixels/16))
		if moved := m.Position()[2] - pos[2]; math.Abs(moved-first) > 0.0001 {
			t.Errorf("%v pixels: moved %v in the first tick, want %v", pixels, moved, first)
		}
	}
}
