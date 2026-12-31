// Command outlines turns the log of testdata/outlines-pack into
// gotestbds/world/outlines.json. AGENTS.md says when.
//
// Usage: go run ./cmd/outlines < bds.log > gotestbds/world/outlines.json
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	dfworld "github.com/df-mc/dragonfly/server/world"
	"github.com/smell-of-curry/go-test-bds/gotestbds/world"
)

// places are where the pack put the blocks.
var places = []cube.Pos{{20, 200, 20}, {23, 200, 26}, {17, 201, 31}}

// measured is a line of the pack.
type measured struct {
	ID     string
	Places []string
	// Boxes has the states for each box. A box is "none" when no ray hit, and ends
	// on " parts" when it is not the only one.
	Boxes map[string][]map[string]any
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "outlines: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	dfworld.DefaultBlockRegistry.Finalize()
	blocks := map[string][]dfworld.Block{}
	for _, b := range dfworld.Blocks() {
		name, _ := b.EncodeBlock()
		blocks[name] = append(blocks[name], b)
	}

	all := map[string]measured{}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(nil, 16<<20)
	for scanner.Scan() {
		_, line, ok := strings.Cut(scanner.Text(), "OUTLINES BLOCK ")
		if !ok {
			continue
		}
		var m measured
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			return err
		}
		all[m.ID] = m
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	// Placing some blocks on their own crashes BDS. They look like others.
	for name := range blocks {
		if _, ok := all[name]; ok {
			continue
		}
		for suffix, like := range map[string]string{
			"_hanging_sign":   "minecraft:oak_hanging_sign",
			"_coral_wall_fan": "minecraft:tube_coral_wall_fan",
		} {
			if m, ok := all[like]; ok && strings.HasSuffix(name, suffix) {
				all[name] = m
			}
		}
	}

	shared := map[string]*world.Outlines{}
	for _, name := range slices.Sorted(maps.Keys(all)) {
		if slices.ContainsFunc(connects, func(end string) bool { return strings.HasSuffix(name, end) }) {
			continue
		}
		o, err := outline(blocks[name], all[name])
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if o == nil {
			continue
		}
		key, err := json.Marshal(o)
		if err != nil {
			return err
		}
		if shared[string(key)] == nil {
			shared[string(key)] = o
		}
		o = shared[string(key)]
		o.Names = append(o.Names, strings.TrimPrefix(name, "minecraft:"))
	}
	list := slices.SortedFunc(maps.Values(shared), func(a, b *world.Outlines) int {
		return strings.Compare(a.Names[0], b.Names[0])
	})
	// One line for each, so that a diff shows what changed.
	for i, o := range list {
		line, err := json.Marshal(o)
		if err != nil {
			return err
		}
		start, end := " ", ","
		if i == 0 {
			start = "["
		}
		if i == len(list)-1 {
			end = "]"
		}
		fmt.Printf("%s%s%s\n", start, line, end)
	}
	return nil
}

// outline returns what the bot needs to know about a block, or nil when the model of
// dragonfly is right.
func outline(permutationsOf []dfworld.Block, m measured) (*world.Outlines, error) {
	o := &world.Outlines{Boxes: map[string][][6]float64{}}
	var err error
	if o.Side, o.Down, err = moves(m.Places); err != nil {
		// Something other than the place, such as the block below.
		fmt.Fprintf(os.Stderr, "%s: %v\n", m.ID, err)
	}
	offset := world.OutlineOffset(places[0], o.Side, o.Down)

	type permutation struct {
		states map[string]any
		boxes  [][6]float64
	}
	var permutations []permutation
	var needed bool
	for _, b := range permutationsOf {
		_, states := b.EncodeBlock()
		text, ok := find(m, states)
		if !ok {
			continue
		}
		boxes, ok, err := parse(text, states, offset)
		if err != nil {
			return nil, err
		}
		if !ok {
			// No player can place this one, or it has more than one box.
			continue
		}
		permutations = append(permutations, permutation{states, boxes})
		needed = needed || !right(b, boxes)
	}
	if !needed {
		return nil, nil
	}

	// Leave out the states that make no difference.
	o.By = slices.Sorted(maps.Keys(permutations[0].states))
	fits := func(by []string) bool {
		o.Boxes = map[string][][6]float64{}
		for _, p := range permutations {
			key := world.OutlineKey(by, p.states)
			if boxes, ok := o.Boxes[key]; ok && !slices.Equal(boxes, p.boxes) {
				return false
			}
			o.Boxes[key] = p.boxes
		}
		return true
	}
	for _, state := range slices.Clone(o.By) {
		without := slices.DeleteFunc(slices.Clone(o.By), func(s string) bool { return s == state })
		if fits(without) {
			o.By = without
		}
	}
	fits(o.By)
	return o, nil
}

