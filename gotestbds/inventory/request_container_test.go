package inventory

import (
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

func TestRequestContainer(t *testing.T) {
	player := NewHandle(36, protocol.ContainerInventory, nil)
	if got := player.slotInfo(0).Container.ContainerID; got != protocol.ContainerHotBar {
		t.Fatalf("slot 0: got container %d, want hotbar", got)
	}
	if got := player.slotInfo(9).Container.ContainerID; got != protocol.ContainerInventory {
		t.Fatalf("slot 9: got container %d, want inventory", got)
	}

	// A window ID must never leak into the request as a container.
	chest := NewHandle(54, 3, nil).WithSlotContainer(func(int) byte { return protocol.ContainerLevelEntity })
	if got := chest.slotInfo(20).Container.ContainerID; got != protocol.ContainerLevelEntity {
		t.Fatalf("chest: got container %d, want level entity", got)
	}
}
