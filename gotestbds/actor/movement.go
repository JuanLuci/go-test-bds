package actor

import (
	"fmt"
	"math"
	"time"

	"github.com/FDUTCH/Pathfinder"
	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/entity/effect"
	"github.com/df-mc/dragonfly/server/event"
	"github.com/df-mc/dragonfly/server/item"
	w "github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl32"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/mcmath"
	"github.com/smell-of-curry/go-test-bds/gotestbds/mcmath/physics"
	"github.com/smell-of-curry/go-test-bds/gotestbds/mcmath/physics/movement"
	"github.com/smell-of-curry/go-test-bds/gotestbds/world"
)

// movementData ...
type movementData struct {
	moving bool
	// input is what this tick's movement starts from, set by MoveRawInput.
	input movement.Input
	delta mgl64.Vec3
	// collided is set while something is in the way of the horizontal movement.
	collided bool
	// history has the last ticks, oldest first, for the server to rewind to.
	history []tickRecord
	tick    uint64

	sneaking, sprinting, swimming, crawling, gliding, immobile, onGround bool
	movementBitset                                                       protocol.InputFlags
	// By default item clicks ride PlayerAuthInput, one per tick. Sending the
	// same click as InventoryTransaction too dispatches two item-use events.
	// Keep rapid consecutive SDK calls in order instead of overwriting one;
	// subsequent release/entity transactions must not overtake those clicks.
	pendingItemInteractions  []protocol.InventoryTransactionData
	itemInteractionTransport ItemInteractionTransport

	path             *pathfind.Path
	navigationTarget cube.Pos
	// repathCooldown skips FindPath for this many ticks after a re-path.
	// Tick loop is 20 Hz and single-threaded — unthrottled FindPath on every
	// stuck tick stalls the bot.
	repathCooldown int
	// jumped is set from Jump until the tick that leaves the ground.
	jumped bool
	// jumpButton is set while this tick holds the jump button, on the ground or not.
	jumpButton bool
	// sentJumpButton and sentSneakButton are what the server was last told.
	sentJumpButton, sentSneakButton bool
	// respawning is set from Respawn until the server has answered it.
	respawning bool
	// fruitlessRepaths counts consecutive re-paths that made no progress.
	fruitlessRepaths int
	// emptyPathWaits counts ticks spent retrying while the start column is
	// still incomplete (FindPath returns empty against pathSource bedrock).
	emptyPathWaits int

	// Last Navigate / fail-fast diagnostic for the instruction error line.
	navFailDetail         string
	navLastTarget         cube.Pos
	navLastGoal           cube.Pos
	navLastStart          cube.Pos
	navLastPathCount      int
	navLastReached        bool
	navLastMaxVisited     int
	navLastStartState     string
	navLastGoalState      string
	navLastUnknownNear    int
	navLastIncompleteNear int

	// Navigation-window diagnostics for zero-displacement failures.
	navStartedAt       time.Time
	navStartTick       uint64
	navPhysicsSkipped  int // ticks physics gated on missing/incomplete column
	navMoveAttempts    int
	navMoveZero        int     // MoveRawInput ran but position unchanged
	navMoveRejected    int     // MoveRawInput returned false
	navBestDist        float64 // closest distToNavTarget this leg (0 = unset)
	navNoProgressTicks int     // ticks since navBestDist last improved
	physicsSkipStreak  int     // consecutive ticks physics was skipped (any time)

	// vehicleUniqueID is the unique id of the entity this actor is riding.
	// 0 means not riding. Set from SetActorLink.
	vehicleUniqueID int64
	holdInput       movement.Input
	holdTicks       int
	holdDone        chan struct{}
	// letGoSneak is set from the last tick that holds the sneak button until that
	// tick has been sent.
	letGoSneak bool
	// rideMove is the local stick vector while holding input on a vehicle.
	// Player physics must not walk the rider; the server moves the vehicle
	// from this vector plus the directional input flags.
	rideMove    mgl32.Vec2
	rideMoveSet bool

	mc *physics.Computer
}

// HoldingInput reports whether an explicit held-input instruction owns movement.
func (a *Actor) HoldingInput() bool { return a.holdTicks > 0 }

// CurrentTick returns current tick of the actor
func (a *Actor) CurrentTick() uint64 {
	return a.tick
}

// OnGround ...
func (a *Actor) OnGround() bool {
	return a.onGround
}

// Sneaking ...
func (a *Actor) Sneaking() bool {
	return a.sneaking
}

