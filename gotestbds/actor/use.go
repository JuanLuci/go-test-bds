package actor

import (
	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/block/cube/trace"
	"github.com/df-mc/dragonfly/server/item"
	w "github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl32"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/entity"
	"github.com/smell-of-curry/go-test-bds/gotestbds/wire"
	"github.com/smell-of-curry/go-test-bds/gotestbds/world"
)

// How far along its view a player clicks, measured in the real game.
const (
	blockReach  = 5.0
	entityReach = 3.0
	// In creative the server accepts entities as far as this too.
	creativeEntityReach = 5.0
)

// Use presses the use button once, as a player does. It clicks the entity or the
// block the Actor looks at. If neither the target nor the item takes that click,
// or if there is no target, it uses the held item in the air.
//
// Only the server knows whether an entity takes the click. Call HoverEntity some
// ticks before Use to have its answer.
func (a *Actor) Use() error {
	if ent, ok := a.targetedEntity(); ok {
		if err := a.UseItemOnEntity(ent); err != nil {
			return err
		}
		if a.State().InteractText() != "" || a.heldItemName() == "" {
			return nil
		}
		return a.UseItem()
	}
	pos, bl, ok := a.targetedBlock()
	if !ok {
		return a.UseItem()
	}
	if err := a.UseItemOnBlock(pos, cube.FaceUp, mgl64.Vec3{}); err != nil {
		return err
	}
	if a.heldItemName() == "" || a.takesBlockClick(pos, bl) {
		return nil
	}
	return a.UseItem()
}

// HoverEntity tells the server which entity the Actor looks at. The server
// answers with the text of its interaction button, see State.InteractText. It
// reports false if there is nothing new to tell.
func (a *Actor) HoverEntity() (bool, error) {
	ent, ok := a.targetedEntity()
	if !ok || ent.RuntimeID() == a.hoveredEntity {
		return false, nil
	}
	a.hoveredEntity = ent.RuntimeID()
	point := mgl32.Vec3{}
	if hit, ok := a.entityHit(ent); ok {
		point = mgl32.Vec3{float32(hit[0]), float32(hit[1]), float32(hit[2])}
	}
	return true, a.conn.WritePacket(&packet.Interact{
		ActionType:            packet.InteractActionMouseOverEntity,
		TargetEntityRuntimeID: ent.RuntimeID(),
		Position:              protocol.Option(point),
	})
}

// targetedEntity returns the entity that a click hits. A block in front hides it.
func (a *Actor) targetedEntity() (world.Entity, bool) {
	eye := a.EyePos()
	nearest := entityReach
	if a.Gamemode() == 1 {
		nearest = creativeEntityReach
	}
	if hit, _, _, ok := a.blockHit(); ok {
		nearest = min(nearest, hit.Sub(eye).Len())
	}
	var target world.Entity
	for ent := range a.world.Entities() {
		if _, isItem := ent.(*entity.Item); isItem || ent.RuntimeID() == a.RuntimeID() {
			continue
		}
		if hit, ok := a.entityHit(ent); ok && hit.Sub(eye).Len() <= nearest {
			nearest, target = hit.Sub(eye).Len(), ent
		}
	}
	return target, target != nil
}

// entityHit returns where the view of the Actor enters the box of ent.
func (a *Actor) entityHit(ent world.Entity) (mgl64.Vec3, bool) {
	eye := a.EyePos()
	hit, ok := trace.BBoxIntercept(ent.State().Box().Translate(ent.Position()), eye, eye.Add(a.Rotation().Vec3().Mul(creativeEntityReach)))
	if !ok {
		return mgl64.Vec3{}, false
	}
	return hit.Position(), true
}

// targetedBlock returns the block that a click hits.
func (a *Actor) targetedBlock() (cube.Pos, w.Block, bool) {
	_, pos, bl, ok := a.blockHit()
	return pos, bl, ok
}

func (a *Actor) blockHit() (mgl64.Vec3, cube.Pos, w.Block, bool) {
	eye := a.EyePos()
	bl, pos, _, _ := posFromRotation(6, a.Rotation(), eye, a.world)
	hit, ok := trace.BlockIntercept(pos, a.world, bl, eye, eye.Add(a.Rotation().Vec3().Mul(blockReach)))
	if !ok {
		return mgl64.Vec3{}, pos, bl, false
	}
	return hit.Position(), pos, bl, true
}

// takesBlockClick reports whether bl, at pos, or the held item takes a click on
// bl. The item is not used in the air then.
func (a *Actor) takesBlockClick(pos cube.Pos, bl w.Block) bool {
	if a.clicks == nil {
		a.clicks = newClickTakers(a.conn.GameData().CustomBlocks, a.conn.GameData().Items)
	}
	runtimeID, _ := a.world.NetworkBlockRuntimeID(pos, 0)
	name, _, _ := a.world.ResolveNetworkBlockState(runtimeID)
	_, activatable := bl.(block.Activatable)
	if !a.Sneaking() && (activatable || a.clicks.blocks[name]) {
		return true
	}
	held, _ := w.ItemByName(a.heldItemName(), 0)
	_, placeable := held.(w.Block)
	_, usable := held.(item.UsableOnBlock)
	return placeable || usable || a.clicks.items[a.heldItemName()]
}

// heldItemName names the held item. HeldItem mistakes an item of an add-on for
// another one.
func (a *Actor) heldItemName() string {
	held, _ := a.Inventory().ItemInstance(a.heldSlot)
	return a.ItemStackName(held.Stack)
}

// clickTakers holds the names of the add-on blocks and the items that take a
// click on a block, as the server describes them to a client.
type clickTakers struct {
	blocks, items map[string]bool
}

func newClickTakers(blocks []protocol.BlockEntry, items []protocol.ItemEntry) *clickTakers {
	t := &clickTakers{blocks: map[string]bool{}, items: map[string]bool{}}
	for _, entry := range blocks {
		// The item of an add-on block places it.
		t.items[entry.Name] = true
		components, _ := entry.Properties["components"].(map[string]any)
		custom, _ := components["minecraft:custom_components"].(map[string]any)
		_, table := components["minecraft:crafting_table"]
		_, container := components["minecraft:block_entity"]
		t.blocks[entry.Name] = custom["hasPlayerInteract"] == byte(1) || table || container
	}
	for _, entry := range items {
		components := wire.DecodeItemEntry(entry).Components
		// Set for an item with a custom component that has onUseOn.
		useOn, _ := components["minecraft:publisher_on_use_on"].(map[string]any)
		_, block := components["minecraft:block_placer"]
		_, spawns := components["minecraft:entity_placer"]
		if useOn["autoSucceedOnClient"] == byte(1) || block || spawns {
			t.items[entry.Name] = true
		}
	}
	return t
}
