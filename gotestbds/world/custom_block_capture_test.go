package world

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	dfworld "github.com/df-mc/dragonfly/server/world"
	"github.com/df-mc/dragonfly/server/world/chunk"
	"github.com/sandertv/gophertunnel/minecraft/nbt"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// capture is what a real server sent for testdata/custom-blocks-pack: its block
// definitions, and the network ID of blocks it confirmed with testforblock.
// TestCustomBlocksAgainstBDS writes it.
type capture struct {
	Hashed bool
	Blocks []struct{ Name, NBT string }
	Cells  []captureCell
}

type captureCell struct {
	Name      string
	States    map[string]any
	NetworkID uint32
}

func readCapture(t *testing.T, file string) (capture, []protocol.BlockEntry) {
	t.Helper()
	data, err := os.ReadFile("../../testdata/custom-blocks-capture/" + file)
	if err != nil {
		t.Fatal(err)
	}
	var c capture
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	var entries []protocol.BlockEntry
	for _, b := range c.Blocks {
		entry := protocol.BlockEntry{Name: b.Name}
		if b.NBT != "" {
			raw, err := base64.StdEncoding.DecodeString(b.NBT)
			if err != nil {
				t.Fatal(err)
			}
			if err := nbt.UnmarshalEncoding(raw, &entry.Properties, nbt.LittleEndian); err != nil {
				t.Fatal(err)
			}
		}
		entries = append(entries, entry)
	}
	return c, entries
}

func captureWorld(entries []protocol.BlockEntry, hashed bool) *World {
	w := NewWorld(hashed)
	w.SetCustomBlockDefinitions(entries)
	w.AddChunk(dfworld.ChunkPos{0, 0}, w.NewColumn(chunk.New(w.ChunkRegistry(), dfworld.Overworld.Range()), nil))
	return w
}

// TestCapturedBlocksResolve names every block the server confirmed, custom and
// vanilla, from the network ID it was sent with.
func TestCapturedBlocksResolve(t *testing.T) {
	for _, file := range []string{"hashes-true.json", "hashes-false.json"} {
		t.Run(file, func(t *testing.T) {
			c, entries := readCapture(t, file)
			w := captureWorld(entries, c.Hashed)
			pos := cube.Pos{1, 70, 1}
			for _, cell := range c.Cells {
				w.SetBlockRuntimeID(pos, cell.NetworkID, 0)
				name, states, known := w.ResolveNetworkBlockState(cell.NetworkID)
				got, want := normalStates(t, states), normalStates(t, cell.States)
				if !known || name != cell.Name || !reflect.DeepEqual(got, want) {
					t.Errorf("ID %d resolves to %q %v (known %v), server confirmed %q %v", cell.NetworkID, name, got, known, cell.Name, want)
				}
				if len(w.Block(pos).Model().BBox(pos, nil)) == 0 {
					t.Errorf("%s must collide, or a bot falls through it", cell.Name)
				}
			}
		})
	}
}

func normalStates(t *testing.T, states map[string]any) map[string]any {
	t.Helper()
	if states == nil {
		return map[string]any{}
	}
	data, err := json.Marshal(states)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestShiftedPaletteReadsAndWritesVanilla covers the vanilla half of a server
// with custom blocks and unhashed IDs, where every index has moved.
func TestShiftedPaletteReadsAndWritesVanilla(t *testing.T) {
	c, entries := readCapture(t, "hashes-false.json")
	w := captureWorld(entries, false)
	pos := cube.Pos{1, 70, 1}

	if _, air := w.Block(pos).(block.Air); !air {
		t.Fatalf("an empty chunk reads as %T", w.Block(pos))
	}
	if name, _, known := w.ResolveNetworkBlockState(w.AirRuntimeID()); !known || name != "minecraft:air" {
		t.Fatalf("the ID of empty cells resolves to %q", name)
	}
	i := slices.IndexFunc(c.Cells, func(cell captureCell) bool { return cell.Name == "minecraft:glass" })
	w.SetBlock(pos, block.Glass{})
	if rid, _ := w.NetworkBlockRuntimeID(pos, 0); rid != c.Cells[i].NetworkID {
		t.Errorf("glass written as %d, the server calls it %d", rid, c.Cells[i].NetworkID)
	}
	if _, ok := w.Block(pos).(block.Glass); !ok {
		t.Errorf("glass read back as %T", w.Block(pos))
	}

	for x := range uint8(16) {
		for z := range uint8(16) {
			w.SetBlock(cube.Pos{int(x), 64, int(z)}, block.Stone{})
		}
	}
	w.EnsureColumnLight(dfworld.ChunkPos{0, 0})
	col, _ := w.Chunk(dfworld.ChunkPos{0, 0})
	if above, below := col.SkyLight(8, 65, 8), col.SkyLight(8, 63, 8); above != 15 || below != 0 {
		t.Errorf("sky light above and below a stone floor is %d and %d", above, below)
	}
}

// TestUnknownTraitStopsThePalette checks that a definition this SDK cannot
// count makes later indexes unknown, never a different block's name.
func TestUnknownTraitStopsThePalette(t *testing.T) {
	c, entries := readCapture(t, "hashes-false.json")
	for i := range entries {
		if entries[i].Name == "gtb_fixture:facing" {
			entries[i].Properties = map[string]any{"traits": []any{map[string]any{
				"name": "minecraft:from_the_future", "enabled_states": map[string]any{"new_state": uint8(1)},
			}}}
		}
	}
	w := captureWorld(entries, false)
	resolved, unknown := 0, 0
	pos := cube.Pos{1, 70, 1}
	for _, cell := range c.Cells {
		name, _, known := w.ResolveNetworkBlockState(cell.NetworkID)
		switch {
		case known && name != cell.Name:
			t.Errorf("ID %d is %s, named %s", cell.NetworkID, cell.Name, name)
		case known:
			resolved++
		default:
			unknown++
			w.SetBlockRuntimeID(pos, cell.NetworkID, 0)
			if _, ok := w.Block(pos).(UnknownBlock); !ok {
				t.Errorf("undecodable ID %d reads as %T", cell.NetworkID, w.Block(pos))
			}
		}
	}
	if resolved == 0 || unknown == 0 {
		t.Errorf("%d resolved and %d unknown, want both", resolved, unknown)
	}
}
