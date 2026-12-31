package inventory

import (
	"fmt"

	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/item/inventory"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/smell-of-curry/go-test-bds/gotestbds/internal"
)

// Handle is a correct way to interact with inventories.
type Handle struct {
	inv *inventory.Inventory
	// stackIds is used to map item.Stack to its network id.
	stackIds []int32
	// raw holds each slot in its wire form, with the bot's own moves applied.
	//
	// The decoded item.Stack lacks what the bot does not know about an item, and
	// the server only takes back what it sent. So keep the wire form.
	raw []protocol.ItemStack
	// confirmed holds each slot as the server last left it, without the moves it
	// has not answered yet. A rejected move goes back to it.
	confirmed []protocol.ItemInstance
	// containerID is an id of the inventory.
	containerID  uint32
	actionWriter ActionWriter
	// slotContainer names the container enum BDS expects in stack requests.
	// It is not the window ID: sending the window ID gets the client kicked.
	slotContainer func(slot int) byte
	itemNames     internal.ItemNames
}

// WithItemNames sets how the server numbers its items. Without it, the inventory
// has items only in their wire form.
func (source *Handle) WithItemNames(names internal.ItemNames) *Handle {
	source.itemNames = names
	return source
}

// WithSlotContainer sets how a slot maps to its stack request container.
func (source *Handle) WithSlotContainer(f func(slot int) byte) *Handle {
	source.slotContainer = f
	return source
}

// requestContainer returns the container enum used in stack requests.
func (source *Handle) requestContainer(slot int) byte {
	if source.slotContainer != nil {
		return source.slotContainer(slot)
	}
	// The hotbar half of the player inventory is its own container.
	if source.containerID == protocol.ContainerInventory && slot < 9 {
		return protocol.ContainerHotBar
	}
	return byte(source.containerID)
}

// NewHandle ...
func NewHandle(size int, containerID uint32, actionWriter ActionWriter) *Handle {
	if actionWriter == nil {
		actionWriter = NopActionWriter{}
	}
	return &Handle{
		inv:          inventory.New(size, nil),
		stackIds:     make([]int32, size),
		raw:          make([]protocol.ItemStack, size),
		confirmed:    make([]protocol.ItemInstance, size),
		containerID:  containerID,
		actionWriter: actionWriter,
	}
}

// SetItem sets item in the slot passed, this function should not be called from anything other than the packet handler.
// For inventory interactions call Move, Swap or Drop.
func (source *Handle) SetItem(slot int, it protocol.ItemInstance) error {
	if err := source.set(slot, it); err != nil {
		return err
	}
	source.confirmed[slot] = it
	return nil
}

// set changes what the bot believes a slot holds, in every form it is kept in.
func (source *Handle) set(slot int, it protocol.ItemInstance) error {
	if err := source.inv.SetItem(slot, source.itemNames.StackToItem(it.Stack)); err != nil {
		return err
	}
	// synchronizing network id's.
	source.stackIds[slot] = it.StackNetworkID
	source.raw[slot] = it.Stack
	return nil
}

// RawStack returns the wire form of a slot, before the bot's item table had a
// say in what it is.
//
// @param slot The slot to read.
// @returns the wire form of the slot, zeroed when the slot is out of range.
func (source *Handle) RawStack(slot int) protocol.ItemStack {
	if slot < 0 || slot >= len(source.raw) {
		return protocol.ItemStack{}
	}
	return source.raw[slot]
}

// ID ...
func (source *Handle) ID() uint32 {
	return source.containerID
}

// Spend takes one item from the slot, as the server does when it is used up.
// this function is only for internal usage.
func (source *Handle) Spend(slot int) error {
	it, err := source.ItemInstance(slot)
	if err != nil {
		return err
	}
	return source.SetItem(slot, resize(it, int(it.Stack.Count)-1))
}

// Item ...
func (source *Handle) Item(slot int) (item.Stack, error) {
	return source.inv.Item(slot)
}

