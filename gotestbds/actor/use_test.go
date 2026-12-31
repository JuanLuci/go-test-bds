package actor

import (
	"slices"
	"testing"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/entity"
	"github.com/smell-of-curry/go-test-bds/gotestbds/inventory"
)

// TestUseClicksLikeAPlayer checks what one press of the use button sends. The
// cases and their results are from the same add-on in the real game.
func TestUseClicksLikeAPlayer(t *testing.T) {
	const blockClick, airUse, entityClick = "block", "air", "entity"
	names := []string{"test:plain", "test:on_block", "fixture:rotating_block", "minecraft:stick"}
	items := []protocol.ItemEntry{{Name: "test:plain"}, {Name: "test:on_block", Data: map[string]any{
		"components": map[string]any{"minecraft:publisher_on_use_on": map[string]any{"autoSucceedOnClient": byte(1)}},
	}}}
	for _, tc := range []struct {
		name       string
		held       string
		distance   float64 // of the block; 0 for none
		interacts  bool    // the block has onPlayerInteract
		entity     float64 // distance of the entity; 0 for none
		buttonText string
		want       []string
	}{
		{"nothing in reach", "test:plain", 0, false, 0, "", []string{airUse}},
		{"block out of reach", "test:plain", 5.6, false, 0, "", []string{airUse}},
		{"block, then the item", "test:plain", 2, false, 0, "", []string{blockClick, airUse}},
		{"vanilla item", "minecraft:stick", 2, false, 0, "", []string{blockClick, airUse}},
		{"item with onUseOn", "test:on_block", 2, false, 0, "", []string{blockClick}},
		{"block with onPlayerInteract", "test:plain", 2, true, 0, "", []string{blockClick}},
		{"item that places a block", "fixture:rotating_block", 2, false, 0, "", []string{blockClick}},
		{"empty hand", "", 2, false, 0, "", []string{blockClick}},
		{"entity with an interaction", "test:plain", 0, false, 2, "Talk", []string{entityClick}},
		{"entity without one", "test:plain", 0, false, 2, "", []string{entityClick, airUse}},
		{"entity out of reach", "test:plain", 0, false, 3.6, "", []string{airUse}},
		{"entity behind a block", "test:on_block", 1, false, 2.5, "", []string{blockClick}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			components := map[string]any{"minecraft:custom_components": map[string]any{"hasPlayerInteract": byte(0)}}
			if tc.interacts {
				components["minecraft:custom_components"] = map[string]any{"hasPlayerInteract": byte(1)}
			}
			a, conn, _, pos, rid := customMiningFixture(t, components)
			a.inv = inventory.NewHandle(36, protocol.WindowIDInventory, nil)
			a.world.SetBlock(pos, block.Air{})
			eye := a.EyePos()
			a.LookAt(eye.Add(mgl64.Vec3{1, 0, 0}))
			if tc.distance > 0 {
				at := eye.Add(mgl64.Vec3{tc.distance + 0.5, 0, 0})
				a.world.SetBlockRuntimeID(cube.PosFromVec3(at), rid, 0)
			}
			if tc.entity > 0 {
				a.world.AddEntity(entity.NewEnt(eye.Add(mgl64.Vec3{tc.entity + 0.3, -1, 0}), protocol.EntityMetadata{}, 99, 99, "test:entity"))
			}
			a.clicks = newClickTakers([]protocol.BlockEntry{{Name: "fixture:rotating_block", Properties: map[string]any{"components": components}}}, items)
			a.itemNames = map[int32]string{}
			for i, name := range names {
				a.itemNames[int32(i+1)] = name
			}
			if tc.held != "" {
				stack := protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: int32(slices.Index(names, tc.held) + 1)}, Count: 1}
				if err := a.Inventory().SetItem(a.heldSlot, protocol.ItemInstance{StackNetworkID: 1, Stack: stack}); err != nil {
					t.Fatal(err)
				}
			}
			a.State().Decode(protocol.EntityMetadata{protocol.EntityDataKeyInteractText: tc.buttonText})

			conn.written = nil
			if err := a.Use(); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				a.SendMovement()
			}
			var got []string
			for _, pk := range conn.written {
				switch pk := pk.(type) {
				case *packet.InventoryTransaction:
					got = append(got, entityClick)
				case *packet.PlayerAuthInput:
					if action, ok := pk.ItemInteractionData.Value(); !ok {
						continue
					} else if action.ActionType == protocol.UseItemActionClickBlock {
						got = append(got, blockClick)
					} else {
						got = append(got, airUse)
					}
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("sent %v, want %v", got, tc.want)
			}
		})
	}
}

// TestClickKeepsThePointOnTheFace: scripts see the point as faceLocation.
func TestClickKeepsThePointOnTheFace(t *testing.T) {
	a, conn, _, pos, _ := customMiningFixture(t, nil)
	a.inv = inventory.NewHandle(36, protocol.WindowIDInventory, nil)
	if err := a.UseItemOnBlock(pos, 0, mgl64.Vec3{}); err != nil {
		t.Fatal(err)
	}
	conn.written = nil
	a.SendMovement()
	action, ok := lookAuthInput(t, conn).ItemInteractionData.Value()
	if !ok || action.ClickedPosition[0] != 0 {
		t.Fatalf("clicked at %v, want x = 0 on the west face", action.ClickedPosition)
	}
}
