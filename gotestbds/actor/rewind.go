package actor

import (
	"github.com/go-gl/mathgl/mgl64"
	"github.com/smell-of-curry/go-test-bds/gotestbds/mcmath/physics"
)

// historyTicks is how many ticks back the server can reach. Its answers are one
// or two ticks old on the same machine, and older on a busy one.
const historyTicks = 40

// tickRecord is what the Actor did in a tick, and where that left it.
type tickRecord struct {
	tick uint64
	walk physics.Walk
	// jump is the vertical velocity of a jump in this tick, or 0.
	jump float64

	pos, vel mgl64.Vec3
	onGround bool
}

// remember adds the tick that has just been simulated to the history.
func (a *Actor) remember(r tickRecord) {
	r.pos, r.vel, r.onGround = a.Position(), a.Velocity(), a.onGround
	if len(a.history) == historyTicks {
		a.history = append(a.history[:0], a.history[1:]...)
	}
	a.history = append(a.history, r)
}

// ForgetMovement drops the history. What the Actor did before a teleport says
// nothing about where it should be after it.
func (a *Actor) ForgetMovement() { a.history = nil }

// Push gives the Actor a velocity that the server gave it at the end of a tick.
//
// The server has moved the player by it since, so the Actor repeats the ticks it
// has done in the meantime.
func (a *Actor) Push(tick uint64, vel mgl64.Vec3) {
	i := a.recordOf(tick)
	if i < 0 {
		a.SetVelocity(vel)
		return
	}
	a.history[i].vel = vel
	a.replay(i)
}

// Correct puts the Actor where the server has it at the end of a tick, and
// repeats the ticks since.
func (a *Actor) Correct(tick uint64, pos, vel mgl64.Vec3, onGround bool) {
	i := a.recordOf(tick)
	if i < 0 {
		a.Move(pos, a.Rotation())
		a.SetVelocity(vel)
		a.onGround = onGround
		return
	}
	a.history[i].pos, a.history[i].vel, a.history[i].onGround = pos, vel, onGround
	a.replay(i)
}

// recordOf returns the index of a tick in the history, or -1.
func (a *Actor) recordOf(tick uint64) int {
	for i := len(a.history) - 1; i >= 0; i-- {
		if a.history[i].tick == tick {
			return i
		}
	}
	return -1
}

// replay simulates the ticks after the record again.
func (a *Actor) replay(from int) {
	last := a.history[from]
	for i := from + 1; i < len(a.history); i++ {
		r := a.history[i]
		m := a.simulate(last.pos, last.vel, last.onGround, r)
		r.pos, r.vel, r.onGround = m.Position(), m.Velocity(), m.OnGround()
		a.history[i], last = r, r
	}
	a.Move(last.pos, a.Rotation())
	a.SetVelocity(last.vel)
	a.onGround = last.onGround
}