// First ...
func (source *Handle) First(item item.Stack) (int, bool) {
	return source.inv.First(item)
}

// FirstFunc ...
func (source *Handle) FirstFunc(comparable func(stack item.Stack) bool) (int, bool) {
	return source.inv.FirstFunc(comparable)
}

// FirstEmpty ...
func (source *Handle) FirstEmpty() (int, bool) {
	return source.inv.FirstEmpty()
}

// ContainsItem ...
func (source *Handle) ContainsItem(it item.Stack) bool {
	return source.inv.ContainsItem(it)
}

// ContainsItemFunc ...
func (source *Handle) ContainsItemFunc(n int, comparable func(stack item.Stack) bool) bool {
	return source.inv.ContainsItemFunc(n, comparable)
}

// Empty ...
func (source *Handle) Empty() bool {
	return source.inv.Empty()
}

// String ...
func (source *Handle) String() string {
	return source.inv.String()
}

// ItemInstance returns protocol.ItemInstance.
//
// It is the wire form, never one rebuilt through the local item table: that
// turns an unknown network id into air, and BDS then rejects the click because
// the held stack does not match the hotbar slot.
func (source *Handle) ItemInstance(slot int) (protocol.ItemInstance, error) {
	if _, err := source.inv.Item(slot); err != nil {
		return protocol.ItemInstance{}, err
	}
	return protocol.ItemInstance{StackNetworkID: source.stackIds[slot], Stack: source.raw[slot]}, nil
}

// Slots ...
func (source *Handle) Slots() []item.Stack {
	return source.inv.Slots()
}

// Size ...
func (source *Handle) Size() int {
	return source.inv.Size()
}

// slotInfo ...
func (source *Handle) slotInfo(slot int) protocol.StackRequestSlotInfo {
	return protocol.StackRequestSlotInfo{
		Container:      protocol.FullContainerName{ContainerID: source.requestContainer(slot)},
		Slot:           byte(slot),
		StackNetworkID: source.stackIds[slot],
	}
}

// resize returns the stack with another count, or an empty slot for none.
func resize(it protocol.ItemInstance, count int) protocol.ItemInstance {
	if count <= 0 {
		return protocol.ItemInstance{}
	}
	it.Stack.Count = uint16(count)
	return it
}

// newWriter creates new History writer.
func (*Handle) newWriter() (setItem func(slot int, it protocol.ItemInstance, handle *Handle) error, changes *History) {
	changes = &History{}
	setItem = func(slot int, it protocol.ItemInstance, handle *Handle) error {
		if err := handle.set(slot, it); err != nil {
			return err
		}
		changes.operations = append(changes.operations, change{slot: slot, it: it, handle: handle})
		return nil
	}
	return setItem, changes
}

// DropItem ...
func (source *Handle) DropItem(slot, count int) error {
	setItem, changes := source.newWriter()

	it, err := source.ItemInstance(slot)
	if err != nil {
		return fmt.Errorf("error dropping item (err: %w)", err)
	}

	action := &protocol.DropStackRequestAction{}
	action.Count = byte(count)
	action.Source = source.slotInfo(slot)

	_ = setItem(slot, resize(it, int(it.Stack.Count)-count), source)
	source.actionWriter.WriteInventoryAction(action, changes)
	return nil
}

// Move ...
func (source *Handle) Move(sourceSlot, destinationSlot, count int, destination *Handle) error {
	setItem, changes := source.newWriter()

	it, err := source.ItemInstance(sourceSlot)
	if err != nil {
		return fmt.Errorf("error moving item (err: %w)", err)
	}
	target, err := destination.ItemInstance(destinationSlot)
	if err != nil {
		return fmt.Errorf("error moving item (err: %w)", err)
	}

	action := &protocol.PlaceStackRequestAction{}
	action.Count = byte(count)
	action.Source = source.slotInfo(sourceSlot)
	action.Destination = destination.slotInfo(destinationSlot)

	// The server only accepts a move onto an occupied slot when the stacks merge.
	_ = setItem(destinationSlot, resize(it, int(target.Stack.Count)+count), destination)
	_ = setItem(sourceSlot, resize(it, int(it.Stack.Count)-count), source)

	source.actionWriter.WriteInventoryAction(action, changes)
	return nil
}