// StartSneaking ...
func (a *Actor) StartSneaking() {
	if a.sneaking {
		return
	}
	a.movementBitset.Unset(packet.InputFlagStopSneaking)
	a.movementBitset.Set(packet.InputFlagStartSneaking)
	a.sneaking = true
}

// StopSneaking ...
func (a *Actor) StopSneaking() {
	if !a.sneaking {
		return
	}
	a.movementBitset.Unset(packet.InputFlagStartSneaking)
	a.movementBitset.Set(packet.InputFlagStopSneaking)
	a.sneaking = false
}

// Sprinting ...
func (a *Actor) Sprinting() bool {
	return a.sprinting
}

// StartSprinting ...
func (a *Actor) StartSprinting() {
	if a.CanSprint() {
		a.movementBitset.Set(packet.InputFlagStartSprinting)
		a.sprinting = true
	}
}

// StopSprinting ...
func (a *Actor) StopSprinting() {
	a.movementBitset.Set(packet.InputFlagStopSprinting)
	a.sprinting = false
}

// Swimming ...
func (a *Actor) Swimming() bool {
	return a.swimming
}

// StartSwimming ...
func (a *Actor) StartSwimming() {
	if a.CanSprint() && a.InsideOfWater() {
		a.movementBitset.Set(packet.InputFlagStartSwimming)
		a.swimming = true
	}
}

// StopSwimming ...
func (a *Actor) StopSwimming() {
	a.movementBitset.Set(packet.InputFlagStopSwimming)
	a.swimming = false
}

// Crawling ...
func (a *Actor) Crawling() bool {
	return a.crawling
}

// StartCrawling ...
func (a *Actor) StartCrawling() {
	a.movementBitset.Set(packet.InputFlagStartCrawling)
	a.crawling = true
}

// StopCrawling ...
func (a *Actor) StopCrawling() {
	a.movementBitset.Set(packet.InputFlagStopCrawling)
	a.crawling = false
}

// Gliding ...
func (a *Actor) Gliding() bool {
	return a.gliding
}

// StartGliding ...
func (a *Actor) StartGliding() {
	chest := a.Armour().Chestplate()
	if _, ok := chest.Item().(item.Elytra); !ok || chest.Durability() < 2 {
		return
	}
	a.movementBitset.Set(packet.InputFlagStartGliding)
	a.gliding = true
}

// StopGliding ...
func (a *Actor) StopGliding() {
	a.movementBitset.Set(packet.InputFlagStopGliding)
	a.gliding = false
}

// BreakingBlock ...
func (a *Actor) BreakingBlock() bool {
	return a.breakingBlock
}

// defaultMovementAttribute is vanilla player movement until UpdateAttributes
// arrives. A zero attribute makes MoveRawInput a no-op, so every navigateToBlock
// fails instantly with "0 blocks of progress" under fail-fast.
const defaultMovementAttribute = 0.1

// Speed returns Actor's speed in blocks per tick.
func (a *Actor) Speed() float64 {
	// https://minecraft.wiki/w/Walking
	mPerSecond := 4.317
	mPerTick := mPerSecond / 20
	// TODO swimming speed.
	multiplier := a.movementAttribute() * 10
	if !a.OnGround() && a.State().Sprinting() {
		// sprinting does not affect air strafing.
		multiplier /= 1.3
	}
	return mPerTick * multiplier
}

// movementAttribute returns how fast the server lets the Actor walk.
func (a *Actor) movementAttribute() float64 {
	attr := a.Attributes().Speed()
	// NaN/Inf fail `attr <= 0` in Go, then poison walk → clampVel zeroes move
	// → fruitless_stuck with a path. Treat non-finite like missing.
	if attr <= 0 || math.IsNaN(attr) || math.IsInf(attr, 0) {
		attr = defaultMovementAttribute
	}
	return attr
}

// Jump makes Actor jump. It leaves the ground on the next tick.
func (a *Actor) Jump() {
	ctx := event.C(a)
	if a.Handler().HandleJump(ctx); ctx.Cancelled() {
		return
	}

	a.jumpButton = true
	// TODO take into account sprinting.
	if !a.OnGround() {
		return
	}
	a.jumped = true
}

// jumpVelocity returns the vertical velocity that a jump starts with.
func (a *Actor) jumpVelocity() float64 {
	vel := 0.42
	if e, ok := a.Effect(effect.JumpBoost); ok {
		vel += float64(e.Level()) / 10
	}
	return vel
}

