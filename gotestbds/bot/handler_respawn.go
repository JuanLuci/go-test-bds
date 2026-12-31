package bot

import (
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
	"github.com/smell-of-curry/go-test-bds/gotestbds/mcmath"
)

// RespawnHandler handles the Respawn packet, the only one that tells a joining
// player its height.
//
// BDS picks the height after StartGame, which gives a player it has not seen
// before one near y=32768. The answer comes here, before the player spawns, so
// before anything a script can send the bot.
type RespawnHandler struct{}

// Handle moves the actor to where the server spawns it.
func (*RespawnHandler) Handle(p packet.Packet, _ *Bot, a *actor.Actor) error {
	respawn := p.(*packet.Respawn)
	if respawn.State != packet.RespawnStateReadyToSpawn {
		return nil
	}
	feet := mcmath.Vec32To64(respawn.Position).Sub(mgl64.Vec3{0, eyeOffset})
	a.Move(feet, a.Rotation())
	a.SetVelocity(mgl64.Vec3{})
	a.ForgetMovement()
	a.SetChunkLoadCenter(cube.PosFromVec3(feet))
	a.CompleteRespawn()
	return nil
}
