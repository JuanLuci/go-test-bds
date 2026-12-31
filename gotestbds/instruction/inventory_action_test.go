package instruction

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/login"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
	"github.com/smell-of-curry/go-test-bds/gotestbds/bot"
)

// stackServerConn plays the server side of item stack requests.
type stackServerConn struct {
	inbound  chan packet.Packet
	requests chan protocol.ItemStackRequest
	closed   chan struct{}
	once     sync.Once
	writeErr error
}

func (c *stackServerConn) IdentityData() login.IdentityData {
	return login.IdentityData{Identity: "00000000-0000-0000-0000-000000000002", DisplayName: "test"}
}
func (c *stackServerConn) GameData() minecraft.GameData {
	return minecraft.GameData{EntityRuntimeID: 1, EntityUniqueID: 1, ChunkRadius: 4}
}
func (c *stackServerConn) WritePacket(pk packet.Packet) error {
	request, ok := pk.(*packet.ItemStackRequest)
	if !ok {
		return nil
	}
	if c.writeErr != nil {
		return c.writeErr
	}
	for _, r := range request.Requests {
		c.requests <- r
	}
	return nil
}
func (c *stackServerConn) ReadPacket() (packet.Packet, error) {
	select {
	case pk := <-c.inbound:
		return pk, nil
	case <-c.closed:
		return nil, io.EOF
	}
}
func (c *stackServerConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

// respond answers a request the way BDS does.
func (c *stackServerConn) respond(id int32, status uint8, containers ...protocol.StackResponseContainerInfo) {
	c.inbound <- &packet.ItemStackResponse{Responses: []protocol.ItemStackResponse{{Status: status, RequestID: id, ContainerInfo: containers}}}
}

// nextRequest returns the request the bot just sent.
func (c *stackServerConn) nextRequest(t *testing.T) protocol.ItemStackRequest {
	t.Helper()
	select {
	case r := <-c.requests:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("the bot sent no item stack request")
		return protocol.ItemStackRequest{}
	}
}

// newStackBot starts a bot holding five diamonds in slot 0.
func newStackBot(t *testing.T) (*bot.Bot, *stackServerConn) {
	t.Helper()
	conn := &stackServerConn{
		inbound:  make(chan packet.Packet, 8),
		requests: make(chan protocol.ItemStackRequest, 8),
		closed:   make(chan struct{}),
	}
	b := bot.NewBot(conn, slog.New(slog.DiscardHandler))
	id, _, ok := world.ItemRuntimeID(item.Diamond{})
	if !ok {
		t.Fatal("diamond has no runtime ID")
	}
	b.HandlePacket(&packet.InventorySlot{WindowID: protocol.WindowIDInventory, NewItem: protocol.ItemInstance{
		StackNetworkID: 7,
		Stack:          protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: id}, Count: 5},
	}})
	go b.StartTickLoop()
	t.Cleanup(func() { _ = b.Close() })
	return b, conn
}

// runMove starts moving count items from slot 0 to slot 1.
func runMove(ctx context.Context, b *bot.Bot, count int) <-chan error {
	result := make(chan error, 1)
	go func() {
		result <- (&InventoryAction{
			Action:      Move,
			Count:       count,
			Source:      Slot{Inventory: Inventory, Index: 0},
			Destination: Slot{Inventory: Inventory, Index: 1},
		}).Run(ctx, b)
	}()
	return result
}

func waitResult(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("inventoryAction never returned")
		return nil
	}
}

