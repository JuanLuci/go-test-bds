package bot

import (
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// TestScriptSelectsTheHeldSlot: BDS refuses clicks made with another slot.
func TestScriptSelectsTheHeldSlot(t *testing.T) {
	b, _ := newGameTypeBot(t, packet.GameTypeSurvival, packet.GameTypeSurvival)
	a := b.a
	for _, tc := range []struct {
		window, slot byte
		want         int
	}{
		{protocol.WindowIDInventory, 5, 5},
		{protocol.WindowIDOffHand, 1, 5},
		{protocol.WindowIDInventory, 9, 5},
		{protocol.WindowIDInventory, 0, 0},
	} {
		pk := &packet.MobEquipment{EntityRuntimeID: a.RuntimeID(), WindowID: tc.window, HotBarSlot: tc.slot}
		if err := (*MobEquipmentHandler)(nil).Handle(pk, b, a); err != nil {
			t.Fatal(err)
		}
		if a.HeldSlot() != tc.want {
			t.Errorf("slot %d in window %d: holds %d, want %d", tc.slot, tc.window, a.HeldSlot(), tc.want)
		}
	}
}
