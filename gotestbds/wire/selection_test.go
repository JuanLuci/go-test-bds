package wire

import (
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/block/cube/trace"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// TestBlockSelection checks shapes against Dimension.getBlockFromRay on BDS
// 1.26.71.1: which rays hit the block, on what face and where.
func TestBlockSelection(t *testing.T) {
	path := "testdata/selection_rays.json"
	if p := os.Getenv("SELECTION_RAYS"); p != "" {
		path = p
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var capture struct {
		Rays   []struct{ From, To mgl64.Vec3 }
		Blocks []struct {
			Name               string
			States, Definition map[string]any
			Hits               [][]any
		}
	}
	if err := json.Unmarshal(data, &capture); err != nil {
		t.Fatal(err)
	}
	faces := map[string]cube.Face{"D": cube.FaceDown, "U": cube.FaceUp, "N": cube.FaceNorth, "S": cube.FaceSouth, "W": cube.FaceWest, "E": cube.FaceEast}
	for _, b := range capture.Blocks {
		enabledAsByte(b.Definition)
		boxes, ok := BlockSelection(protocol.BlockEntry{Name: b.Name, Properties: b.Definition}, BlockState{Name: b.Name, Properties: b.States})
		if !ok || len(boxes) > 1 {
			t.Errorf("%s %v: got %v, %v", b.Name, b.States, boxes, ok)
			continue
		}
		wrong := 0
		for i, ray := range capture.Rays {
			var got trace.BBoxResult
			hit := false
			if len(boxes) == 1 {
				got, hit = trace.BBoxIntercept(boxes[0], ray.From, ray.From.Add(ray.To.Sub(ray.From).Normalize().Mul(8)))
			}
			want := b.Hits[i]
			same := hit == (want != nil)
			if same && hit {
				same = got.Face() == faces[want[0].(string)]
				for axis := range 3 {
					// BDS gives 0 for a point on the far side of the block.
					off := math.Abs(got.Position()[axis] - want[axis+1].(float64))
					same = same && (off < 0.001 || math.Abs(off-1) < 0.001)
				}
			}
			if !same {
				wrong++
				if wrong <= 2 {
					t.Errorf("%s %v: ray %v: hit %v, face %v at %v, BDS has %v", b.Name, b.States, ray, hit, got.Face(), got.Position(), want)
				}
			}
		}
		if wrong > 0 {
			t.Errorf("%s %v: %d of %d rays differ", b.Name, b.States, wrong, len(capture.Rays))
		}
	}
}

// enabledAsByte undoes what JSON does to the flag, which is a byte on the wire.
func enabledAsByte(v any) {
	switch v := v.(type) {
	case map[string]any:
		if f, ok := v["enabled"].(float64); ok {
			v["enabled"] = uint8(f)
		}
		for _, e := range v {
			enabledAsByte(e)
		}
	case []any:
		for _, e := range v {
			enabledAsByte(e)
		}
	}
}
