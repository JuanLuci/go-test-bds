package world

import (
	"slices"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/block/model"
	"github.com/df-mc/dragonfly/server/world"
)

// unknownBlockHash keeps UnknownBlock from colliding with a registered block.
var unknownBlockHash = block.NextHash()

// UnknownBlock stands in for a block whose runtime ID the bot cannot decode.
//
// Any server running an addon has blocks this registry has never heard of, and
// their runtime IDs resolve to nothing. Treating those as air is what makes a
// bot fall through a floor built out of them: it leaves the world seconds after
// joining, keeps falling because everything below is air too, and from then on
// every observation of where it is or what is around it is answered from the
// void.
//
// So an undecodable block is solid. The server's definition of an add-on's block
// says what it collides with and where it can be clicked. CollisionBoxes and
// Model have that when it could be read.
type UnknownBlock struct {
	// collision and selection are nil when the shape is not known. They are
	// pointers so that blocks can still be compared.
	collision, selection *[]cube.BBox
	// friction is the block's minecraft:friction, or nil when it has none.
	friction *float64
}

// defaultFriction is the minecraft:friction of a block that does not have one.
const defaultFriction = 0.4

// Friction returns how much velocity the block leaves whoever walks on it, which
// is what dragonfly calls friction. An add-on says how much the block takes.
func (b UnknownBlock) Friction() float64 {
	if b.friction == nil {
		return 1 - defaultFriction
	}
	return 1 - *b.friction
}

// CollisionBoxes returns what the block collides with, in block-local space, and
// whether that is known.
func (b UnknownBlock) CollisionBoxes() ([]cube.BBox, bool) {
	if b.collision == nil {
		return nil, false
	}
	return *b.collision, true
}

// EncodeBlock returns an identifier that reads as unknown in test output, so a
// failure caused by a block the bot could not decode says so.
//
// @returns the identifier and no properties.
func (UnknownBlock) EncodeBlock() (string, map[string]any) {
	return "gotestbds:unknown", nil
}

// Hash ...
func (UnknownBlock) Hash() (uint64, uint64) {
	return unknownBlockHash, 0
}

// Model returns what a click can hit, which is a full cube unless the server says
// otherwise. What the block collides with is in CollisionBoxes.
func (b UnknownBlock) Model() world.BlockModel {
	if b.selection == nil {
		return model.Solid{}
	}
	return boxModel{boxes: b.selection}
}

// Walkable returns the block with a model of what it collides with, for code that
// looks for a way past it.
func (b UnknownBlock) Walkable() world.Block {
	if b.collision == nil {
		return b
	}
	return walkableBlock{b}
}

type walkableBlock struct{ UnknownBlock }

// Model ...
func (b walkableBlock) Model() world.BlockModel { return boxModel{boxes: b.collision} }

type boxModel struct{ boxes *[]cube.BBox }

// BBox ...
func (m boxModel) BBox(cube.Pos, world.BlockSource) []cube.BBox { return *m.boxes }

// FaceSolid is only true for a full cube.
func (m boxModel) FaceSolid(cube.Pos, cube.Face, world.BlockSource) bool {
	return slices.Contains(*m.boxes, cube.Box(0, 0, 0, 1, 1, 1))
}
