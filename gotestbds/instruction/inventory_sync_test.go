package instruction

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/bot"
)

// customItem is a network ID the bot's item table does not know.
const customItem int32 = 9001

// chestWindow is the window the tests open a chest in.
const chestWindow = 3

func changed(container byte, slots ...protocol.StackResponseSlotInfo) protocol.StackResponseContainerInfo {
	return protocol.StackResponseContainerInfo{Container: protocol.FullContainerName{ContainerID: container}, SlotInfo: slots}
}

func slotInfo(slot, count byte, id int32) protocol.StackResponseSlotInfo {
	return protocol.StackResponseSlotInfo{Slot: slot, HotbarSlot: slot, Count: count, StackNetworkID: id}
}

func itemOf(networkID, stackID int32, count uint16) protocol.ItemInstance {
	return protocol.ItemInstance{StackNetworkID: stackID, Stack: protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: networkID}, Count: count}}
}

// openChest opens a chest that holds content.
func openChest(b *bot.Bot, content ...protocol.ItemInstance) {
	b.HandlePacket(&packet.ContainerOpen{WindowID: chestWindow, ContainerType: protocol.ContainerTypeContainer, ContainerEntityUniqueID: -1})
	b.HandlePacket(&packet.InventoryContent{WindowID: chestWindow, Content: content})
}

