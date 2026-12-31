package viewer

import (
	"slices"
	"testing"
	"time"

	"github.com/df-mc/dragonfly/server/entity/effect"
)

func TestEncodeEffects(t *testing.T) {
	a := testActor(t, "EffectBot")
	a.AddEffect(effect.New(effect.Haste, 2, 30*time.Second))
	a.AddEffect(effect.NewInfinite(effect.Speed, 1))
	got := encodeEffects(a)
	want := []Effect{
		{Name: "minecraft:haste", Level: 2, DurationMs: 30000},
		{Name: "minecraft:speed", Level: 1, DurationMs: -1},
	}
	slices.SortFunc(got, func(a, b Effect) int { return b.Level - a.Level })
	if !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
