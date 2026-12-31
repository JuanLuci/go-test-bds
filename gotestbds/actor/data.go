package actor

import (
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/smell-of-curry/go-test-bds/gotestbds/entity"
	"github.com/smell-of-curry/go-test-bds/gotestbds/internal"
	"github.com/smell-of-curry/go-test-bds/gotestbds/inventory"
)

// actorData stores all Actor's data.
type actorData struct {
	heldSlot int
	inv      *inventory.Handle
	offhand  *inventory.Handle
	armor    *inventory.Armour
	ui       *inventory.Handle

	effectManager *entity.EffectManager

	// itemNames is the server's own list of items.
	itemNames internal.ItemNames

	breakingBlock bool
	breaking      world.Block
	breakingPos   cube.Pos
	breakingTick  int
	abortBreaking bool
	customMining  *customMiningState
	// brokenPos is where the server still has to be told to stop mining.
	brokenPos *cube.Pos

	chunkRadius   int
	loadingCenter cube.Pos

	lastForm     *Form
	lastSign     *Sign
	lastDialogue *Dialogue
	messages     *messageRing
	title        *titleState
	camera       *cameraState
	worldTime    *worldTimeState
	particles    *particleRing
	entityAnims  *entityAnimRing

	container *Container

	movementData
}