// Immobile ...
func (a *Actor) Immobile() bool {
	return a.immobile
}

// fillMovementBitset ...
func (a *Actor) fillMovementBitset() {
	if a.Sneaking() {
		a.movementBitset.Set(packet.InputFlagSneaking)
		// StartSneaking is an edge, not the held input. BDS simulates sneak
		// from SneakDown on every auth-input tick, including idle/use ticks.
		a.movementBitset.Set(packet.InputFlagSneakDown)
	} else {
		a.movementBitset.Unset(packet.InputFlagSneaking)
		a.movementBitset.Unset(packet.InputFlagSneakDown)
	}
	if a.Sprinting() {
		a.movementBitset.Set(packet.InputFlagSprinting)
	}
	if a.sentJumpButton {
		a.movementBitset.Set(packet.InputFlagJumpCurrentRaw)
	}
	if a.sentSneakButton {
		a.movementBitset.Set(packet.InputFlagSneakCurrentRaw)
	}
	// A custom mining action may wait for server confirmation without sending
	// another block action. Set the flag only when this packet has actions.
	a.movementBitset.Unset(packet.InputFlagPerformBlockActions)
	a.movementBitset.Unset(packet.InputFlagPerformItemInteraction)
}

// tickButtons tells the server about the buttons themselves. Without this the player
// still jumps and sneaks, but no script hears of a button (playerButtonInput).
//
// It is for Tick alone. The input that is sent between two ticks, after a teleport,
// has nothing held, and would let go of a button for a moment.
func (a *Actor) tickButtons() {
	press := func(down bool, sent *bool, pressed, released int) {
		if down && !*sent {
			a.movementBitset.Set(pressed)
		} else if !down && *sent {
			a.movementBitset.Set(released)
		}
		*sent = down
	}
	press(a.jumpButton, &a.sentJumpButton, packet.InputFlagJumpPressedRaw, packet.InputFlagJumpReleasedRaw)
	press(a.Sneaking(), &a.sentSneakButton, packet.InputFlagSneakPressedRaw, packet.InputFlagSneakReleasedRaw)
}

// SendMovement sends movement to the server.
func (a *Actor) SendMovement() {
	var moveVector mgl32.Vec2
	pitch := float32(a.Rotation().Pitch())
	yaw := float32(a.Rotation().Yaw())
	// This actor sends its head facing along its look yaw. Keep the local
	// observation identical to that input, including the wire's precision.
	a.SetHeadYaw(float64(yaw))

	if a.moving {
		// The stick, not the way the bot went: momentum and walls change that,
		// and the server works them out itself.
		mv := a.input.MoveVector()
		moveVector = mgl32.Vec2{float32(mv.X()), float32(mv.Y())}
	}
	// Riding: the stick is already in local space. Do not rebuild it from a
	// walk delta the rider did not take.
	if a.vehicleUniqueID != 0 && a.rideMoveSet {
		moveVector = a.rideMove
	}
	// mathgl normalizes zero to NaN. Idle and look-only input must retain a
	// finite zero vector, otherwise BDS can reject the entire movement packet.
	normalizedMove := moveVector
	if moveVector.LenSqr() > 0 {
		normalizedMove = moveVector.Normalize()
	}

	a.fillMovementBitset()
	pk := &packet.PlayerAuthInput{
		Pitch:             pitch,
		Yaw:               yaw,
		Position:          mcmath.Vec64To32(a.Position().Add(mgl64.Vec3{0, 1.62})),
		MoveVector:        normalizedMove,
		HeadYaw:           yaw,
		InputData:         a.movementBitset,
		InputMode:         packet.InputModeTouch,
		InteractionModel:  packet.InteractionModelTouch,
		InteractPitch:     pitch,
		InteractYaw:       yaw,
		Tick:              a.tick,
		Delta:             mcmath.Vec64To32(a.delta),
		CameraOrientation: mcmath.Vec64To32(a.Rotation().Vec3()),
		RawMoveVector:     moveVector,
	}
	if actions := a.blockActions(); len(actions) > 0 {
		pk.InputData.Set(packet.InputFlagPerformBlockActions)
		pk.BlockActions = protocol.Option(actions)
	}
	if a.vehicleUniqueID != 0 {
		pk.InputData.Set(packet.InputFlagClientPredictedVehicle)
		pk.ClientPredictedVehicle = protocol.Option(a.vehicleUniqueID)
		pk.VehicleRotation = protocol.Option(mgl32.Vec2{pitch, yaw})
	}
	if len(a.pendingItemInteractions) > 0 {
		switch action := a.pendingItemInteractions[0].(type) {
		case *protocol.UseItemTransactionData:
			action.Position = pk.Position
			if a.itemInteractionTransport == ItemInteractionInventoryTransaction {
				_ = a.conn.WritePacket(&packet.InventoryTransaction{TransactionData: action})
			} else {
				pk.InputData.Set(packet.InputFlagPerformItemInteraction)
				pk.ItemInteractionData = protocol.Option(*action)
			}
		default:
			// Release/entity transactions have no auth-input representation.
			// Pair them with this tick after preceding queued uses have run.
			_ = a.conn.WritePacket(&packet.InventoryTransaction{TransactionData: action})
		}
		a.pendingItemInteractions[0] = nil
		a.pendingItemInteractions = a.pendingItemInteractions[1:]
	}
	_ = a.conn.WritePacket(pk)
}

