package wire

import (
	"encoding/binary"
	"hash/fnv"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// BlockState is an exact network block permutation, reconstructed from the
// StartGame definition's state enums. It is not a physical block model.
type BlockState struct {
	Name       string
	Properties map[string]any
}

// BlockStateRegistry resolves hashed custom block IDs that are absent from the
// vanilla registry. It belongs to one connection; servers can define the same
// custom block name with different states.
type BlockStateRegistry struct {
	states    map[uint32]BlockState
	ambiguous map[uint32]struct{}
}

// The product of a definition's enums can be enormous on a malformed peer.
// Don't infer a state from an incomplete enumeration or allocate unbounded
// permutations; leave an unsupported definition unresolved.
const maxCustomBlockPermutations = 65_536
const maxCustomBlockStates = 1 << 20

// NewBlockStateRegistry enumerates only states described by the received
// custom block definitions. Hashed network IDs are canonical little-endian
// NBT block-state hashes, independent of the local runtime ID table.
func NewBlockStateRegistry(entries []protocol.BlockEntry) *BlockStateRegistry {
	r := &BlockStateRegistry{states: make(map[uint32]BlockState), ambiguous: make(map[uint32]struct{})}
	remaining := maxCustomBlockStates
	for _, entry := range entries {
		states, ok := BlockStates(entry)
		if !ok || len(states) > remaining {
			continue
		}
		remaining -= len(states)
		for _, state := range states {
			hash, ok := blockStateNetworkHash(state.Name, state.Properties)
			if !ok {
				continue
			}
			if _, ambiguous := r.ambiguous[hash]; ambiguous {
				continue
			}
			if old, exists := r.states[hash]; exists {
				if old.Name != state.Name || !reflect.DeepEqual(old.Properties, state.Properties) {
					delete(r.states, hash)
					r.ambiguous[hash] = struct{}{}
				}
				continue
			}
			r.states[hash] = state
		}
	}
	return r
}

// BlockStates lists every permutation of a received block definition in the
// order the server numbers them: the first state changes fastest.
//
// @param entry The StartGame definition.
// @returns the permutations, and false when the definition names a state whose
// values are not known, so that neither the list nor its length can be trusted.
func BlockStates(entry protocol.BlockEntry) ([]BlockState, bool) {
	if entry.Name == "" {
		return nil, false
	}
	properties, valid, _, _ := decodeBlockStateProperties(entry.Properties)
	if !valid {
		return nil, false
	}
	count := 1
	for _, property := range properties {
		if len(property.Enum) == 0 || count > maxCustomBlockPermutations/len(property.Enum) {
			return nil, false
		}
		count *= len(property.Enum)
	}
	states := make([]BlockState, count)
	for i := range states {
		state, index := make(map[string]any, len(properties)), i
		for _, property := range properties {
			state[property.Name] = stateValue(property.Enum[index%len(property.Enum)])
			index /= len(property.Enum)
		}
		states[i] = BlockState{Name: entry.Name, Properties: state}
	}
	return states, true
}

// stateValue turns a byte tag into the boolean it stands for: Bedrock states
// are booleans, integers or strings, and NBT has no boolean of its own.
func stateValue(value any) any {
	if b, ok := value.(uint8); ok && b <= 1 {
		return b == 1
	}
	return value
}

// Lookup returns an exact state when the hash is unique among received custom
// permutations. ambiguous distinguishes a collision from an absent hash.
func (r *BlockStateRegistry) Lookup(hash uint32) (state BlockState, ok, ambiguous bool) {
	if r == nil {
		return BlockState{}, false, false
	}
	state, ok = r.states[hash]
	_, ambiguous = r.ambiguous[hash]
	return state, ok, ambiguous
}

// Count returns how many unique custom permutation hashes were observed from
// the server's definitions. Unknown IDs may be diagnosed without naming them.
func (r *BlockStateRegistry) Count() int {
	if r == nil {
		return 0
	}
	return len(r.states)
}

// blockTrait is a state the engine adds through a trait. The wire names the
// trait and which of its states are on, never the values.
type blockTrait struct {
	trait   string
	enabled []string // keys of enabled_states that turn the state on
	state   string
	values  []any
}

// blockTraits lists the states of each trait in the order the engine numbers
// permutations: of two states of one trait, the one listed earlier changes
// faster. The order was read off a server running with
// block-network-ids-are-hashes=false; see testdata/custom-blocks-capture.
//
// The order between traits is not fixed: a Windows server numbers them
// differently from a Linux one. In every Linux capture it is the order of the
// received traits list, so that list decides it.
var blockTraits = []blockTrait{
	{"minecraft:connection", nil, "minecraft:connection_north", []any{false, true}},
	{"minecraft:connection", nil, "minecraft:connection_east", []any{false, true}},
	{"minecraft:connection", nil, "minecraft:connection_south", []any{false, true}},
	{"minecraft:connection", nil, "minecraft:connection_west", []any{false, true}},
	{"minecraft:multi_block", []string{"multi_block"}, "minecraft:multi_block_part", nil}, // values from part_count
	{"minecraft:placement_position", []string{"block_face"}, "minecraft:block_face", faceValues},
	{"minecraft:placement_position", []string{"vertical_half"}, "minecraft:vertical_half", []any{"bottom", "top"}},
	{"minecraft:placement_direction", []string{"cardinal_direction", "corner_and_cardinal_direction"}, "minecraft:cardinal_direction", []any{"south", "west", "north", "east"}},
	{"minecraft:placement_direction", []string{"corner_and_cardinal_direction"}, "minecraft:corner", []any{"none", "inner_left", "inner_right", "outer_left", "outer_right"}},
	{"minecraft:placement_direction", []string{"facing_direction"}, "minecraft:facing_direction", faceValues},
	{"minecraft:placement_direction", []string{"sixteen_way_rotation"}, "minecraft:sixteen_way_rotation", intValues(16)},
}

var faceValues = []any{"down", "up", "north", "south", "west", "east"}

func intValues(n int) []any {
	values := make([]any, n)
	for i := range values {
		values[i] = int32(i)
	}
	return values
}

// decodeBlockStateProperties projects the states a definition declares, in the
// order the server numbers permutations: engine-managed states first, trait by
// trait as listed, then the block's own properties as listed.
//
// valid is false when the definition is malformed or uses a trait whose states
// are unknown here. The properties that could be read are still returned then.
func decodeBlockStateProperties(root map[string]any) (properties []BlockProperty, valid bool, fields, traitNames []string) {
	for key := range root {
		lower := strings.ToLower(key)
		if strings.Contains(lower, "state") || strings.Contains(lower, "propert") || strings.Contains(lower, "trait") || strings.Contains(lower, "permut") {
			fields = append(fields, key)
		}
	}
	slices.Sort(fields)

	var declared []BlockProperty
	seen := map[string]bool{}
	if raw, exists := root["properties"]; exists {
		list, ok := valueSlice(raw)
		if !ok {
			return nil, false, fields, nil
		}
		for _, value := range list {
			property, ok := asMap(value)
			if !ok {
				return nil, false, fields, nil
			}
			name, ok := mapString(property, "name")
			values, hasValues := valueSlice(property["enum"])
			if !ok || name == "" || !hasValues || len(values) == 0 || seen[name] {
				return nil, false, fields, nil
			}
			for _, value := range values {
				if !validStateValue(value) {
					return nil, false, fields, nil
				}
			}
			seen[name] = true
			declared = append(declared, BlockProperty{Name: name, Enum: values})
		}
	}

	managed, valid := decodeBlockTraits(root)
	for _, property := range managed {
		traitNames = append(traitNames, property.Name)
		if !seen[property.Name] {
			properties = append(properties, property)
		}
	}
	slices.Sort(traitNames)
	return append(properties, declared...), valid, fields, traitNames
}

// decodeBlockTraits reads the traits list, whose elements look like
// {name: "minecraft:placement_direction", enabled_states: {cardinal_direction: 1b, …}, …}.
//
// @returns the states the traits turned on, in the order they are numbered, and
// false when a trait is not one of blockTraits.
func decodeBlockTraits(root map[string]any) (managed []BlockProperty, valid bool) {
	valid = true
	add := func(state string, values []any) {
		if !slices.ContainsFunc(managed, func(p BlockProperty) bool { return p.Name == state }) {
			managed = append(managed, BlockProperty{Name: state, Enum: values})
		}
	}
	list, _ := mapSlice(root, "traits")
	for _, raw := range list {
		definition, ok := asMap(raw)
		if !ok {
			return managed, false
		}
		name, _ := mapString(definition, "name")
		flags, _ := asMap(definition["enabled_states"])
		known := map[string]bool{}
		for _, trait := range blockTraits {
			if trait.trait != name {
				continue
			}
			known[name] = true
			// minecraft:connection carries a number instead of flags: its four
			// states come together.
			on := len(trait.enabled) == 0 && definition["enabled_states"] != nil
			for _, flag := range trait.enabled {
				known[flag] = true
				if stateValue(flags[flag]) == true {
					on = true
				}
			}
			if !on {
				continue
			}
			values := trait.values
			if values == nil {
				parts, ok := definition["part_count"].(uint8)
				if !ok || parts == 0 {
					return managed, false
				}
				values = intValues(int(parts))
			}
			add(trait.state, values)
		}
		for flag := range flags {
			if stateValue(flags[flag]) == true && !known[flag] {
				valid = false
			}
		}
		valid = valid && known[name]
	}
	// A rotating geometry names the state it follows, which is declared by the
	// trait but may also stand alone. Never infer one from a block's name.
	rotation := nestedMap(nestedMap(nestedMap(root, "components"), "minecraft:geometry"), "n_way_visual_rotation")
	for _, axis := range []string{"x", "y", "z"} {
		state, _ := rotation[axis].(string)
		for _, trait := range blockTraits {
			if trait.state == state && trait.values != nil {
				add(state, trait.values)
			}
		}
	}
	return managed, valid
}

func nestedMap(root map[string]any, key string) map[string]any {
	result, _ := asMap(root[key])
	return result
}

// NBT lists decoded into maps may be typed slices instead of []any. Preserve
// each element's NBT primitive type (the network hash includes type tags).
func valueSlice(value any) ([]any, bool) {
	if values, ok := value.([]any); ok {
		return values, true
	}
	if value == nil {
		return nil, false
	}
	r := reflect.ValueOf(value)
	if r.Kind() != reflect.Slice && r.Kind() != reflect.Array {
		return nil, false
	}
	out := make([]any, r.Len())
	for i := range out {
		out[i] = r.Index(i).Interface()
	}
	return out, true
}

func validStateValue(value any) bool {
	switch value.(type) {
	case string, bool, uint8, int8, uint16, int16, uint32, int32:
		return true
	default:
		return false
	}
}

// blockStateNetworkHash encodes the Bedrock wire state's canonical unnamed
// little-endian NBT compound (name, states sorted by property name) and hashes
// it with FNV-1a. Dragonfly's equivalent is unexported; a regression compares
// this encoding against its pinned registry's public RuntimeIDToHash.
func blockStateNetworkHash(name string, properties map[string]any) (uint32, bool) {
	if len(name) > 65535 {
		return 0, false
	}
	data := []byte{10, 0, 0, 8}
	writeString := func(value string) {
		data = binary.LittleEndian.AppendUint16(data, uint16(len(value)))
		data = append(data, value...)
	}
	writeString("name")
	writeString(name)
	data = append(data, 10)
	writeString("states")
	for _, name := range slices.Sorted(maps.Keys(properties)) {
		if len(name) > 65535 {
			return 0, false
		}
		value := properties[name]
		switch value := value.(type) {
		case string:
			if len(value) > 65535 {
				return 0, false
			}
			data = append(data, 8)
			writeString(name)
			writeString(value)
		case bool:
			data = append(data, 1)
			writeString(name)
			if value {
				data = append(data, 1)
			} else {
				data = append(data, 0)
			}
		case uint8:
			data = append(data, 1)
			writeString(name)
			data = append(data, value)
		case int8:
			data = append(data, 1)
			writeString(name)
			data = append(data, byte(value))
		case uint16:
			data = append(data, 2)
			writeString(name)
			data = binary.LittleEndian.AppendUint16(data, value)
		case int16:
			data = append(data, 2)
			writeString(name)
			data = binary.LittleEndian.AppendUint16(data, uint16(value))
		case uint32:
			data = append(data, 3)
			writeString(name)
			data = binary.LittleEndian.AppendUint32(data, value)
		case int32:
			data = append(data, 3)
			writeString(name)
			data = binary.LittleEndian.AppendUint32(data, uint32(value))
		default:
			return 0, false
		}
	}
	data = append(data, 0, 0)
	hash := fnv.New32a()
	_, _ = hash.Write(data)
	return hash.Sum32(), true
}
