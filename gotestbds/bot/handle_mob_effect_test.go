package bot

import (
	"testing"
	"time"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/entity/effect"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/df-mc/dragonfly/server/world/chunk"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	gw "github.com/smell-of-curry/go-test-bds/gotestbds/world"
)

// TestMobEffectLevels: the server counts the levels of an effect from 0. The times
// are the shortest after which BDS 1.26.71.1 lets dirt break.
func TestMobEffectLevels(t *testing.T) {
	a, _ := newRecordingActor(t)
	floor := cube.PosFromVec3(a.Position()).Side(cube.FaceDown)
	a.World().AddChunk(
		world.ChunkPos{0, 0},
		gw.NewColumn(chunk.New(world.DefaultBlockRegistry, world.Overworld.Range()), nil),
	)
	a.World().SetBlock(floor, block.Dirt{})
	for range 20 {
		a.Tick()
	}
	if !a.OnGround() {
		t.Fatal("setup: want to stand on dirt")
	}

	const (
		haste         = packet.EffectHaste
		miningFatigue = packet.EffectMiningFatigue
	)
	for _, tc := range []struct {
		name      string
		effect    int32
		amplifier int32
		ticks     time.Duration
	}{
		{"haste 1", haste, 0, 13},
		{"haste 2", haste, 1, 11},
		{"mining fatigue 1", miningFatigue, 0, 50},
		{"mining fatigue 2", miningFatigue, 1, 167},
	} {
		for _, operation := range []byte{packet.MobEffectAdd, packet.MobEffectModify, packet.MobEffectRemove} {
			if err := new(MobEffectHandler).Handle(&packet.MobEffect{
				EntityRuntimeID: a.RuntimeID(),
				Operation:       operation,
				EffectType:      tc.effect,
				Amplifier:       tc.amplifier,
				Duration:        600,
			}, nil, a); err != nil {
				t.Fatal(err)
			}
			want := tc.ticks
			if operation == packet.MobEffectRemove {
				want = 15
			}
			if got := a.BreakTime(floor) / (time.Second / 20); got != want {
				t.Errorf("%s, operation %d: %d ticks to break dirt, want %d", tc.name, operation, got, want)
			}
		}
	}

	if err := new(MobEffectHandler).Handle(&packet.MobEffect{
		EntityRuntimeID: a.RuntimeID(),
		Operation:       packet.MobEffectAdd,
		EffectType:      packet.EffectJumpBoost,
	}, nil, a); err != nil {
		t.Fatal(err)
	}
	if e, ok := a.Effect(effect.JumpBoost); !ok || e.Level() != 1 {
		t.Errorf("level %d of jump boost, want 1", e.Level())
	}
}

// TestMobEffectDuration: BDS 1.26.71.1 sends ticks, and -1 for an effect without an end.
func TestMobEffectDuration(t *testing.T) {
	a, _ := newRecordingActor(t)
	for _, tc := range []struct {
		ticks    int32
		want     time.Duration
		infinite bool
	}{
		{600, 30 * time.Second, false},
		{1, 50 * time.Millisecond, false},
		{-1, 0, true},
	} {
		if err := new(MobEffectHandler).Handle(&packet.MobEffect{
			EntityRuntimeID: a.RuntimeID(),
			Operation:       packet.MobEffectAdd,
			EffectType:      packet.EffectSpeed,
			Duration:        tc.ticks,
		}, nil, a); err != nil {
			t.Fatal(err)
		}
		e, _ := a.Effect(effect.Speed)
		if e.Duration() != tc.want || e.Infinite() != tc.infinite {
			t.Errorf("%d ticks: lasts %v, infinite %v, want %v, %v", tc.ticks, e.Duration(), e.Infinite(), tc.want, tc.infinite)
		}
	}
}