// VehicleUniqueID returns the ridden entity's unique id, or 0 when not riding.
func (a *Actor) VehicleUniqueID() int64 {
	return a.vehicleUniqueID
}

// SetVehicle marks the actor as riding the entity with the given unique id.
//
// @param uniqueID Ridden entity unique id from SetActorLink.
func (a *Actor) SetVehicle(uniqueID int64) {
	a.vehicleUniqueID = uniqueID
}

// ClearVehicle marks the actor as not riding.
func (a *Actor) ClearVehicle() {
	a.vehicleUniqueID = 0
	a.rideMoveSet = false
}

// StartHold applies input once per tick for ticks ticks, then signals done.
// The returned channel has buffer 1 and is written exactly once.
//
// @param input Stick and buttons to hold.
// @param ticks How many actor ticks to apply it. Clamped to 1..600.
// @returns A channel that receives when the hold finishes or is stopped.
func (a *Actor) StartHold(input movement.Input, ticks int) (<-chan struct{}, error) {
	if ticks < 1 || ticks > 20*30 {
		return nil, fmt.Errorf("hold ticks out of range: %d", ticks)
	}
	if a.holdDone != nil {
		return nil, fmt.Errorf("already holding input")
	}
	done := make(chan struct{}, 1)
	a.holdInput = input
	a.holdTicks = ticks
	a.holdDone = done
	return done, nil
}

// StopHold ends an in-progress hold and signals its waiter.
func (a *Actor) StopHold() {
	a.finishHold()
}

// finishHold signals the hold waiter. Must run on the tick goroutine.
func (a *Actor) finishHold() {
	if a.holdDone == nil {
		return
	}
	ch := a.holdDone
	a.letGoSneak = a.holdInput.Sneak
	a.holdDone = nil
	a.holdTicks = 0
	select {
	case ch <- struct{}{}:
	default:
	}
}

// tickHoldInput applies one tick of a StartHold. While riding, it only sets
// input flags and the vehicle move vector — local walk would desync the rider
// from the entity the server is moving.
func (a *Actor) tickHoldInput() {
	if a.holdTicks <= 0 || a.holdDone == nil {
		return
	}
	input := a.holdInput
	if a.vehicleUniqueID != 0 {
		a.fillInput(input)
		a.moving = true
		mv := input.MoveVector()
		a.rideMove = mgl32.Vec2{float32(mv.X()), float32(mv.Y())}
		a.rideMoveSet = mv.LenSqr() > 0
	} else {
		_ = a.MoveRawInput(input, cube.Rotation{})
	}
	a.holdTicks--
	if a.holdTicks <= 0 {
		a.finishHold()
	}
}

