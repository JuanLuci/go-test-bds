package actor

import (
	"fmt"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	w "github.com/df-mc/dragonfly/server/world"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/internal"
	"github.com/smell-of-curry/go-test-bds/gotestbds/inventory"
	"github.com/smell-of-curry/go-test-bds/gotestbds/world"
)

// Container contains all information related to external container.
type Container struct {
	pk            *packet.ContainerOpen
	bl            w.Block
	containerType byte
	handle        *inventory.Handle
	slots         int

	closed       bool
	actionWriter inventory.ActionWriter
	conn         Conn
	itemNames    internal.ItemNames
}

// NewContainerFromPacket ...
func NewContainerFromPacket(pk *packet.ContainerOpen, actionWriter inventory.ActionWriter, conn Conn, names internal.ItemNames) *Container {
	return &Container{
		itemNames:     names,
		pk:            pk,
		containerType: pk.ContainerType,
		actionWriter:  actionWriter,
		conn:          conn,
	}
}

// Source ...
func (c *Container) Source(w *world.World) (any, error) {
	ent, ok := w.Entity(uint64(c.pk.ContainerEntityUniqueID))
	if ok {
		return ent, nil
	}
	if c.pk.ContainerEntityUniqueID != -1 {
		return nil, fmt.Errorf("unknown source")
	}

	return w.Block(c.Position()), nil
}

// Inventory ...
func (c *Container) Inventory() *inventory.Handle {
	if c.handle == nil {
		c.handle = inventory.NewHandle(c.inventorySizeByType(int(c.containerType)), uint32(c.pk.WindowID), c.actionWriter).WithSlotContainer(c.slotContainer).WithItemNames(c.itemNames)
	}
	return c.handle
}

// SetSlots records how many slots the server sent for the container.
func (c *Container) SetSlots(slots int) {
	c.slots = slots
}

// Slots returns how many slots the server sent, zero before it did. Inventory
// may be larger: it is made before the size is known.
func (c *Container) Slots() int {
	return c.slots
}

// Block returns the position of the block the container belongs to, and false
// when it belongs to an entity.
func (c *Container) Block() (cube.Pos, bool) {
	return c.Position(), c.pk.ContainerEntityUniqueID == -1
}

// Close ...
func (c *Container) Close() error {
	if c.closed {
		return fmt.Errorf("container already closed")
	}
	c.closed = true
	return c.conn.WritePacket(&packet.ContainerClose{
		WindowID:      byte(c.Inventory().ID()),
		ContainerType: c.containerType,
	})
}

// inventorySizeByType returns inventory size by type.
func (c *Container) inventorySizeByType(invType int) int {
	switch invType {
	case protocol.ContainerTypeBrewingStand, protocol.ContainerTypeHopper:
		return 5
	case protocol.ContainerTypeContainer:
		if chest, ok := c.bl.(block.Chest); ok && !chest.Paired() {
			return 27
		}
		// Custom block entities share this type and may hold any slot count.
		return 54
	case protocol.ContainerTypeFurnace, protocol.ContainerTypeBlastFurnace, protocol.ContainerTypeSmoker:
		return 3
	default:
		return 54
	}
}

// slotContainer maps a slot to the container enum used in stack requests.
func (c *Container) slotContainer(slot int) byte {
	furnace := func(ingredient byte) byte {
		switch slot {
		case 0:
			return ingredient
		case 1:
			return protocol.ContainerFurnaceFuel
		}
		return protocol.ContainerFurnaceResult
	}
	switch int(c.containerType) {
	case protocol.ContainerTypeFurnace:
		return furnace(protocol.ContainerFurnaceIngredient)
	case protocol.ContainerTypeBlastFurnace:
		return furnace(protocol.ContainerBlastFurnaceIngredient)
	case protocol.ContainerTypeSmoker:
		return furnace(protocol.ContainerSmokerIngredient)
	}
	return protocol.ContainerLevelEntity
}

// Position returns position on the container.
func (c *Container) Position() cube.Pos {
	pos := c.pk.ContainerPosition
	return cube.Pos{int(pos[0]), int(pos[1]), int(pos[2])}
}

// TypeName returns a stable string for the open container kind.
//
// @returns a lowercase name such as "chest", or "container" when unknown.
func (c *Container) TypeName() string {
	switch int(c.containerType) {
	case protocol.ContainerTypeContainer:
		return "chest"
	case protocol.ContainerTypeHopper:
		return "hopper"
	case protocol.ContainerTypeFurnace:
		return "furnace"
	case protocol.ContainerTypeBlastFurnace:
		return "blast_furnace"
	case protocol.ContainerTypeSmoker:
		return "smoker"
	case protocol.ContainerTypeBrewingStand:
		return "brewing_stand"
	case protocol.ContainerTypeWorkbench:
		return "workbench"
	case protocol.ContainerTypeAnvil:
		return "anvil"
	case protocol.ContainerTypeEnchantment:
		return "enchantment"
	default:
		return "container"
	}
}
