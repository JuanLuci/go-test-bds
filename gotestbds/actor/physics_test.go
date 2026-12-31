package actor

import (
	"math"
	"testing"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	dfworld "github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl32"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/smell-of-curry/go-test-bds/gotestbds/mcmath/physics/movement"
	botworld "github.com/smell-of-curry/go-test-bds/gotestbds/world"
)

const physicsFloorY = 64

// newWalker returns an actor that stands on a floor of an add-on's block with
// this minecraft:friction, or of stone when it is 0.
func newWalker(t *testing.T, friction float32) *Actor {
	t.Helper()
	a := Config{Conn: navStubConn{pos: mgl32.Vec3{0.5, physicsFloorY + 1, 0.5}}}.New()
	a.State().Decode(playerSize)
	lay := func(pos cube.Pos) { a.world.SetBlock(pos, block.Stone{}) }
	if friction != 0 {
		const name = "fixture:slick"
		reg := dfworld.NewBlockRegistry()
		reg.RegisterBlockState(dfworld.BlockState{Name: name})
		reg.Finalize()
		reference, _ := reg.BlockByName(name, nil)
		rid, ok := reg.RuntimeIDToHash(reg.BlockRuntimeID(reference))
		if !ok {
			t.Fatal("reference hash missing")
		}
		a.world = botworld.NewWorld(true)
		a.world.SetCustomBlockDefinitions([]protocol.BlockEntry{{Name: name, Properties: map[string]any{
			"components": map[string]any{"minecraft:friction": map[string]any{"value": friction}},
		}}})
		lay = func(pos cube.Pos) { a.world.SetBlockRuntimeID(pos, rid, 0) }
	}
	ensureChunks(a.world, -2, 2, -2, 18)
	for x := -2; x <= 2; x++ {
		for z := -2; z <= 18; z++ {
			lay(cube.Pos{x, physicsFloorY, z})
		}
	}
	a.Tick()
	a.Tick()
	if !a.OnGround() {
		t.Fatalf("not on the ground at %v", a.Position())
	}
	return a
}

// TestMovesLikeOnBDS compares every tick with where BDS 1.26.71.1 put a player
// that did the same. It simulates players itself, and was set not to go by what
// the client says (server-authoritative-movement-strict).
func TestMovesLikeOnBDS(t *testing.T) {
	forward := movement.Input{Forward: true}
	for name, tc := range map[string]struct {
		friction float32
		input    movement.Input
		push     mgl64.Vec3
		path     [][2]float64 // height and distance after each tick
	}{
		"jump": {
			input: movement.Input{Jump: true},
			path: [][2]float64{{0.42, 0}, {0.7532, 0}, {1.0013, 0}, {1.1661, 0}, {1.2492, 0}, {1.2522, 0},
				{1.1768, 0}, {1.0244, 0}, {0.7967, 0}, {0.4952, 0}, {0.1213, 0}, {0, 0}},
		},
		"walk": {
			input: forward,
			path:  [][2]float64{{0, 0.098}, {0, 0.2495}, {0, 0.4302}, {0, 0.6269}, {0, 0.8323}, {0, 1.0424}},
		},
		"sneak": {
			input: movement.Input{Forward: true, Sneak: true},
			path:  [][2]float64{{0, 0.0294}, {0, 0.0749}, {0, 0.1291}, {0, 0.1881}, {0, 0.2497}, {0, 0.3127}},
		},
		"walk on an add-on block with friction 0.02": {
			friction: 0.02,
			input:    forward,
			path: [][2]float64{{0, 0.0225}, {0, 0.065}, {0, 0.1255}, {0, 0.2019}, {0, 0.2925}, {0, 0.3958},
				{0, 0.5104}, {0, 0.6351}, {0, 0.7688}, {0, 0.9105}, {0, 1.0594}, {0, 1.2146}},
		},
		// Yes, a rough block makes a player faster.
		"walk on an add-on block with friction 0.8": {
			friction: 0.8,
			input:    forward,
			path:     [][2]float64{{0, 2.646}, {0, 5.7736}, {0, 8.9888}, {0, 12.22}},
		},
		"applyKnockback": {
			push: mgl64.Vec3{0, 0.4, 0.4},
			path: [][2]float64{{0.4, 0.4}, {0.7136, 0.6184}, {0.9425, 0.8171}, {1.0885, 0.998}, {1.1531, 1.1626},
				{1.138, 1.3123}, {1.0449, 1.4486}, {0.8752, 1.5727}, {0.6305, 1.6855}, {0.3123, 1.7882},
				{0, 1.8817}, {0, 1.9668}, {0, 2.0132}, {0, 2.0385}, {0, 2.0524}, {0, 2.0599}, {0, 2.064}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := newWalker(t, tc.friction)
			start := a.Position()
			if _, err := a.StartHold(tc.input, len(tc.path)); err != nil {
				t.Fatal(err)
			}
			if tc.push != (mgl64.Vec3{}) {
				a.Push(a.CurrentTick()-1, tc.push)
			}
			for i, want := range tc.path {
				a.Tick()
				moved := a.Position().Sub(start)
				if math.Abs(moved[1]-want[0]) > 0.0002 || math.Abs(moved[2]-want[1]) > 0.0002 {
					t.Fatalf("tick %d: moved %v, the server had %v", i+1, moved, want)
				}
			}
		})
	}
}

// TestLatePushAndCorrection: the server's packets are about a tick that is over.
// The bot has to end up where it would be if they had come in time.
func TestLatePushAndCorrection(t *testing.T) {
	push := mgl64.Vec3{0, 0.6, 0.4}
	inTime := newWalker(t, 0)
	inTime.Push(inTime.CurrentTick()-1, push)
	late := newWalker(t, 0)
	corrected := newWalker(t, 0)
	pushed := late.CurrentTick() - 1
	var tick uint64
	var pos, vel mgl64.Vec3
	for i := range 30 {
		switch i {
		case 3:
			late.Push(pushed, push)
		case 5:
			tick, pos, vel = inTime.CurrentTick()-1, inTime.Position(), inTime.Velocity()
		case 7:
			corrected.Correct(tick, pos, vel, false)
		}
		inTime.Tick()
		late.Tick()
		corrected.Tick()
		if i >= 3 && !late.Position().ApproxEqual(inTime.Position()) {
			t.Fatalf("tick %d: pushed late the bot is at %v, in time at %v", i, late.Position(), inTime.Position())
		}
		if i >= 7 && !corrected.Position().ApproxEqual(inTime.Position()) {
			t.Fatalf("tick %d: corrected late the bot is at %v, want %v", i, corrected.Position(), inTime.Position())
		}
	}
}