// observe runs an observation instruction and returns the JSON a caller gets.
func observe(t *testing.T, b *bot.Bot, i interface {
	Instruction
	Data() any
}) string {
	t.Helper()
	if err := i.Run(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(i.Data())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertObserved(t *testing.T, b *bot.Bot, inventory, container string) {
	t.Helper()
	if got, want := observe(t, b, &GetInventory{}), `{"heldSlot":0,"items":`+inventory+`}`; got != want {
		t.Errorf("getInventory = %s\nwant %s", got, want)
	}
	if got, want := observe(t, b, &GetContainer{}), `{"type":"chest","pos":{"x":0,"y":0,"z":0},"slots":0,"items":`+container+`}`; got != want {
		t.Errorf("getContainer = %s\nwant %s", got, want)
	}
	if t.Failed() {
		t.FailNow()
	}
}

// move starts a move and returns the request the server got for it.
func move(t *testing.T, b *bot.Bot, conn *stackServerConn, count int, from, to Slot) (protocol.ItemStackRequest, <-chan error) {
	t.Helper()
	result := make(chan error, 1)
	go func() {
		result <- (&InventoryAction{Action: Move, Count: count, Source: from, Destination: to}).Run(context.Background(), b)
	}()
	return conn.nextRequest(t), result
}

// TestMovesKeepObservationsCurrent moves an item the bot cannot decode between
// the player inventory and a chest, with the server changing counts and IDs.
func TestMovesKeepObservationsCurrent(t *testing.T) {
	b, conn := newStackBot(t)
	b.HandlePacket(&packet.InventorySlot{WindowID: protocol.WindowIDInventory, NewItem: itemOf(customItem, 7, 5)})
	openChest(b)
	chest0, chest1, slot10 := Slot{Inventory: Container}, Slot{Inventory: Container, Index: 1}, Slot{Inventory: Inventory, Index: 10}

	request, result := move(t, b, conn, 3, Slot{Inventory: Inventory}, chest0)
	conn.respond(request.RequestID, protocol.ItemStackResponseStatusOK,
		changed(protocol.ContainerHotBar, slotInfo(0, 2, 7)),
		changed(protocol.ContainerLevelEntity, slotInfo(0, 3, 21)))
	if err := waitResult(t, result); err != nil {
		t.Fatal(err)
	}
	assertObserved(t, b, `[{"slot":0,"name":"unknown:9001","count":2}]`, `[{"slot":0,"name":"unknown:9001","count":3}]`)

	// The new stack is known by the ID the server gave it, and the server has the
	// last word on the count: here it only had room for one of the two.
	request, result = move(t, b, conn, 2, chest0, slot10)
	if got := request.Actions[0].(*protocol.PlaceStackRequestAction).Source.StackNetworkID; got != 21 {
		t.Fatalf("second move names stack %d, want 21", got)
	}
	conn.respond(request.RequestID, protocol.ItemStackResponseStatusOK,
		changed(protocol.ContainerLevelEntity, slotInfo(0, 2, 21)),
		changed(protocol.ContainerInventory, slotInfo(10, 1, 22)))
	if err := waitResult(t, result); err != nil {
		t.Fatal(err)
	}
	assertObserved(t, b, `[{"slot":0,"name":"unknown:9001","count":2},{"slot":10,"name":"unknown:9001","count":1}]`, `[{"slot":0,"name":"unknown:9001","count":2}]`)

	// A rejection leaves both sides as they were, IDs included.
	request, result = move(t, b, conn, 2, chest0, slot10)
	conn.respond(request.RequestID, protocol.ItemStackResponseStatusError)
	if err := waitResult(t, result); err == nil {
		t.Fatal("a rejected move succeeded")
	}
	assertObserved(t, b, `[{"slot":0,"name":"unknown:9001","count":2},{"slot":10,"name":"unknown:9001","count":1}]`, `[{"slot":0,"name":"unknown:9001","count":2}]`)

	// Emptying a slot removes it from the listing.
	request, result = move(t, b, conn, 2, chest0, chest1)
	if got := request.Actions[0].(*protocol.PlaceStackRequestAction).Source.StackNetworkID; got != 21 {
		t.Fatalf("move after a rejection names stack %d, want 21", got)
	}
	conn.respond(request.RequestID, protocol.ItemStackResponseStatusOK,
		changed(protocol.ContainerLevelEntity, slotInfo(0, 0, 0), slotInfo(1, 2, 23)))
	if err := waitResult(t, result); err != nil {
		t.Fatal(err)
	}
	assertObserved(t, b, `[{"slot":0,"name":"unknown:9001","count":2},{"slot":10,"name":"unknown:9001","count":1}]`, `[{"slot":1,"name":"unknown:9001","count":2}]`)
}

// TestMoveOntoSameItem merges two stacks. BDS rejects the request with status 50
// when it does not name the stack that is already in the destination.
func TestMoveOntoSameItem(t *testing.T) {
	b, conn := newStackBot(t)
	b.HandlePacket(&packet.InventorySlot{WindowID: protocol.WindowIDInventory, NewItem: itemOf(customItem, 7, 5)})
	b.HandlePacket(&packet.InventorySlot{WindowID: protocol.WindowIDInventory, Slot: 1, NewItem: itemOf(customItem, 8, 4)})

	request, result := move(t, b, conn, 2, Slot{Inventory: Inventory}, Slot{Inventory: Inventory, Index: 1})
	if got := request.Actions[0].(*protocol.PlaceStackRequestAction).Destination.StackNetworkID; got != 8 {
		t.Fatalf("the move names destination stack %d, want 8", got)
	}
	conn.respond(request.RequestID, protocol.ItemStackResponseStatusOK)
	if err := waitResult(t, result); err != nil {
		t.Fatal(err)
	}
	if got, want := observe(t, b, &GetInventory{}), `{"heldSlot":0,"items":[{"slot":0,"name":"unknown:9001","count":3},{"slot":1,"name":"unknown:9001","count":6}]}`; got != want {
		t.Fatalf("getInventory = %s\nwant %s", got, want)
	}
}

// TestRejectionKeepsNewerServerSlot covers a slot the server rewrote while a
// move out of it was still waiting for its answer.
func TestRejectionKeepsNewerServerSlot(t *testing.T) {
	b, conn := newStackBot(t)
	request, result := move(t, b, conn, 2, Slot{Inventory: Inventory}, Slot{Inventory: Inventory, Index: 1})
	b.HandlePacket(&packet.InventorySlot{WindowID: protocol.WindowIDInventory, NewItem: itemOf(customItem, 30, 9)})
	conn.respond(request.RequestID, protocol.ItemStackResponseStatusError)
	if err := waitResult(t, result); err == nil {
		t.Fatal("a rejected move succeeded")
	}
	if got, want := observe(t, b, &GetInventory{}), `{"heldSlot":0,"items":[{"slot":0,"name":"unknown:9001","count":9}]}`; got != want {
		t.Fatalf("getInventory = %s\nwant %s", got, want)
	}
}

// TestOverlappingMoves sends a second move before the first is answered.
func TestOverlappingMoves(t *testing.T) {
	ok, failed := uint8(protocol.ItemStackResponseStatusOK), uint8(protocol.ItemStackResponseStatusError)
	for name, tt := range map[string]struct {
		first, second uint8
		want          [2]int
	}{
		"both accepted":  {ok, ok, [2]int{2, 3}},
		"first rejected": {failed, ok, [2]int{4, 1}},
		"last rejected":  {ok, failed, [2]int{3, 2}},
		"both rejected":  {failed, failed, [2]int{5, 0}},
	} {
		t.Run(name, func(t *testing.T) {
			b, conn := newStackBot(t)
			source, destination := Slot{Inventory: Inventory}, Slot{Inventory: Inventory, Index: 1}
			first, firstResult := move(t, b, conn, 2, source, destination)
			second, secondResult := move(t, b, conn, 1, source, destination)

			held, moved := byte(5), byte(0)
			for _, answer := range []struct {
				id     int32
				status uint8
				count  byte
				result <-chan error
			}{{first.RequestID, tt.first, 2, firstResult}, {second.RequestID, tt.second, 1, secondResult}} {
				if answer.status == ok {
					held, moved = held-answer.count, moved+answer.count
					conn.respond(answer.id, ok, changed(protocol.ContainerHotBar, slotInfo(0, held, 7), slotInfo(1, moved, 8)))
				} else {
					conn.respond(answer.id, answer.status)
				}
				if err := waitResult(t, answer.result); (err == nil) != (answer.status == ok) {
					t.Fatalf("status %d gave %v", answer.status, err)
				}
			}
			if got := slotCounts(t, b); got != tt.want {
				t.Fatalf("slots = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGetContainer(t *testing.T) {
	b, _ := newStackBot(t)
	if got := observe(t, b, &GetContainer{}); got != "null" {
		t.Fatalf("with nothing open: %s, want null", got)
	}

	openChest(b, protocol.ItemInstance{}, itemOf(customItem, 40, 6))
	if got, want := observe(t, b, &GetContainer{}), `{"type":"chest","pos":{"x":0,"y":0,"z":0},"slots":2,"items":[{"slot":1,"name":"unknown:9001","count":6}]}`; got != want {
		t.Fatalf("getContainer = %s\nwant %s", got, want)
	}

	if err := (&CloseContainer{}).Run(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	if got := observe(t, b, &GetContainer{}); got != "null" {
		t.Fatalf("after closing: %s, want null", got)
	}
}
