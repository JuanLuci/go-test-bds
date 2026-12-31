package actor

import (
	"slices"
	"testing"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/smell-of-curry/go-test-bds/gotestbds/inventory"
)

// TestVanillaMiningLetsGo: the server goes on mining at a place until it is told to
// stop, so without the last action it breaks the next block that appears there.
func TestVanillaMiningLetsGo(t *testing.T) {
	const (
		start = protocol.PlayerActionStartBreak
		stop  = protocol.PlayerActionStopBreak
		abort = protocol.PlayerActionAbortBreak
	)
	mine := func(t *testing.T, act func(a *Actor, tick int, pos cube.Pos)) ([]int32, *miningTestHandler) {
		conn := &lookRecordingConn{navStubConn: navStubConn{pos: mgl32.Vec3{10, 65, 20}}}
		a := Config{
			Conn:      conn,
			Inventory: inventory.NewHandle(36, 0, nil),
			Offhand:   inventory.NewHandle(1, 0, nil),
			Armour:    inventory.NewArmour(nil),
		}.New()
		handler := &miningTestHandler{}
		a.Handle(handler)
		a.SetGamemode(0)
		// Dirt takes 15 ticks by hand on the ground, and the bot stands on nothing here.
		pos := cube.PosFromVec3(a.EyePos()).Add(cube.Pos{2, 0, 0})
		ensureChunks(a.World(), pos.X()-4, pos.X()+4, pos.Z()-4, pos.Z()+4)
		a.World().SetBlock(pos, block.Dirt{})
		a.LookAt(pos.Vec3Centre())
		if _, err := a.StartBreakingBlock(pos); err != nil {
			t.Fatal(err)
		}
		var sent []int32
		for tick := range 200 {
			if act != nil {
				act(a, tick, pos)
			}
			conn.written = nil
			a.SendMovement()
			actions, _ := lookAuthInput(t, conn).BlockActions.Value()
			for _, action := range actions {
				if action.BlockPos != posToProtocol(pos) {
					t.Fatalf("tick %d: action at %v, want %v", tick, action.BlockPos, pos)
				}
				if action.Action != protocol.PlayerActionContinueDestroyBlock {
					sent = append(sent, action.Action)
				}
			}
		}
		if a.BreakingBlock() {
			t.Error("still mining")
		}
		return sent, handler
	}

	t.Run("mined", func(t *testing.T) {
		sent, handler := mine(t, nil)
		if want := []int32{start, stop, abort}; !slices.Equal(sent, want) {
			t.Errorf("sent %v, want %v", sent, want)
		}
		if handler.broken != 1 || handler.aborted != 0 {
			t.Errorf("%d broken and %d aborted, want 1 and 0", handler.broken, handler.aborted)
		}
	})
	t.Run("the server is faster", func(t *testing.T) {
		sent, handler := mine(t, func(a *Actor, tick int, pos cube.Pos) {
			if tick == 5 {
				a.World().SetBlock(pos, block.Air{})
			}
		})
		if want := []int32{start, abort}; !slices.Equal(sent, want) {
			t.Errorf("sent %v, want %v", sent, want)
		}
		if handler.broken != 1 || handler.aborted != 0 {
			t.Errorf("%d broken and %d aborted, want 1 and 0", handler.broken, handler.aborted)
		}
	})
	t.Run("aborted", func(t *testing.T) {
		sent, handler := mine(t, func(a *Actor, tick int, _ cube.Pos) {
			if tick == 5 {
				a.AbortBreaking()
			}
		})
		if want := []int32{start, abort}; !slices.Equal(sent, want) {
			t.Errorf("sent %v, want %v", sent, want)
		}
		if handler.broken != 0 || handler.aborted != 1 {
			t.Errorf("%d broken and %d aborted, want 0 and 1", handler.broken, handler.aborted)
		}
	})
}