// find returns the box for the states. The pack also has the old states that the game
// has turned into names, such as the colour of wool.
func find(m measured, states map[string]any) (string, bool) {
	by := slices.Collect(maps.Keys(states))
	for box, list := range m.Boxes {
		for _, measured := range list {
			if world.OutlineKey(by, measured) == world.OutlineKey(by, states) {
				return box, true
			}
		}
	}
	return "", false
}

// parse returns the boxes that the pack wrote down for a state, without the offset of
// the place.
func parse(text string, states map[string]any, offset [3]float64) (boxes [][6]float64, ok bool, err error) {
	if text == "none" {
		return nil, true, nil
	}
	if bits, faces := states["multi_face_direction_bits"].(int32); faces {
		// A thin box for each side that it covers.
		for bit, box := range [][6]float64{
			{0, 0, 0, 1, 1. / 16, 1}, {0, 15. / 16, 0, 1, 1, 1},
			{0, 0, 15. / 16, 1, 1, 1}, {0, 0, 0, 1. / 16, 1, 1},
			{0, 0, 0, 1, 1, 1. / 16}, {15. / 16, 0, 0, 1, 1, 1},
		} {
			if bits&(1<<bit) != 0 {
				boxes = append(boxes, box)
			}
		}
		return boxes, true, nil
	}
	text, parts := strings.CutSuffix(text, " parts")
	var box [6]float64
	for i, s := range strings.Split(text, ",") {
		n, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, false, err
		}
		box[i] = math.Round((n-offset[i%3])*1e4) / 1e4
	}
	if growth, wheat := states["growth"]; parts && wheat && growth == int32(7) || box[1] > box[4] {
		// Higher than the block, so that no ray from above or below hit it.
		box[1], box[4] = 0, 1
	} else if parts {
		return nil, false, nil
	}
	return [][6]float64{box}, true, nil
}

// moves works out how far the place moves the block.
func moves(boxes []string) (side, down float64, err error) {
	if boxes[0] == boxes[1] && boxes[0] == boxes[2] {
		return 0, 0, nil
	}
	for _, side := range []float64{0, 0.125, 0.25} {
		for _, down := range []float64{0, 0.2} {
			if side == 0 && down == 0 {
				continue
			}
			at := make([][]float64, len(boxes))
			for i, text := range boxes {
				offset := world.OutlineOffset(places[i], side, down)
				for axis, s := range strings.Split(strings.TrimSuffix(text, " parts"), ",")[:6] {
					n, err := strconv.ParseFloat(s, 64)
					if err != nil {
						return 0, 0, err
					}
					at[i] = append(at[i], n-offset[axis%3])
				}
			}
			near := func(a, b float64) bool { return math.Abs(a-b) < 0.001 }
			if slices.EqualFunc(at[0], at[1], near) && slices.EqualFunc(at[0], at[2], near) {
				return side, down, nil
			}
		}
	}
	return 0, 0, fmt.Errorf("moves in an unknown way: %v", boxes)
}

// connects is the end of the names of blocks whose shape depends on their neighbours.
// The pack placed them alone, so what it measured is not what a player clicks.
var connects = []string{"_door", "_fence", "_bars", "_pane", "_wall", ":chorus_plant", ":trip_wire"}

// right returns whether the model of dragonfly is what the pack measured.
func right(b dfworld.Block, boxes [][6]float64) bool {
	full := [][6]float64{{0, 0, 0, 1, 1, 1}}
	if _, hash := b.Hash(); hash == math.MaxUint64 {
		// Dragonfly does not implement it.
		return slices.Equal(boxes, full)
	}
	if _, shulker := b.(block.ShulkerBox); shulker {
		// Its model needs a placed box. World.Outline knows this block.
		return true
	}
	model := b.Model().BBox(cube.Pos{}, air{})
	if len(model) == 0 {
		return len(boxes) == 0
	}
	if len(model) != 1 || len(boxes) != 1 {
		return false
	}
	low, high := model[0].Min(), model[0].Max()
	// What is above the block is only there to keep mobs from jumping over it.
	want := [6]float64{low[0], low[1], low[2], high[0], min(high[1], 1), high[2]}
	return slices.EqualFunc(want[:], boxes[0][:], func(a, b float64) bool { return math.Abs(a-b) < 0.001 })
}

// air is a world without blocks.
type air struct{}

// Block ...
func (air) Block(cube.Pos) dfworld.Block { return block.Air{} }