// Swap ...
// currently does not work.
func (source *Handle) Swap(sourceSlot, destinationSlot int, destination *Handle) error {
	setItem, changes := source.newWriter()

	it1, err := source.ItemInstance(sourceSlot)
	if err != nil {
		return fmt.Errorf("error swapping item (err: %w)", err)
	}

	it2, err := destination.ItemInstance(destinationSlot)
	if err != nil {
		return fmt.Errorf("error swapping item (err: %w)", err)
	}

	action := &protocol.SwapStackRequestAction{}
	action.Source = source.slotInfo(sourceSlot)
	action.Destination = destination.slotInfo(destinationSlot)

	_ = setItem(sourceSlot, it2, source)
	_ = setItem(destinationSlot, it1, destination)

	source.actionWriter.WriteInventoryAction(action, changes)
	return nil
}

// Destroy destroys item in slot.
// It will work only if Actor has creative inventory access.
func (source *Handle) Destroy(slot, count int) {
	setItem, changes := source.newWriter()

	action := &protocol.DestroyStackRequestAction{}
	action.Count = byte(count)
	action.Source = source.slotInfo(slot)

	_ = setItem(slot, protocol.ItemInstance{}, source)
	source.actionWriter.WriteInventoryAction(action, changes)
}

// ActionWriter ...
type ActionWriter interface {
	WriteInventoryAction(action protocol.StackRequestAction, changes *History)
}

// NopActionWriter ...
type NopActionWriter struct{}

// WriteInventoryAction ...
func (n NopActionWriter) WriteInventoryAction(_ protocol.StackRequestAction, _ *History) {}

// History is a record of the slots a request changes, as the bot predicts them.
type History struct {
	operations []change
}

// Revert puts every changed slot back to what the server last said it holds.
func (c *History) Revert() {
	for _, op := range c.operations {
		_ = op.handle.set(op.slot, op.handle.confirmed[op.slot])
	}
}

// Accept makes the changes final, with the counts and stack IDs the server
// answered with.
//
// @param containers The slots from the response. The server names only slots the
// request touched, so one that matches no recorded change is ignored.
func (c *History) Accept(containers []protocol.StackResponseContainerInfo) {
	for _, op := range c.operations {
		it := op.it
		if info, ok := op.answer(containers); ok {
			it = resize(it, int(info.Count))
			if info.Count > 0 {
				it.StackNetworkID = info.StackNetworkID
			}
		}
		_ = op.handle.SetItem(op.slot, it)
	}
}

// Size ...
func (c *History) Size() int {
	return len(c.operations)
}

// change is one slot a request changes.
type change struct {
	slot int
	// it is what the slot holds once the server accepts the request.
	it     protocol.ItemInstance
	handle *Handle
}

// answer finds what the server says about the changed slot.
func (c change) answer(containers []protocol.StackResponseContainerInfo) (protocol.StackResponseSlotInfo, bool) {
	container := playerContainer(c.handle.requestContainer(c.slot))
	for _, info := range containers {
		if playerContainer(info.Container.ContainerID) != container {
			continue
		}
		for _, slot := range info.SlotInfo {
			if int(slot.Slot) == c.slot {
				return slot, true
			}
		}
	}
	return protocol.StackResponseSlotInfo{}, false
}

// playerContainer folds the names the player inventory goes by into one. They
// number its slots alike, and a response need not use the name the request did.
func playerContainer(id byte) byte {
	switch id {
	case protocol.ContainerHotBar, protocol.ContainerCombinedHotBarAndInventory:
		return protocol.ContainerInventory
	}
	return id
}
