package actor

import (
	"testing"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/entity"
	"github.com/smell-of-curry/go-test-bds/gotestbds/inventory"
)

// TestAttackHitsWhatTheActorSees: a block in front of an entity hides it.
func TestAttackHitsWhatTheActorSees(t *testing.T) {
	for _, tc := range []struct {
		name     string
		distance float64
		wall     bool
		hits     bool
	}{
		{"in view", 2.5, false, true},
		{"behind a block", 2.5, true, false},
		{"out of reach", 3.5, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, conn, _, pos, rid := customMiningFixture(t, nil)
			a.inv = inventory.NewHandle(36, protocol.WindowIDInventory, nil)
			a.world.SetBlock(pos, block.Air{})
			eye := a.EyePos()
			a.LookAt(eye.Add(mgl64.Vec3{1, 0, 0}))
			if tc.wall {
				a.world.SetBlockRuntimeID(cube.PosFromVec3(eye.Add(mgl64.Vec3{1.5, 0, 0})), rid, 0)
			}
			a.world.AddEntity(entity.NewEnt(eye.Add(mgl64.Vec3{tc.distance + 0.3, -1, 0}), protocol.EntityMetadata{}, 99, 99, "test:entity"))

			conn.written = nil
			err := a.Attack()
			attacks := 0
			for _, pk := range conn.written {
				if _, ok := pk.(*packet.InventoryTransaction); ok {
					attacks++
				}
			}
			if hit := err == nil && attacks == 1; hit != tc.hits {
				t.Errorf("hit = %v with %d attacks (%v), want %v", hit, attacks, err, tc.hits)
			}
		})
	}
}
