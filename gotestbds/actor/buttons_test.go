package actor

import (
	"slices"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/mcmath/physics/movement"
)

// TestButtonsReachTheServer: a script hears of a button from these flags alone. The
// flags for jumping and sneaking only move the player.
func TestButtonsReachTheServer(t *testing.T) {
	hold := func(input movement.Input, ticks int) func(a *Actor) {
		return func(a *Actor) {
			if _, err := a.StartHold(input, ticks); err != nil {
				t.Fatal(err)
			}
		}
	}
	// One letter for each tick: p is pressed, h is held, r is released.
	for _, tc := range []struct {
		name        string
		acts        map[int]func(a *Actor)
		jump, sneak string
	}{
		{"jump", map[int]func(a *Actor){1: (*Actor).Jump}, ".pr.......", ".........."},
		{"jump again in the air", map[int]func(a *Actor){1: (*Actor).Jump, 4: (*Actor).Jump}, ".pr.pr....", ".........."},
		{"hold jump", map[int]func(a *Actor){1: hold(movement.Input{Jump: true}, 5)}, ".phhhhr...", ".........."},
		{"sneak", map[int]func(a *Actor){1: (*Actor).StartSneaking, 6: (*Actor).StopSneaking}, "..........", ".phhhhr..."},
		// The bot answers a teleport between two ticks, and the button stays down.
		{"teleport while holding jump", map[int]func(a *Actor){1: hold(movement.Input{Jump: true}, 5), 3: (*Actor).SendMovement}, ".phhhhr...", ".........."},
		{"hold sneak and jump", map[int]func(a *Actor){1: hold(movement.Input{Jump: true, Sneak: true}, 3)}, ".phhr.....", ".phhr....."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, conn := newLookActor(t)
			a.State().Decode(playerSize)
			fillFlatFloor(a.World(), 8, 12, 20, 64)
			a.Tick()
			a.Tick()
			if !a.OnGround() {
				t.Fatalf("setup: want to stand on the floor, not at %v", a.Position())
			}
			conn.written = nil
			var jump, sneak []byte
			for tick := range 10 {
				if act := tc.acts[tick]; act != nil {
					act(a)
				}
				for _, pk := range conn.written {
					if flags := pk.(*packet.PlayerAuthInput).InputData; !flags.Load(packet.InputFlagJumpCurrentRaw) ||
						flags.Load(packet.InputFlagJumpPressedRaw) || flags.Load(packet.InputFlagJumpReleasedRaw) {
						t.Error("the input between two ticks changed the button")
					}
				}
				conn.written = nil
				a.Tick()
				flags := lookAuthInput(t, conn).InputData
				conn.written = nil
				letter := func(pressed, current, released int) byte {
					i := slices.Index([][3]bool{
						{false, false, false}, {true, true, false}, {false, true, false}, {false, false, true},
					}, [3]bool{flags.Load(pressed), flags.Load(current), flags.Load(released)})
					return "?.phr"[i+1]
				}
				jump = append(jump, letter(packet.InputFlagJumpPressedRaw, packet.InputFlagJumpCurrentRaw, packet.InputFlagJumpReleasedRaw))
				sneak = append(sneak, letter(packet.InputFlagSneakPressedRaw, packet.InputFlagSneakCurrentRaw, packet.InputFlagSneakReleasedRaw))
			}
			if string(jump) != tc.jump || string(sneak) != tc.sneak {
				t.Errorf("jump %s and sneak %s, want %s and %s", jump, sneak, tc.jump, tc.sneak)
			}
		})
	}
}
