package world

import (
	"slices"
	"sync"

	"github.com/df-mc/dragonfly/server/world"
	"github.com/df-mc/dragonfly/server/world/chunk"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/segmentio/fasthash/fnv1"
	"github.com/smell-of-curry/go-test-bds/gotestbds/wire"
)

// undecodableRuntimeID is past the end of any local palette, so it reads as
// UnknownBlock.
const undecodableRuntimeID = 1 << 31

// blockPalette translates the block indexes of a server that runs with
// `block-network-ids-are-hashes=false` and has custom blocks.
//
// Such an index counts through every permutation of every block, sorted by the
// FNV-1 hash of the block's name. Custom blocks sort in between the vanilla
// ones, so each of them moves the index of every vanilla block after it: an
// index taken as a local runtime ID does not fail, it names a different block.
type blockPalette struct {
	local   []uint32 // network index → local runtime ID, or customIndex | n
	network []uint32 // local runtime ID → network index
	custom  []wire.BlockState
}

// customIndex marks entries of blockPalette.local that index custom instead.
const customIndex = undecodableRuntimeID

// newBlockPalette merges custom blocks into the vanilla palette.
//
// The palette ends at the first block whose number of permutations is not
// known. Every index after it would be off by an unknown amount, and reading
// those as undecodable is better than naming the wrong block.
func newBlockPalette(custom []protocol.BlockEntry) *blockPalette {
	vanilla := vanillaNames()
	entries := slices.Clone(custom)
	slices.SortStableFunc(entries, func(a, b protocol.BlockEntry) int {
		if ah, bh := fnv1.HashString64(a.Name), fnv1.HashString64(b.Name); ah != bh {
			if ah < bh {
				return -1
			}
			return 1
		}
		return 0
	})

	p := &blockPalette{network: make([]uint32, len(vanilla.hashes))}
	for rid := range p.network {
		p.network[rid] = undecodableRuntimeID
	}
	rid := 0
	addVanilla := func(before func(hash uint64) bool) {
		for ; rid < len(vanilla.hashes) && before(vanilla.hashes[rid]); rid++ {
			p.network[rid] = uint32(len(p.local))
			p.local = append(p.local, uint32(rid))
		}
	}
	for _, entry := range entries {
		hash := fnv1.HashString64(entry.Name)
		addVanilla(func(other uint64) bool { return other < hash })
		states, ok := wire.BlockStates(entry)
		if !ok {
			return p
		}
		for _, state := range states {
			p.local = append(p.local, customIndex|uint32(len(p.custom)))
			p.custom = append(p.custom, state)
		}
	}
	addVanilla(func(uint64) bool { return true })
	return p
}

// lookup resolves a network index to a local runtime ID or a custom state.
func (p *blockPalette) lookup(index uint32) (local uint32, custom wire.BlockState, isCustom bool) {
	if index >= uint32(len(p.local)) {
		return undecodableRuntimeID, wire.BlockState{}, false
	}
	local = p.local[index]
	if local&customIndex != 0 {
		return undecodableRuntimeID, p.custom[local&^customIndex], true
	}
	return local, wire.BlockState{}, false
}

// toNetwork is the inverse of lookup for blocks of the local registry.
func (p *blockPalette) toNetwork(local uint32) uint32 {
	if local >= uint32(len(p.network)) {
		return undecodableRuntimeID
	}
	return p.network[local]
}

// vanillaBlocks indexes the block names of the local registry.
type vanillaBlocks struct {
	names  map[string]struct{}
	hashes []uint64 // FNV-1 hash of the name, by runtime ID
}

// vanillaNames is computed once: the registry is shared by every bot and never
// changes after it is finalized.
var vanillaNames = sync.OnceValue(func() vanillaBlocks {
	blockRegistry.Finalize()
	blocks := blockRegistry.Blocks()
	v := vanillaBlocks{names: make(map[string]struct{}), hashes: make([]uint64, len(blocks))}
	for rid, b := range blocks {
		name, _ := b.EncodeBlock()
		v.names[name] = struct{}{}
		v.hashes[rid] = fnv1.HashString64(name)
	}
	return v
})

// chunkRegistry is the local registry as seen by the chunk package, except that
// new and empty sub-chunks are filled with the ID this world reads as air.
type chunkRegistry struct {
	*world.BasicBlockRegistry
	air uint32
}

// AirRuntimeID ...
func (r chunkRegistry) AirRuntimeID() uint32 { return r.air }

// ChunkRegistry returns the registry this world's chunks must be created and
// decoded with.
func (w *World) ChunkRegistry() chunk.BlockRegistry {
	if w.palette == nil {
		return blockRegistry
	}
	return chunkRegistry{BasicBlockRegistry: blockRegistry, air: w.AirRuntimeID()}
}

// AirRuntimeID returns the ID stored in a chunk where nothing was ever written.
func (w *World) AirRuntimeID() uint32 {
	air := blockRegistry.AirRuntimeID()
	if w.palette != nil {
		return w.palette.toNetwork(air)
	}
	return air
}