// slotCounts reads how many items the bot believes slots 0 and 1 hold, both as
// getInventory reports them and as the bot uses them.
func slotCounts(t *testing.T, b *bot.Bot) [2]int {
	t.Helper()
	var counts, reported [2]int
	if err := execute(b, func(a *actor.Actor) error {
		for slot := range counts {
			it, err := a.Inventory().Item(slot)
			if err != nil {
				return err
			}
			counts[slot] = it.Count()
		}
		for _, it := range collectInventoryItems(a, a.Inventory()) {
			reported[it.Slot] = it.Count
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if reported != counts {
		t.Fatalf("getInventory reports %v while the bot holds %v", reported, counts)
	}
	return counts
}

func TestInventoryActionWaitsForAcceptance(t *testing.T) {
	b, conn := newStackBot(t)
	result := runMove(context.Background(), b, 2)
	request := conn.nextRequest(t)

	// An answer to some other request must not settle this one.
	conn.respond(request.RequestID-2, protocol.ItemStackResponseStatusError)
	select {
	case err := <-result:
		t.Fatalf("returned %v before the server answered", err)
	case <-time.After(150 * time.Millisecond):
	}

	conn.respond(request.RequestID, protocol.ItemStackResponseStatusOK)
	if err := waitResult(t, result); err != nil {
		t.Fatal(err)
	}
	if got := slotCounts(t, b); got != [2]int{3, 2} {
		t.Fatalf("slots after an accepted move = %v, want [3 2]", got)
	}
}

func TestInventoryActionReportsRejection(t *testing.T) {
	for _, status := range []uint8{
		protocol.ItemStackResponseStatusError,
		protocol.ItemStackResponseStatusFailedToValidateSrcSlot, // 49, seen on BDS 1.26.70.3
		protocol.ItemStackResponseStatusCannotRemoveItem,        // 65, seen on BDS 1.26.70.3
	} {
		b, conn := newStackBot(t)
		result := runMove(context.Background(), b, 2)
		request := conn.nextRequest(t)
		conn.respond(request.RequestID, status)

		err := waitResult(t, result)
		var rejected *bot.ItemStackRequestError
		if !errors.As(err, &rejected) {
			t.Fatalf("status %d: got error %v, want a rejection", status, err)
		}
		if rejected.Status != status || rejected.RequestID != request.RequestID {
			t.Fatalf("got %+v, want status %d for request %d", rejected, status, request.RequestID)
		}
		if got := slotCounts(t, b); got != [2]int{5, 0} {
			t.Fatalf("status %d: slots after a rejected move = %v, want [5 0]", status, got)
		}
	}
}

func TestInventoryActionTimesOut(t *testing.T) {
	b, conn := newStackBot(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	result := runMove(ctx, b, 2)
	request := conn.nextRequest(t)

	// DeadlineExceeded is what makes Dispatch report a timeout.
	if err := waitResult(t, result); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want a deadline error", err)
	}

	// The caller is gone, but a late rejection still has to undo the move.
	conn.respond(request.RequestID, protocol.ItemStackResponseStatusFailedToValidateSrcSlot)
	deadline := time.Now().Add(5 * time.Second)
	for slotCounts(t, b) != [2]int{5, 0} {
		if time.Now().After(deadline) {
			t.Fatalf("late rejection was not reverted: %v", slotCounts(t, b))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestInventoryActionFailsOnDisconnect(t *testing.T) {
	b, conn := newStackBot(t)
	result := runMove(context.Background(), b, 2)
	conn.nextRequest(t)
	_ = conn.Close()
	if err := waitResult(t, result); err == nil || !strings.Contains(err.Error(), "disconnected") {
		t.Fatalf("got %v, want a disconnect error", err)
	}

	// A bot that is already gone never runs the action at all.
	if err := waitResult(t, runMove(context.Background(), b, 2)); err == nil || !strings.Contains(err.Error(), "disconnected") {
		t.Fatalf("after disconnect: got %v, want a disconnect error", err)
	}
}

func TestInventoryActionReportsWriteFailure(t *testing.T) {
	b, conn := newStackBot(t)
	conn.writeErr = errors.New("broken pipe")
	if err := waitResult(t, runMove(context.Background(), b, 2)); !errors.Is(err, conn.writeErr) {
		t.Fatalf("got %v, want the write error", err)
	}
	if got := slotCounts(t, b); got != [2]int{5, 0} {
		t.Fatalf("slots after a failed send = %v, want [5 0]", got)
	}
}
