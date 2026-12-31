package bot

import (
	"io"
	"log/slog"
	"math"
	"testing"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// requireFeet fails unless the bot stands at y.
func requireFeet(t *testing.T, b *Bot, y float64) {
	t.Helper()
	if got := b.a.Position().Y(); math.Abs(got-y) > 0.001 {
		t.Fatalf("bot stands at y=%v, want %v", got, y)
	}
}

// joinedBot returns a bot whose StartGame put its eyes at y.
func joinedBot(y float32) *Bot {
	return NewBot(&floodConn{stubConn: stubConn{game: minecraft.GameData{
		EntityRuntimeID: 1,
		EntityUniqueID:  1,
		PlayerPosition:  mgl32.Vec3{78.5, y, 56.5},
		ChunkRadius:     4,
	}}}, slog.New(slog.DiscardHandler))
}

// The packets BDS 1.26.71.1 sends a player it has not seen before: it picks the
// height only after StartGame.
func TestNewPlayerSpawnsWhereTheServerSays(t *testing.T) {
	b := joinedBot(32769.62)
	for _, y := range []float32{32769.62, 32768} {
		b.HandlePacket(&packet.Respawn{Position: mgl32.Vec3{78.5, y, 56.5}, State: packet.RespawnStateSearchingForSpawn})
	}
	b.HandlePacket(&packet.Respawn{Position: mgl32.Vec3{78.5, 67.62, 56.5}, State: packet.RespawnStateReadyToSpawn})
	requireFeet(t, b, 66)
	if got := b.a.ChunkLoadCenter().Y(); got != 66 {
		t.Errorf("columns are kept around y=%d, want 66", got)
	}
}

func TestStartGamePositionIsTheEyes(t *testing.T) {
	requireFeet(t, joinedBot(73.62), 72)
}

// BDS ignores the respawn action when it comes before its own answer, and the
// player stays dead.
func TestRespawnWaitsForTheServer(t *testing.T) {
	conn := &respawnConn{stubConn: stubConn{game: minecraft.GameData{EntityRuntimeID: 1, EntityUniqueID: 1, ChunkRadius: 4}}}
	b := NewBot(conn, slog.New(slog.DiscardHandler))
	ready := &packet.Respawn{Position: mgl32.Vec3{0, 67.62, 0}, State: packet.RespawnStateReadyToSpawn}

	b.HandlePacket(ready) // the join, which needs no answer
	conn.sent = nil
	b.a.Respawn()
	b.HandlePacket(&packet.Respawn{State: packet.RespawnStateSearchingForSpawn})
	if len(conn.sent) != 1 || conn.sent[0] != "request" {
		t.Fatalf("before the answer: sent %v, want only the request", conn.sent)
	}
	b.HandlePacket(ready)
	b.HandlePacket(ready)
	if len(conn.sent) != 2 || conn.sent[1] != "respawn" {
		t.Fatalf("after the answer: sent %v, want one respawn", conn.sent)
	}
	requireFeet(t, b, 66)
}

// respawnConn records the packets that respawn a player.
type respawnConn struct {
	stubConn
	sent []string
}

func (*respawnConn) Close() error { return nil }

func (*respawnConn) ReadPacket() (packet.Packet, error) { return nil, io.EOF }

func (c *respawnConn) WritePacket(pk packet.Packet) error {
	switch pk := pk.(type) {
	case *packet.Respawn:
		c.sent = append(c.sent, "request")
	case *packet.PlayerAction:
		if pk.ActionType == protocol.PlayerActionRespawn {
			c.sent = append(c.sent, "respawn")
		}
	}
	return nil
}
