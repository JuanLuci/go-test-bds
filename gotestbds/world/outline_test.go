package world

import (
	"fmt"
	"math"
	"testing"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// TestOutline has what a click of a player hit in the game.
func TestOutline(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	w := NewWorld(true)
	if boxes := w.Outline(cube.Pos{}, block.Fire{Type: block.NormalFire()}); len(boxes) != 0 {
		t.Errorf("a click goes through fire, got %v", boxes)
	}
	for _, tc := range []struct {
		name   string
		states map[string]any
		pos    cube.Pos
		want   string
	}{
		// The top and the front of the plants at these places are the ones of the game.
		{"short_grass", nil, cube.Pos{0, 64, 0}, "-0.083 -0.040 -0.017, 0.717 0.760 0.783"},
		{"poppy", nil, cube.Pos{0, 64, 0}, "-0.033 0.000 0.033, 0.517 0.600 0.583"},
		{"poppy", nil, cube.Pos{1, 64, 0}, "0.400 0.000 0.133, 0.950 0.600 0.683"},
		{"poppy", nil, cube.Pos{2, 64, 0}, "0.367 0.000 0.333, 0.917 0.600 0.883"},
		{"poppy", nil, cube.Pos{3, 64, 0}, "0.200 0.000 0.300, 0.750 0.600 0.850"},
		{"poppy", nil, cube.Pos{-20, 64, 5}, "-0.100 0.000 -0.100, 0.450 0.600 0.450"},
		{"torch", map[string]any{"torch_facing_direction": "top"}, cube.Pos{}, "0.400 0.000 0.400, 0.600 0.600 0.600"},
		{"lever", map[string]any{"lever_direction": "up_north_south", "open_bit": false}, cube.Pos{}, "0.250 0.000 0.250, 0.750 0.600 0.750"},
		{"wheat", map[string]any{"growth": int32(0)}, cube.Pos{}, "0.000 0.000 0.000, 1.000 0.143 1.000"},
		{"rail", map[string]any{"rail_direction": int32(0)}, cube.Pos{}, "0.000 0.000 0.000, 1.000 0.062 1.000"},
		{"ladder", map[string]any{"facing_direction": int32(3)}, cube.Pos{}, "0.000 0.000 0.000, 1.000 1.000 0.188"},
		{"snow_layer", map[string]any{"covered_bit": false, "height": int32(0)}, cube.Pos{}, "0.000 0.000 0.000, 1.000 0.125 1.000"},
		{"water", map[string]any{"liquid_depth": int32(0)}, cube.Pos{}, ""},
		{"undyed_shulker_box", nil, cube.Pos{}, "0.000 0.000 0.000, 1.000 1.000 1.000"},
		{"stone", nil, cube.Pos{}, "0.000 0.000 0.000, 1.000 1.000 1.000"},
	} {
		bl, ok := world.BlockByName("minecraft:"+tc.name, tc.states)
		if !ok {
			t.Errorf("no block %s %v", tc.name, tc.states)
			continue
		}
		var got string
		for _, box := range w.Outline(tc.pos, bl) {
			low, high := box.Min(), box.Max()
			got = fmt.Sprintf("%.3f %.3f %.3f, %.3f %.3f %.3f", low[0], low[1], low[2], high[0], high[1], high[2])
		}
		if got != tc.want {
			t.Errorf("%s %v at %v: got %q, want %q", tc.name, tc.states, tc.pos, got, tc.want)
		}
	}
}

// TestOutlinesAreUsable: every entry names blocks and states that exist.
func TestOutlinesAreUsable(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	used := map[string]bool{}
	for _, bl := range world.Blocks() {
		name, states := bl.EncodeBlock()
		o, ok := outlines()[name]
		if !ok {
			continue
		}
		used[name] = true
		for _, state := range o.By {
			if _, ok := states[state]; !ok {
				t.Errorf("%s has no state %s", name, state)
			}
		}
	}
	for name, o := range outlines() {
		if !used[name] {
			t.Errorf("no block %s", name)
		}
		for key, boxes := range o.Boxes {
			for _, b := range boxes {
				for axis := range 3 {
					if !(b[axis] < b[axis+3]) || math.Abs(b[axis]) > 1 || math.Abs(b[axis+3]) > 1 {
						t.Errorf("%s %q: bad box %v", name, key, b)
					}
				}
			}
		}
	}
}

// TestOutlineIntercept: a line can pass a block inside of its cube.
func TestOutlineIntercept(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	w := NewWorld(true)
	torch, _ := world.BlockByName("minecraft:torch", map[string]any{"torch_facing_direction": "top"})
	for height, want := range map[float64]bool{0.3: true, 0.7: false} {
		start := mgl64.Vec3{0.5, height, -2}
		hit, ok := w.OutlineIntercept(cube.Pos{}, torch, start, start.Add(mgl64.Vec3{0, 0, 5}))
		if ok != want {
			t.Errorf("at %v: hit %v, want %v", height, ok, want)
		} else if ok && (hit.Face() != cube.FaceNorth || math.Abs(hit.Position()[2]-0.4) > 1e-6) {
			t.Errorf("at %v: hit %v at %v", height, hit.Face(), hit.Position())
		}
	}
}
