package world

import (
	"math"
	"math/bits"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
)

// OutlineOffset returns how far the game moves a plant for the place where it is. It
// is the algorithm behind randomOffset in the block models of dragonfly, which keeps
// it to itself, with the height that some plants use as well.
//
// @param pos The place. Its height does not matter.
// @param side, down How far the plant can move to each side, and down.
// @returns the offset.
func OutlineOffset(pos cube.Pos, side, down float64) mgl64.Vec3 {
	v := int64(int32(pos.Z()))*116129781 ^ int64(int32(pos.X()))*3129871
	v = int64(int32(uint64(v*(v*42317861+11)) >> 16))
	seed := uint64(v) ^ 0x6A09E667F3BCC909
	s0, s1 := mixStafford13(seed), mixStafford13(seed+0x9E3779B97F4A7C15)
	// next returns one of 16 steps from 0 to 1, by xoroshiro128++.
	next := func() float64 {
		random := bits.RotateLeft64(s0+s1, 17) + s0
		s1 ^= s0
		s0 = bits.RotateLeft64(s0, 49) ^ s1 ^ (s1 << 21)
		s1 = bits.RotateLeft64(s1, 28)
		return math.Floor(float64(random>>40)/(1<<24)*16) / 15
	}
	x, y, z := next(), next(), next()
	return mgl64.Vec3{side * (2*x - 1), down * (y - 1), side * (2*z - 1)}
}

func mixStafford13(seed uint64) uint64 {
	seed = (seed ^ (seed >> 30)) * 0xBF58476D1CE4E5B9
	seed = (seed ^ (seed >> 27)) * 0x94D049BB133111EB
	return seed ^ (seed >> 31)
}
