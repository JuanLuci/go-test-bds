package wire

import (
	"math"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

const (
	collisionComponent = "minecraft:collision_box"
	selectionComponent = "minecraft:selection_box"
	transformComponent = "minecraft:transformation"
	frictionComponent  = "minecraft:friction"
)

// BlockCollision returns what a custom block in the given state collides with, in
// block-local space. A block without collision has no boxes.
//
// @param entry The block's definition as the server sent it.
// @param state The state the block is in.
// @returns the boxes, and false when the definition cannot be evaluated.
func BlockCollision(entry protocol.BlockEntry, state BlockState) ([]cube.BBox, bool) {
	collision, transform, ok := shapeComponents(entry, state, collisionComponent)
	if !ok {
		return nil, false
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

// BlockSelection returns the boxes of a custom block that a click can hit, in
// block-local space. There is one at most, and none for a block that clicks pass
// through.
//
// @param entry The block's definition as the server sent it.
// @param state The state the block is in.
// @returns the boxes, and false when the definition cannot be evaluated.
func BlockSelection(entry protocol.BlockEntry, state BlockState) ([]cube.BBox, bool) {
	selection, transform, ok := shapeComponents(entry, state, selectionComponent)
	if !ok {
		return nil, false
	}
	if enabled, ok := mapBool(selection, "enabled"); ok && !enabled {
		return nil, true
	}
	box := cube.Box(0, 0, 0, 1, 1, 1)
	if len(selection) != 0 {
		def := decodeSelectionBox(selection)
		at := func(axis int) (from, to float64) {
			return float64(def.Origin[axis]) / 16, float64(def.Origin[axis]+def.Size[axis]) / 16
		}
		x0, x1 := at(0)
		y0, y1 := at(1)
		z0, z1 := at(2)
		// Unlike a collision box, this one comes as the pack has it: around the
		// middle of the block, with X the other way round.
		box = cube.Box(0.5-x1, y0, 0.5+z0, 0.5-x0, y1, 0.5+z1)
	}
	return []cube.BBox{transformBox(box, transform)}, true
}

// BlockFriction returns the minecraft:friction of a custom block in the given
// state.
//
// @param entry The block's definition as the server sent it.
// @param state The state the block is in.
// @returns the friction, and false when the block has none of its own.
func BlockFriction(entry protocol.BlockEntry, state BlockState) (float64, bool) {
	friction, _, ok := shapeComponents(entry, state, frictionComponent)
	if !ok {
		return 0, false
	}
	value, ok := mapFloat32(friction, "value")
	return float64(value), ok
}

// shapeComponents returns a component and the transformation of a custom block in
// the given state, and false when a condition cannot be evaluated.
func shapeComponents(entry protocol.BlockEntry, state BlockState, name string) (shape, transform map[string]any, ok bool) {
	shape, transform = map[string]any{}, map[string]any{}
	apply := func(from any) {
		comps, _ := asMap(from)
		if c, ok := asMap(comps[name]); ok {
			shape = c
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
		if comps[name] == nil && comps[transformComponent] == nil {
			continue
		}
		condition, _ := mapString(perm, "condition")
		holds, err := evalCondition(condition, state.Properties)
		if err != nil {
			return nil, nil, false
		}
		// The last permutation that holds wins.
		if holds {
			apply(comps)
		}
	}
	return shape, transform, true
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
