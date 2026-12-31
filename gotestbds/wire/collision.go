package wire

import (
	"math"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

const (
	collisionComponent = "minecraft:collision_box"
	transformComponent = "minecraft:transformation"
)

// BlockCollision returns what a custom block in the given state collides with, in
// block-local space. A block without collision has no boxes.
//
// @param entry The block's definition as the server sent it.
// @param state The state the block is in.
// @returns the boxes, and false when the definition cannot be evaluated.
func BlockCollision(entry protocol.BlockEntry, state BlockState) ([]cube.BBox, bool) {
	collision, transform := map[string]any{}, map[string]any{}
	apply := func(from any) {
		comps, _ := asMap(from)
		if c, ok := asMap(comps[collisionComponent]); ok {
			collision = c
		}
		if t, ok := asMap(comps[transformComponent]); ok {
			transform = t
		}
	}
	apply(entry.Properties["components"])
	perms, _ := mapSlice(entry.Properties, "permutations")
	for _, p := range perms {
		perm, _ := asMap(p)
		comps, _ := asMap(perm["components"])
		if comps[collisionComponent] == nil && comps[transformComponent] == nil {
			continue
		}
		condition, _ := mapString(perm, "condition")
		holds, err := evalCondition(condition, state.Properties)
		if err != nil {
			return nil, false
		}
		// The last permutation that holds wins.
		if holds {
			apply(comps)
		}
	}

	if enabled, ok := mapBool(collision, "enabled"); ok && !enabled {
		return nil, true
	}
	if shape, _ := mapString(collision, "shape"); shape != "" {
		return nil, false // its boxes are in a voxel shape file
	}
	pixels, _ := mapSlice(collision, "boxes")
	boxes := make([]cube.BBox, 0, len(pixels))
	for _, p := range pixels {
		m, ok := asMap(p)
		if !ok {
			return nil, false
		}
		at := func(key string) float64 { v, _ := mapFloat32(m, key); return float64(v) / 16 }
		boxes = append(boxes, cube.Box(at("minX"), at("minY"), at("minZ"), at("maxX"), at("maxY"), at("maxZ")))
	}
	if len(boxes) == 0 {
		boxes = append(boxes, cube.Box(0, 0, 0, 1, 1, 1))
	}
	for i := range boxes {
		boxes[i] = transformBox(boxes[i], transform)
	}
	return boxes, true
}

// transformBox turns and moves a box like minecraft:transformation does. BDS
// turns around X, then Y, then Z, in quarter turns, and ignores the scale.
func transformBox(box cube.BBox, t map[string]any) cube.BBox {
	at := func(key string) float64 { v, _ := mapFloat32(t, key); return float64(v) }
	pivot := mgl64.Vec3{0.5 + at("RXP"), 0.5 + at("RYP"), 0.5 + at("RZP")}
	move := mgl64.Vec3{at("TX"), at("TY"), at("TZ")}
	corners := [2]mgl64.Vec3{box.Min(), box.Max()}
	for i, c := range corners {
		c = c.Sub(pivot)
		for axis, key := range []string{"RX", "RY", "RZ"} {
			a, b := (axis+1)%3, (axis+2)%3
			for range ((int(math.Round(at(key))) % 4) + 4) % 4 {
				c[a], c[b] = -c[b], c[a]
			}
		}
		corners[i] = c.Add(pivot).Add(move)
	}
	a, b := corners[0], corners[1]
	return cube.Box(a[0], a[1], a[2], b[0], b[1], b[2])
}
