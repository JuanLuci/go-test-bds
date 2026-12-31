package metadata

import (
	"testing"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// TestPartialUpdateKeepsTheRest: BDS sends only the values that changed.
func TestPartialUpdateKeepsTheRest(t *testing.T) {
	first := protocol.EntityMetadata{
		protocol.EntityDataKeyFlags:   int64(0),
		protocol.EntityDataKeyWidth:   float32(3),
		protocol.EntityDataKeyHeight:  float32(4),
		protocol.EntityDataKeyVariant: int32(7),
	}
	first.SetFlag(protocol.EntityDataKeyFlags, protocol.EntityDataFlagSneaking)
	s := &State{}
	s.Decode(first)
	s.Decode(nil)
	s.Decode(protocol.EntityMetadata{protocol.EntityDataKeyInteractText: "Talk"})
	if want := cube.Box(-1.5, 0, -1.5, 1.5, 4, 1.5); s.Box() != want {
		t.Errorf("box %v, want %v", s.Box(), want)
	}
	if !s.Sneaking() || !s.hasVariant || s.variant != 7 {
		t.Errorf("sneaking %v, variant %v", s.Sneaking(), s.variant)
	}

	s.Decode(protocol.EntityMetadata{protocol.EntityDataKeyFlags: int64(0), protocol.EntityDataKeyHeight: float32(2)})
	if s.Sneaking() || s.Box().Height() != 2 || s.Box().Width() != 3 {
		t.Errorf("sneaking %v, box %v", s.Sneaking(), s.Box())
	}
}
