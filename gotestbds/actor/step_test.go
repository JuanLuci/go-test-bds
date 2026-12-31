package actor

import (
	"testing"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	dfworld "github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/mcmath/physics/movement"
)

// playerSize is how large the server says a player is.
var playerSize = protocol.EntityMetadata{
	protocol.EntityDataKeyWidth:  float32(0.6),
	protocol.EntityDataKeyHeight: float32(1.8),
}

// TestNavigateOverSteps walks an actor over a row of blocks across its way.
func TestNavigateOverSteps(t *testing.T) {
	const floorY = 64
	for name, tc := range map[string]struct {
		rows  []dfworld.Block // one block on the floor per row, from z=4
		wall  bool            // a second block on top of each
		jumps bool
		fails bool
	}{
		"flat":     {},
		"slab":     {rows: []dfworld.Block{block.Slab{Block: block.Stone{}}}},
		"block":    {rows: []dfworld.Block{block.Stone{}}, jumps: true},
		"two high": {rows: []dfworld.Block{block.Stone{}}, wall: true, fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			a := Config{Conn: navStubConn{pos: mgl32.Vec3{0.5, floorY + 1, 0.5}}}.New()
			fillFlatFloor(a.World(), -2, 2, 0, floorY)
			for x := -2; x <= 2; x++ {
				for z := -2; z <= 12; z++ {
					a.World().SetBlock(cube.Pos{x, floorY, z}, block.Stone{})
				}
				for i, b := range tc.rows {
					a.World().SetBlock(cube.Pos{x, floorY + 1, 4 + i}, b)
					if tc.wall {
						a.World().SetBlock(cube.Pos{x, floorY + 2, 4 + i}, b)
					}
				}
			}
			h := &stepHandler{}
			a.Handle(h)
			a.State().Decode(playerSize)
			a.Navigate(cube.Pos{0, floorY + 1, 10})
			for i := 0; i < 200 && h.reached+h.stopped == 0; i++ {
				a.Tick()
			}
			if (h.reached == 0) != tc.fails || (h.jumps > 0) != tc.jumps {
				t.Fatalf("reached %d, stopped %d, jumps %d at %v: %s", h.reached, h.stopped, h.jumps, a.Position(), a.NavFailureDetail())
			}
		})
	}
}

type stepHandler struct {
	navReachCounter
	jumps int
}

func (h *stepHandler) HandleJump(*Context) { h.jumps++ }

// TestJumpTellsTheServer: the jump flags go out with the first position above
// the ground, not a tick before it.
func TestJumpTellsTheServer(t *testing.T) {
	a := Config{Conn: navStubConn{pos: mgl32.Vec3{0.5, 65, 0.5}}}.New()
	fillFlatFloor(a.World(), -2, 2, 0, 64)
	a.Tick() // starts to fall
	a.Tick()
	if !a.OnGround() {
		t.Fatalf("not on the ground at %v", a.Position())
	}
	a.MoveRawInput(movement.Input{Jump: true}, cube.Rotation{})
	if a.movementBitset.Load(packet.InputFlagStartJumping) {
		t.Fatal("told the server to jump before leaving the ground")
	}
	a.tickPhysics()
	if !a.movementBitset.Load(packet.InputFlagStartJumping) || a.Position().Y() <= 65 {
		t.Fatalf("no jump at %v", a.Position())
	}
	a.clearMovement()
	a.tickPhysics()
	if a.movementBitset.Load(packet.InputFlagStartJumping) {
		t.Fatal("started the same jump twice")
	}
}
