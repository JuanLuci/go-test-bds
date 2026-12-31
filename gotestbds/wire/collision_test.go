package wire

import (
	"math"
	"slices"
	"testing"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// box is a collision box as BDS sends it, in pixels.
func box(x0, y0, z0, x1, y1, z1 float32) map[string]any {
	return map[string]any{"minX": x0, "minY": y0, "minZ": z0, "maxX": x1, "maxY": y1, "maxZ": z1}
}

func collision(enabled uint8, boxes ...any) map[string]any {
	return map[string]any{"enabled": enabled, "boxes": boxes, "shape": "", "useVoxelShapes": uint8(0)}
}

// TestBlockCollision checks shapes against what BDS did with the same block: the
// height at which a player rests on it, and on which sides of it.
func TestBlockCollision(t *testing.T) {
	full := cube.Box(0, 0, 0, 1, 1, 1)
	side := collision(1, box(12, 0, 0, 16, 10, 16))
	turned := func(transform map[string]any) map[string]any {
		return map[string]any{collisionComponent: side, transformComponent: transform}
	}
	for name, tc := range map[string]struct {
		components any
		want       []cube.BBox
	}{
		"no component":      {map[string]any{}, []cube.BBox{full}},
		"true":              {map[string]any{collisionComponent: collision(1)}, []cube.BBox{full}},
		"false":             {map[string]any{collisionComponent: collision(0)}, nil},
		"higher than 1":     {map[string]any{collisionComponent: collision(1, box(0, 0, 0, 16, 24, 16))}, []cube.BBox{cube.Box(0, 0, 0, 1, 1.5, 1)}},
		"two boxes":         {map[string]any{collisionComponent: collision(1, box(0, 0, 0, 16, 4, 16), box(0, 4, 0, 16, 12, 4))}, []cube.BBox{cube.Box(0, 0, 0, 1, 0.25, 1), cube.Box(0, 0.25, 0, 1, 0.75, 0.25)}},
		"quarter turn":      {turned(map[string]any{"RY": int32(1)}), []cube.BBox{cube.Box(0, 0, 0, 1, 0.625, 0.25)}},
		"half turn":         {turned(map[string]any{"RY": int32(2)}), []cube.BBox{cube.Box(0, 0, 0, 0.25, 0.625, 1)}},
		"turn back":         {turned(map[string]any{"RY": int32(-1)}), []cube.BBox{cube.Box(0, 0, 0.75, 1, 0.625, 1)}},
		"Y before Z":        {turned(map[string]any{"RY": int32(1), "RZ": int32(1)}), []cube.BBox{cube.Box(0.375, 0, 0, 1, 1, 0.25)}},
		"moved":             {turned(map[string]any{"TY": float32(0.25)}), []cube.BBox{cube.Box(0.75, 0.25, 0, 1, 0.875, 1)}},
		"scale is not used": {turned(map[string]any{"SY": float32(0.5)}), []cube.BBox{cube.Box(0.75, 0, 0, 1, 0.625, 1)}},
	} {
		entry := protocol.BlockEntry{Properties: map[string]any{"components": tc.components}}
		got, ok := BlockCollision(entry, BlockState{})
		if !ok || !slices.EqualFunc(got, tc.want, func(a, b cube.BBox) bool {
			return a.Min().ApproxEqual(b.Min()) && a.Max().ApproxEqual(b.Max())
		}) {
			t.Errorf("%s: got %v, %v, want %v", name, got, ok, tc.want)
		}
	}
	voxel := collision(1)
	voxel["shape"] = "example:lamp"
	entry := protocol.BlockEntry{Properties: map[string]any{"components": map[string]any{collisionComponent: voxel}}}
	if got, ok := BlockCollision(entry, BlockState{}); ok {
		t.Errorf("a voxel shape is not supported, got %v", got)
	}
}

// TestBlockCollisionPermutations: of the permutations that hold, the last wins.
func TestBlockCollisionPermutations(t *testing.T) {
	perm := func(condition string, c map[string]any) any {
		return map[string]any{"condition": condition, "components": map[string]any{collisionComponent: c}}
	}
	entry := protocol.BlockEntry{Properties: map[string]any{
		"components": map[string]any{collisionComponent: collision(0)},
		"permutations": []any{
			perm("q.block_state('a:h') == 1", collision(1, box(0, 0, 0, 16, 4, 16))),
			perm("query.block_state('a:h') >= 2 && !q.block_state('a:on')", collision(1, box(0, 0, 0, 16, 12, 16))),
			perm("q.block_state('a:k') == 'b' && q.block_state('a:on') == true", collision(1)),
		},
	}}
	for _, tc := range []struct {
		height int32
		on     bool
		kind   string
		want   float64
	}{
		{0, false, "a", 0}, {1, false, "b", 0.25}, {1, true, "b", 1}, {2, false, "a", 0.75}, {2, true, "a", 0},
	} {
		got, ok := BlockCollision(entry, BlockState{Properties: map[string]any{"a:h": tc.height, "a:on": tc.on, "a:k": tc.kind}})
		top := 0.0
		for _, b := range got {
			top = max(top, b.Max()[1])
		}
		if !ok || top != tc.want {
			t.Errorf("%+v: got %v, %v", tc, got, ok)
		}
	}
	if _, ok := BlockCollision(entry, BlockState{}); ok {
		t.Error("a condition on a missing state was evaluated")
	}
}

// TestBlockFriction reads a definition as BDS sends it.
func TestBlockFriction(t *testing.T) {
	friction := func(value float32) map[string]any {
		return map[string]any{frictionComponent: map[string]any{"value": value}}
	}
	entry := protocol.BlockEntry{Properties: map[string]any{
		"components": friction(0.02),
		"permutations": []any{
			map[string]any{"condition": "query.block_state('a:rough') == 1", "components": friction(0.8)},
		},
	}}
	for rough, want := range map[int32]float64{0: 0.02, 1: 0.8} {
		got, ok := BlockFriction(entry, BlockState{Properties: map[string]any{"a:rough": rough}})
		if !ok || math.Abs(got-want) > 1e-6 {
			t.Errorf("a:rough %d: got %v, %v, want %v", rough, got, ok, want)
		}
	}
	if got, ok := BlockFriction(protocol.BlockEntry{}, BlockState{}); ok {
		t.Errorf("a block without the component has friction %v", got)
	}
}

func TestEvalCondition(t *testing.T) {
	states := map[string]any{"a:n": int32(3), "a:b": uint8(1), "a:s": "x"}
	for condition, want := range map[string]bool{
		"q.block_state('a:n') > 2.5f":                                   true,
		"q.block_state('a:n') - 1 * 2 == 1":                             true,
		"(q.block_state('a:n') - 1) * 2 == 4":                           true,
		"!(q.block_state('a:b')) || q.block_state('a:s') != 'x'":        false,
		"q.block_state('a:s') == 'y' || q.block_state('a:n') == 3 && 1": true,
		"Query.Block_State('a:b');":                                     true,
		"-1 < 0":                                                        true,
	} {
		if got, err := evalCondition(condition, states); err != nil || got != want {
			t.Errorf("%s: got %v, %v", condition, got, err)
		}
	}
	for _, condition := range []string{"", "q.is_baby", "q.block_state('a:n') ? 1 : 0", "(1", "1 1", "'a' < 1", "q.block_state(", "@"} {
		if got, err := evalCondition(condition, states); err == nil {
			t.Errorf("%q: got %v, want an error", condition, got)
		}
	}
}
