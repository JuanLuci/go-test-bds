package physics

import (
	"math"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type Movement struct {
	pos, vel           mgl64.Vec3
	onGround, collided bool
}

// OnGround returns whether the entity is on the ground.
func (m *Movement) OnGround() bool {
	return m.onGround
}

// Collided returns whether something was in the way of the horizontal movement.
func (m *Movement) Collided() bool {
	return m.collided
}

// Position returns the position as a result of the Movement as an mgl64.Vec3.
func (m *Movement) Position() mgl64.Vec3 {
	return m.pos
}

// Velocity returns the velocity after the Movement as an mgl64.Vec3. The next
// Movement starts with it.
func (m *Movement) Velocity() mgl64.Vec3 {
	return m.vel
}

// Walk is what an entity that walks does to get ahead.
type Walk struct {
	// Direction is where it goes on the X and Z axes. Its length is 1 at most.
	Direction mgl64.Vec2
	// Speed is the movement attribute. Only the ground uses it.
	Speed float64
}

const (
	defaultSlipperiness = 0.6
	// horizontalDrag is what is left of the horizontal velocity after a tick in
	// the air. The ground takes more, by its slipperiness.
	horizontalDrag = 0.91
	// inputDrag is how much of the input counts.
	inputDrag = 0.98
	// airSpeed is what an entity accelerates by in the air.
	airSpeed = 0.02
	// frictionDepth is how far below the feet the block is that slows them. On BDS
	// a block two pixels high does, and through one of a single pixel the block
	// below it.
	frictionDepth = 0.1
	// stepHeight is how high a player gets without a jump, such as onto a slab.
	stepHeight = 0.5625
)

// Computer moves an entity the way BDS and the client move a player: the walk
// adds to the velocity, the entity moves by it, and only then do gravity and
// friction change it. The server simulates the same steps and pulls the player
// towards its own result, so a different order shows as a wrong path.
type Computer struct {
	Gravity, Drag float64
}

// TickMovement computes one tick.
//
// @param onGround Whether the entity was on the ground after the last tick.
// @returns where it is afterwards, and with what velocity.
func (c *Computer) TickMovement(box cube.BBox, pos, vel mgl64.Vec3, onGround bool, walk Walk, source world.BlockSource) *Movement {
	if !finiteVec(pos) {
		// A poisoned position makes every collision bound garbage; freeze
		// rather than sweep the world (run 35: a NaN reached the mover and
		// the tick loop spun in Block() at y=-152M until SIGKILL).
		return &Movement{pos: pos, onGround: onGround}
	}
	friction, acceleration := horizontalDrag, airSpeed
	if onGround {
		friction *= slipperiness(source, pos)
		// The less grip, the slower a player gets going.
		acceleration = walk.Speed * math.Pow(horizontalDrag*defaultSlipperiness/friction, 3)
	}
	vel[0] += walk.Direction[0] * inputDrag * acceleration
	vel[2] += walk.Direction[1] * inputDrag * acceleration

	vel = clampVel(vel)
	m := move(source, box, pos, vel, onGround)
	m.vel[1] = (m.vel[1] - c.Gravity) * (1 - c.Drag)
	m.vel[0] *= friction
	m.vel[2] *= friction
	return m
}

// slipperiness returns how much horizontal velocity the ground leaves.
func slipperiness(source world.BlockSource, pos mgl64.Vec3) float64 {
	below := cube.PosFromVec3(pos.Sub(mgl64.Vec3{0, frictionDepth}))
	if f, ok := source.Block(below).(interface{ Friction() float64 }); ok {
		return f.Friction()
	}
	return defaultSlipperiness
}

// move moves an entity by its velocity, over a step if one is in the way.
func move(source world.BlockSource, box cube.BBox, pos, vel mgl64.Vec3, wasOnGround bool) *Movement {
	delta, after, onGround := CheckCollision(source, box, pos, vel)
	m := &Movement{pos: pos.Add(delta), vel: after, onGround: onGround, collided: after[0] != vel[0] || after[2] != vel[2]}
	if !m.collided || !wasOnGround && !onGround {
		return m
	}
	up, _, _ := CheckCollision(source, box, pos, mgl64.Vec3{0, stepHeight})
	raised := pos.Add(up)
	over, stepped, _ := CheckCollision(source, box, raised, mgl64.Vec3{vel[0], 0, vel[2]})
	if math.Hypot(over[0], over[2]) < math.Hypot(delta[0], delta[2])+0.001 {
		return m
	}
	down, _, landed := CheckCollision(source, box, raised.Add(over), mgl64.Vec3{0, min(vel[1], 0) - up[1]})
	return &Movement{
		pos: raised.Add(over).Add(down), vel: stepped, onGround: landed,
		collided: stepped[0] != vel[0] || stepped[2] != vel[2],
	}
}

// CheckCollision limits collision.
func CheckCollision(source world.BlockSource, box cube.BBox, pos, vel mgl64.Vec3) (mgl64.Vec3, mgl64.Vec3, bool) {
	// TODO: Implement collision with other entities.
	vel = clampVel(vel)
	deltaX, deltaY, deltaZ := vel[0], vel[1], vel[2]
	var onGround bool

	// Entities only ever have a single bounding box.
	entityBBox := box.Translate(pos)
	blocks := blockBBoxsAround(source, entityBBox.Extend(vel))

	if !mgl64.FloatEqualThreshold(deltaY, 0, epsilon) {
		// First we move the entity BBox on the Y axis.
		for _, blockBBox := range blocks {
			deltaY = entityBBox.YOffset(blockBBox, deltaY)
		}
		entityBBox = entityBBox.Translate(mgl64.Vec3{0, deltaY})
	}
	if !mgl64.FloatEqualThreshold(deltaX, 0, epsilon) {
		// Then on the X axis.
		for _, blockBBox := range blocks {
			deltaX = entityBBox.XOffset(blockBBox, deltaX)
		}
		entityBBox = entityBBox.Translate(mgl64.Vec3{deltaX})
	}
	if !mgl64.FloatEqualThreshold(deltaZ, 0, epsilon) {
		// And finally on the Z axis.
		for _, blockBBox := range blocks {
			deltaZ = entityBBox.ZOffset(blockBBox, deltaZ)
		}
	}
	if !mgl64.FloatEqual(vel[1], 0) {
		// The Y velocity of the entity is currently not 0, meaning it is moving either up or down. We can
		// then assume the entity is not currently on the ground.
		onGround = false
	}
	if !mgl64.FloatEqual(deltaX, vel[0]) {
		vel[0] = 0
	}
	if !mgl64.FloatEqual(deltaY, vel[1]) {
		// The entity either hit the ground or hit the ceiling.
		if vel[1] < 0 {
			// The entity was going down, so we can assume it is now on the ground.
			onGround = true
		}
		vel[1] = 0
	}
	if !mgl64.FloatEqual(deltaZ, vel[2]) {
		vel[2] = 0
	}
	return mgl64.Vec3{deltaX, deltaY, deltaZ}, vel, onGround
}

// maxVelocity is a hard per-axis cap on the velocity the mover will simulate,
// in blocks per tick. Vanilla terminal falling speed is ~3.92; anything past
// this is a poisoned value (NaN arithmetic, a bogus SetActorMotion) whose
// collision sweep would visit an unbounded block volume.
const maxVelocity = 10.0

// finiteVec reports whether every component of v is a finite number.
//
// @param v The vector to check.
// @returns false when any component is NaN or infinite.
func finiteVec(v mgl64.Vec3) bool {
	for _, c := range v {
		if math.IsNaN(c) || math.IsInf(c, 0) {
			return false
		}
	}
	return true
}

// clampVel sanitises a velocity: non-finite components collapse to zero and
// finite ones are clamped to ±maxVelocity, so the collision sweep in
// blockBBoxsAround always covers a bounded volume.
//
// @param vel The velocity to sanitise.
// @returns the sanitised velocity.
func clampVel(vel mgl64.Vec3) mgl64.Vec3 {
	for i, c := range vel {
		switch {
		case math.IsNaN(c) || math.IsInf(c, 0):
			vel[i] = 0
		case c > maxVelocity:
			vel[i] = maxVelocity
		case c < -maxVelocity:
			vel[i] = -maxVelocity
		}
	}
	return vel
}

// maxSweepVolume bounds the block volume one collision sweep may visit.
// A legitimate sweep (player box grown 0.25, extended by a clamped velocity)
// stays under ~200 blocks; anything bigger is poisoned input.
const maxSweepVolume = 4096

// blockBBoxsAround ...
func blockBBoxsAround(source world.BlockSource, box cube.BBox) []cube.BBox {
	grown := box.Grow(0.25)
	min, max := grown.Min(), grown.Max()
	if !finiteVec(min) || !finiteVec(max) {
		return nil
	}
	minX, minY, minZ := int(math.Floor(min[0])), int(math.Floor(min[1])), int(math.Floor(min[2]))
	maxX, maxY, maxZ := int(math.Ceil(max[0])), int(math.Ceil(max[1])), int(math.Ceil(max[2]))
	// Fences and walls reach half a block above the block they are in.
	minY--
	if vol := (maxX - minX + 1) * (maxY - minY + 1) * (maxZ - minZ + 1); vol < 0 || vol > maxSweepVolume {
		return nil
	}

	// A prediction of one BBox per block, plus an additional 2, in case
	blockBBoxs := make([]cube.BBox, 0, (maxX-minX)*(maxY-minY)*(maxZ-minZ)+2)
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			for z := minZ; z <= maxZ; z++ {
				pos := cube.Pos{x, y, z}
				// Network-decoded blocks (e.g. ShulkerBox with nil progress) can
				// panic in Model(); treat them as a full solid cube instead of
				// killing the tick loop mid-walk.
				boxes := safeBBoxs(source.Block(pos), pos, source)
				for _, box := range boxes {
					blockBBoxs = append(blockBBoxs, box.Translate(mgl64.Vec3{float64(x), float64(y), float64(z)}))
				}
			}
		}
	}
	return blockBBoxs
}

const epsilon = 0.001

// safeBBoxs returns Model().BBox for bl, or a full cube when Model panics.
//
// @param bl Block at pos.
// @param pos Block coordinates.
// @param source Block source passed to Model.
// @returns collision boxes in block-local space.
func safeBBoxs(bl world.Block, pos cube.Pos, source world.BlockSource) (boxes []cube.BBox) {
	defer func() {
		if recover() != nil {
			boxes = []cube.BBox{fullCube}
		}
	}()
	return collisionBoxes(bl, pos, source)
}
