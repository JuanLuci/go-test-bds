package physics

import (
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/block/model"
	"github.com/df-mc/dragonfly/server/world"
)

var fullCube = cube.Box(0, 0, 0, 1, 1, 1)

// wallHeight is how high walls reach for whoever walks into them.
const wallHeight = 1.5

// shapes holds the collision boxes of blocks that dragonfly has wrong, most of
// them as full cubes. A bot that stands on such a block would be inside the cube,
// fall through it and be corrected by the server on every tick. The heights were
// measured on BDS.
var shapes = func() map[string][]cube.BBox {
	flat := func(height float64) []cube.BBox { return []cube.BBox{cube.Box(0, 0, 0, 1, height, 1)} }
	post := func(margin, height float64) []cube.BBox {
		return []cube.BBox{cube.Box(margin, 0, margin, 1-margin, height, 1-margin)}
	}
	pot := func(floor float64) []cube.BBox {
		const wall = 0.125
		return append(flat(floor),
			cube.Box(0, floor, 0, 1, 1, wall), cube.Box(0, floor, 1-wall, 1, 1, 1),
			cube.Box(0, floor, wall, wall, 1, 1-wall), cube.Box(1-wall, floor, wall, 1, 1, 1-wall))
	}
	boxes := map[string][]cube.BBox{
		"mud":                        flat(0.875),
		"soul_sand":                  flat(0.875),
		"bell":                       flat(0.8125),
		"calibrated_sculk_sensor":    flat(0.5),
		"sculk_sensor":               flat(0.5),
		"sculk_shrieker":             flat(0.5),
		"turtle_egg":                 flat(0.45),
		"daylight_detector":          flat(0.375),
		"daylight_detector_inverted": flat(0.375),
		"powered_comparator":         flat(0.125),
		"powered_repeater":           flat(0.125),
		"unpowered_comparator":       flat(0.125),
		"unpowered_repeater":         flat(0.125),
		"brewing_stand":              append(flat(0.125), cube.Box(0.4375, 0.125, 0.4375, 0.5625, 0.875, 0.5625)),
		"conduit":                    post(0.25, 0.5),
		"heavy_core":                 post(0.25, 0.5),
		"flower_pot":                 post(0.3125, 0.375),
		"cauldron":                   pot(0.3125),
		"composter":                  pot(0.125),
		"hopper":                     pot(0.6875),
		"grindstone":                 flat(1),
	}
	out := make(map[string][]cube.BBox, len(boxes))
	for name, b := range boxes {
		out["minecraft:"+name] = b
	}
	return out
}()

// collisionBoxes returns what bl collides with, in block-local space.
func collisionBoxes(bl world.Block, pos cube.Pos, source world.BlockSource) []cube.BBox {
	if custom, ok := bl.(interface{ CollisionBoxes() ([]cube.BBox, bool) }); ok {
		if boxes, known := custom.CollisionBoxes(); known {
			return boxes
		}
	}
	name, _ := bl.EncodeBlock()
	if known, ok := shapes[name]; ok {
		return known
	}
	boxes := bl.Model().BBox(pos, source)
	if _, wall := bl.Model().(model.Wall); wall {
		for i, b := range boxes {
			low, high := b.Min(), b.Max()
			boxes[i] = cube.Box(low[0], low[1], low[2], high[0], wallHeight, high[2])
		}
	}
	return boxes
}
