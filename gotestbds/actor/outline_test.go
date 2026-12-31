package actor

import (
	"strings"
	"testing"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	dfworld "github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// TestBlocksWithoutCollisionAreInReach: a player breaks a plant and pulls a lever,
// though neither is in the way of anyone.
func TestBlocksWithoutCollisionAreInReach(t *testing.T) {
	for name, tc := range map[string]struct {
		block dfworld.Block
		at    mgl64.Vec3
		want  string
	}{
		"short grass": {block.ShortGrass{}, mgl64.Vec3{2, 0, 0}, ""},
		"wheat":       {block.WheatSeeds{}, mgl64.Vec3{2, 0, 0}, ""},
		"torch":       {block.Torch{Facing: cube.FaceDown}, mgl64.Vec3{2, 0, 0}, ""},
		"lever":       {block.Lever{Facing: cube.FaceUp}, mgl64.Vec3{2, 0, 0}, ""},
		"far grass":   {block.ShortGrass{}, mgl64.Vec3{8, 0, 0}, "too far away"},
		"air":         {block.Air{}, mgl64.Vec3{2, 0, 0}, "no block"},
		"water":       {block.Water{Still: true, Depth: 8}, mgl64.Vec3{2, 0, 0}, "no block"},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := newLookActor(t)
			a.SetGamemode(0)
			pos := cube.PosFromVec3(a.EyePos().Add(tc.at))
			ensureChunks(a.world, pos.X()-12, pos.X()+4, pos.Z()-4, pos.Z()+4)
			a.world.SetBlock(pos, tc.block)
			_, err := a.AbleToInteractWithBlock(a.world.Block(pos), pos)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("got error %v, want %q", err, tc.want)
			}
		})
	}
}

// TestClickStopsAtTheOutline: a click hits the plant or the lever in front of a wall,
// and goes on to the wall where it passes over them.
func TestClickStopsAtTheOutline(t *testing.T) {
	for name, tc := range map[string]struct {
		block  dfworld.Block
		height float64
		hits   bool
	}{
		"lever":            {block.Lever{Facing: cube.FaceUp}, 0.3, true},
		"torch":            {block.Torch{Facing: cube.FaceDown}, 0.5, true},
		"over the torch":   {block.Torch{Facing: cube.FaceDown}, 0.7, false},
		"young wheat":      {block.WheatSeeds{}, 0.1, true},
		"over young wheat": {block.WheatSeeds{}, 0.3, false},
		"water":            {block.Water{Still: true, Depth: 8}, 0.5, false},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := newLookActor(t)
			eye := a.EyePos()
			pos := cube.PosFromVec3(eye.Add(mgl64.Vec3{2, 0, 0}))
			ensureChunks(a.world, pos.X()-12, pos.X()+4, pos.Z()-4, pos.Z()+4)
			wall := pos.Side(cube.FaceEast)
			a.world.SetBlock(pos, tc.block)
			a.world.SetBlock(wall, block.Stone{})
			a.LookAt(pos.Vec3().Add(mgl64.Vec3{0.5, tc.height, 0.5}))
			want := wall
			if tc.hits {
				want = pos
			}
			if _, got, _ := a.BlockFromViewDirection(); got != want {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}
