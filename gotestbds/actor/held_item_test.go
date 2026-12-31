package actor

import (
	"testing"
	"time"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/item"
	dfworld "github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/smell-of-curry/go-test-bds/gotestbds/inventory"
)

type itemListConn struct {
	navStubConn
	items []protocol.ItemEntry
}

func (c itemListConn) GameData() minecraft.GameData {
	data := c.navStubConn.GameData()
	data.Items = c.items
	return data
}

// TestBreakTimeWithAddonItems: an add-on's item can have the number that a pickaxe
// has in dragonfly's table, and the pickaxe another one.
func TestBreakTimeWithAddonItems(t *testing.T) {
	pickaxe, _, ok := dfworld.ItemRuntimeID(item.Pickaxe{Tier: item.ToolTierIron})
	if !ok {
		t.Fatal("no iron pickaxe")
	}
	a := Config{
		Conn: itemListConn{navStubConn{pos: mgl32.Vec3{0.5, 65, 0.5}}, []protocol.ItemEntry{
			{Name: "example:helmet", RuntimeID: int16(pickaxe)},
			{Name: "minecraft:iron_pickaxe", RuntimeID: 31000},
		}},
		Inventory: inventory.NewHandle(36, 0, nil),
		Offhand:   inventory.NewHandle(1, 0, nil),
		Armour:    inventory.NewArmour(nil),
	}.New()
	fillFlatFloor(a.World(), -2, 2, 0, 64)
	a.Tick()
	a.Tick()
	pos := cube.Pos{1, 64, 0}
	if _, stone := a.World().Block(pos).(block.Stone); !stone || !a.OnGround() {
		t.Fatal("setup: want to stand on stone")
	}
	for _, tc := range []struct {
		name string
		id   int32
		want time.Duration
	}{
		{"hand", 0, 7500 * time.Millisecond},
		{"add-on item", pickaxe, 7500 * time.Millisecond},
		{"iron pickaxe", 31000, 400 * time.Millisecond},
	} {
		if err := a.Inventory().SetItem(a.HeldSlot(), protocol.ItemInstance{
			Stack: protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: tc.id}, Count: 1},
		}); err != nil {
			t.Fatal(err)
		}
		if got := a.BreakTime(pos); got != tc.want {
			t.Errorf("%s: %v to break stone, want %v", tc.name, got, tc.want)
		}
	}
}
