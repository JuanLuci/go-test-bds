package wire

import (
	"testing"

	dfworld "github.com/df-mc/dragonfly/server/world"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

func TestCanonicalBlockHashMatchesPinnedRegistry(t *testing.T) {
	reg := dfworld.NewBlockRegistry()
	states := []dfworld.BlockState{
		{Name: "fixture:multi", Properties: map[string]any{"fixture:open": uint8(1), "fixture:direction": "west", "fixture:level": int32(12)}},
		{Name: "fixture:empty"},
	}
	for _, state := range states {
		reg.RegisterBlockState(state)
	}
	reg.Finalize()
	for _, state := range states {
		b, ok := reg.BlockByName(state.Name, state.Properties)
		if !ok {
			t.Fatal("missing reference block")
		}
		expected, ok := reg.RuntimeIDToHash(reg.BlockRuntimeID(b))
		if !ok {
			t.Fatal("missing reference hash")
		}
		got, ok := blockStateNetworkHash(state.Name, state.Properties)
		if !ok || got != expected {
			t.Fatalf("state %s hash %#x, expected %#x", state.Name, got, expected)
		}
	}
}

func TestUnknownOrUnsupportedStateIsNotInvented(t *testing.T) {
	const trait = "minecraft:sixteen_way_rotation"
	r := NewBlockStateRegistry([]protocol.BlockEntry{
		{Name: "fixture:rotating_label_without_state"},
		{Name: "fixture:invalid", Properties: map[string]any{"properties": []any{map[string]any{"name": "fixture:unsupported", "enum": []any{float64(1)}}}}},
	})
	id, _ := blockStateNetworkHash("fixture:rotating_label_without_state", map[string]any{trait: int32(7)})
	if _, known, _ := r.Lookup(id); known {
		t.Fatal("state guessed from a block name without a wire declaration")
	}
	if r.Count() != 1 {
		t.Fatalf("unsupported declaration became a false known state; count %d", r.Count())
	}
}

// TestTraitOrderFollowsTheReceivedList covers servers that list the same traits
// in a different order. The Windows indexes were measured on a Windows server
// with block-network-ids-are-hashes=false; its list order is inferred from them.
func TestTraitOrderFollowsTheReceivedList(t *testing.T) {
	direction := map[string]any{"name": "minecraft:placement_direction", "enabled_states": map[string]any{"cardinal_direction": uint8(1)}}
	position := map[string]any{"name": "minecraft:placement_position", "enabled_states": map[string]any{"vertical_half": uint8(1)}}
	for name, test := range map[string]struct {
		traits []any
		want   map[int][2]string
	}{
		"linux":   {[]any{position, direction}, map[int][2]string{1: {"south", "top"}, 4: {"north", "bottom"}}},
		"windows": {[]any{direction, position}, map[int][2]string{1: {"west", "bottom"}, 4: {"south", "top"}}},
	} {
		t.Run(name, func(t *testing.T) {
			states, ok := BlockStates(protocol.BlockEntry{Name: "fixture:mixed", Properties: map[string]any{
				"traits":     test.traits,
				"properties": []any{map[string]any{"name": "fixture:lit", "enum": []any{uint8(0), uint8(1)}}},
			}})
			if !ok || len(states) != 16 {
				t.Fatalf("got %d states (%v), want 16", len(states), ok)
			}
			for index, want := range test.want {
				got := states[index].Properties
				if got["minecraft:cardinal_direction"] != want[0] || got["minecraft:vertical_half"] != want[1] || got["fixture:lit"] != false {
					t.Errorf("index %d is %v, want %v unlit", index, got, want)
				}
			}
		})
	}
}