// tickPhysics moves the Actor by this tick's input, its velocity and gravity. It
// does not send anything. Actor.Tick sends the movement afterwards.
func (a *Actor) tickPhysics() {
	// A ridden player does not simulate their own walk. The server moves the
	// vehicle from auth input; local physics would fall the rider off it.
	if a.vehicleUniqueID != 0 {
		a.SetVelocity(mgl64.Vec3{})
		a.ForgetMovement()
		return
	}
	// Simulating against a missing OR incomplete column reads air (World.Block),
	// so gravity walks the bot into the void / into solids that appear later.
	// Pathfinding already treats incomplete as bedrock (pathSource) — physics
	// must use the same completeness gate or it freezes/falls while FindPath
	// happily plans.
	if !a.chunkLoaded() {
		a.physicsSkipStreak++
		if a.Navigating() {
			a.navPhysicsSkipped++
		}
		a.SetVelocity(mgl64.Vec3{})
		a.ForgetMovement()
		return
	}
	a.physicsSkipStreak = 0

	record := tickRecord{tick: a.tick, walk: a.walk()}
	if a.jumped {
		// The server jumps on the tick it is told to, so tell it along with the
		// first position above the ground.
		a.jumped = false
		a.movementBitset.Set(packet.InputFlagStartJumping)
		a.movementBitset.Set(packet.InputFlagJumping)
		a.movementBitset.Set(packet.InputFlagJumpDown)
		record.jump = a.jumpVelocity()
	}
	// TODO implement gliding & swimming simulation.
	m := a.simulate(a.Position(), a.Velocity(), a.onGround, record)
	if a.Swimming() && a.moving {
		swum, _, _ := physics.CheckCollision(a.World(), a.State().Box(), m.Position(), a.Rotation().Vec3().Mul(a.Speed()))
		a.Move(m.Position().Add(swum), a.Rotation())
	} else {
		a.Move(m.Position(), a.Rotation())
	}
	a.SetVelocity(m.Velocity())
	a.onGround = m.OnGround()
	a.collided = m.Collided()
	a.remember(record)
}

// simulate computes a tick of movement without moving the Actor.
func (a *Actor) simulate(pos, vel mgl64.Vec3, onGround bool, r tickRecord) *physics.Movement {
	if r.jump != 0 && onGround {
		vel[1] = r.jump
	}
	return a.mc.TickMovement(a.State().Box(), pos, vel, onGround, r.walk, a.World())
}

// chunkLoaded reports whether the chunk the Actor stands in is ready for physics.
//
// @returns true when the bot's own column is present and ColumnComplete.
func (a *Actor) chunkLoaded() bool {
	return chunkLoadedAt(a.world, a.Position())
}

// chunkLoadedAt reports whether the column containing a position is complete.
//
// Presence alone is not enough: LevelChunk in sub-chunk request mode inserts a
// column that still reads as air until SubChunk responses land. Physics on that
// air voids the bot; pathfinding already refuses incomplete columns.
//
// @param wr The world to look in.
// @param pos The position whose column matters.
// @returns true when that column is ColumnComplete.
func chunkLoadedAt(wr *world.World, pos mgl64.Vec3) bool {
	block := cube.PosFromVec3(pos)
	c, ok := wr.Chunk(w.ChunkPos{int32(block[0] >> 4), int32(block[2] >> 4)})
	return ok && c.State == world.ColumnComplete
}

// blockActions returns what to tell the server about the block that is being
// broken on this tick.
func (a *Actor) blockActions() []protocol.PlayerBlockAction {
	var actions []protocol.PlayerBlockAction
	if a.brokenPos != nil {
		actions = append(actions, protocol.PlayerBlockAction{
			Action:   protocol.PlayerActionAbortBreak,
			BlockPos: posToProtocol(*a.brokenPos),
		})
		a.brokenPos = nil
	}
	if !a.breakingBlock {
		return actions
	}
	if a.customMining != nil {
		return append(actions, a.customBlockActions()...)
	}

	action := protocol.PlayerBlockAction{
		Action:   protocol.PlayerActionContinueDestroyBlock,
		BlockPos: posToProtocol(a.breakingPos),
	}
	if a.abortBreaking {
		a.finishBreaking()
		action.Action = protocol.PlayerActionAbortBreak
		return append(actions, action)
	}

	bl, loaded := a.world.BlockAt(a.breakingPos)
	if _, there := bl.(block.Breakable); !there && a.breakingTick > 0 {
		if loaded {
			// The server was faster, as with a tool whose speed only it knows.
			a.Handler().HandleBlockBreak(event.C(a), a.breakingPos, a.breaking)
		} else {
			a.Handler().HandleAbortBreaking(event.C(a), a.breakingPos)
		}
		a.finishBreaking()
		action.Action = protocol.PlayerActionAbortBreak
		return append(actions, action)
	}

	a.breakingTick++
	if a.breakingTick == 1 {
		action.Action = protocol.PlayerActionStartBreak
		return append(actions, action)
	}
	if int(a.BreakTime(a.breakingPos)/(time.Millisecond*50)) <= a.breakingTick {
		ctx := event.C(a)
		if a.Handler().HandleBlockBreak(ctx, a.breakingPos, bl); !ctx.Cancelled() {
			action.Action = protocol.PlayerActionStopBreak
			a.world.SetBlock(a.breakingPos, block.Air{})
			// The server goes on mining at this place, and breaks what appears
			// there next, until the player lets go of the button.
			pos := a.breakingPos
			a.brokenPos = &pos
			a.finishBreaking()
		}
	}
	return append(actions, action)
}

