package bot

import (
	"log/slog"
	"math"
	"testing"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft"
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
