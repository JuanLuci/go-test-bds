package world

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/block/cube/trace"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// outlinesFile has what a click can hit of the vanilla blocks for which the model
// of dragonfly is no help: it only has what a block collides with, and is a full
// cube for a block that dragonfly does not implement. cmd/outlines makes it.
//
//go:embed outlines.json
var outlinesFile []byte

// Outlines has what a click can hit of some vanilla blocks.
type Outlines struct {
	// Names are the blocks, without minecraft:.
	Names []string `json:"names"`
	// Side and Down are for a plant that is a little out of the middle, see
	// OutlineOffset.
	Side float64 `json:"side,omitempty"`
	Down float64 `json:"down,omitempty"`
	// By names the block states that matter.
	By []string `json:"by,omitempty"`
	// Boxes has the boxes for each OutlineKey: the lowest and the highest x, y and z.
	Boxes map[string][][6]float64 `json:"boxes"`
}

// OutlineKey returns the values of the states in by, separated by commas.
func OutlineKey(by []string, states map[string]any) string {
	values := make([]string, len(by))
	for i, name := range by {
		value := states[name]
		// A bool comes as a byte too.
		if b, ok := value.(bool); ok {
			value = 0
			if b {
				value = 1
			}
		}
		values[i] = fmt.Sprint(value)
	}
	return strings.Join(values, ",")
}

var outlines = sync.OnceValue(func() map[string]*Outlines {
	var list []*Outlines
	if err := json.Unmarshal(outlinesFile, &list); err != nil {
		panic(fmt.Errorf("read outlines.json: %w", err))
	}
	m := map[string]*Outlines{}
	for _, o := range list {
		for _, name := range o.Names {
			m["minecraft:"+name] = o
		}
	}
	return m
})

// Outline returns the boxes of a block that a click can hit, in block-local space.
// Air, liquids and other blocks that a click passes through have none.
//
// @param pos Where the block is.
// @param bl The block.
// @returns the boxes.
func (w *World) Outline(pos cube.Pos, bl world.Block) []cube.BBox {
	switch bl.(type) {
	case block.Air, world.Liquid:
		return nil
	case UnknownBlock:
		// The server said where it can be clicked.
		return bl.Model().BBox(pos, w)
	case block.ShulkerBox:
		// Its model panics for one that was not made by NewShulkerBox.
		return []cube.BBox{cube.Box(0, 0, 0, 1, 1, 1)}
	}
	name, states := bl.EncodeBlock()
	o, ok := outlines()[name]
	if !ok {
		return bl.Model().BBox(pos, w)
	}
	measured, ok := o.Boxes[OutlineKey(o.By, states)]
	if !ok {
		return bl.Model().BBox(pos, w)
	}
	offset := OutlineOffset(pos, o.Side, o.Down)
	boxes := make([]cube.BBox, len(measured))
	for i, b := range measured {
		boxes[i] = cube.Box(b[0], b[1], b[2], b[3], b[4], b[5]).Translate(offset)
	}
	return boxes
}

// OutlineIntercept returns where a line first hits what can be clicked of a block.
//
// @param pos Where the block is.
// @param bl The block.
// @param start, end The line.
// @returns the hit, and false when the line passes the block.
func (w *World) OutlineIntercept(pos cube.Pos, bl world.Block, start, end mgl64.Vec3) (trace.Result, bool) {
	var hit trace.Result
	distance := math.MaxFloat64
	for _, box := range w.Outline(pos, bl) {
		result, ok := trace.BBoxIntercept(box.Translate(pos.Vec3()), start, end)
		if !ok {
			continue
		}
		if d := result.Position().Sub(start).LenSqr(); d < distance {
			hit, distance = result, d
		}
	}
	return hit, hit != nil
}