// finishBreaking ...
func (a *Actor) finishBreaking() {
	a.breakingTick = 0
	a.breakingBlock = false
	a.abortBreaking = false
	a.breaking = nil
	a.customMining = nil
}

// AbortBreaking makes Actor cancel block breaking.
func (a *Actor) AbortBreaking() {
	ctx := event.C(a)
	if a.Handler().HandleAbortBreaking(ctx, a.breakingPos); ctx.Cancelled() {
		return
	}
	a.abortBreaking = true
}

// Move directly moves Actor.
func (a *Actor) Move(pos mgl64.Vec3, rot cube.Rotation) {
	a.move(pos, rot)
}

// move reports whether HandleMove accepted the move. LookAt uses the result
// to update the local head only when its rotation was accepted.
func (a *Actor) move(pos mgl64.Vec3, rot cube.Rotation) bool {
	ctx := event.C(a)
	if a.Handler().HandleMove(ctx, &rot, &pos); ctx.Cancelled() {
		return false
	}

	// Accumulate delta BEFORE updating position. Doing it after made
	// pos.Sub(Position()) always zero, so SendMovement/resolveVelocity never
	// saw walk displacement (PlayerAuthInput looked idle every tick).
	before := a.Position()
	a.Player.Move(pos, rot)
	a.delta = a.delta.Add(pos.Sub(before))
	return true
}

// MoveRawInput makes the Actor move by input on its next tick, and turn at once.
//
// @returns false when a handler refused the input, or the tick already has one.
func (a *Actor) MoveRawInput(input movement.Input, deltaRotation cube.Rotation) bool {
	ctx := event.C(a)
	if a.Handler().HandleInput(ctx, &input); ctx.Cancelled() {
		return false
	}

	if a.moving {
		// cannot handle input twice.
		return false
	}

	a.fillInput(input)
	a.input = input
	a.moving = input.MoveVector().LenSqr() != 0
	a.Move(a.Position(), a.Rotation().Add(deltaRotation))
	return true
}

// sneakSpeed is how much of the walk is left while sneaking.
const sneakSpeed = 0.3

// walk returns what this tick's input does on the ground and in the air.
func (a *Actor) walk() physics.Walk {
	if !a.moving || a.Gliding() || a.Swimming() {
		return physics.Walk{}
	}
	direction := mcmath.RotateVec2(a.input.MoveVector().Normalize(), a.Rotation().Yaw())
	if a.Sneaking() {
		direction = direction.Mul(sneakSpeed)
	}
	return physics.Walk{Direction: direction, Speed: a.movementAttribute()}
}

// fillInput fills input flags into movementBitset.
func (a *Actor) fillInput(input movement.Input) {
	if input.Jump {
		a.Jump()
	}
	// Sneak is level-held, not a one-tick toggle. The previous else-if stopped
	// sneaking on the tick after it started, so a hold never stayed crouched.
	if input.Sneak {
		if !a.Sneaking() {
			a.StartSneaking()
		}
	} else if a.Sneaking() {
		a.StopSneaking()
	}
	if input.Forward {
		a.movementBitset.Set(packet.InputFlagUp)
		if input.Right {
			a.movementBitset.Set(packet.InputFlagUpRight)
		}
		if input.Left {
			a.movementBitset.Set(packet.InputFlagUpLeft)
		}
	}
	if input.Right {
		a.movementBitset.Set(packet.InputFlagRight)
	}
	if input.Left {
		a.movementBitset.Set(packet.InputFlagLeft)
	}
	if input.Back {
		a.movementBitset.Set(packet.InputFlagDown)
	}
}

// clearMovement resets movement.
func (a *Actor) clearMovement() {
	a.moving = false
	a.jumpButton = false
	a.delta = mgl64.Vec3{}
	a.rideMoveSet = false
	a.movementBitset = protocol.NewInputFlags(packet.InputFlagCount)
	if a.letGoSneak {
		a.letGoSneak = false
		a.StopSneaking()
	}
}
