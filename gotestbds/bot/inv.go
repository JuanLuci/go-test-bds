package bot

import (
	"context"
	"errors"
	"fmt"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
	"github.com/smell-of-curry/go-test-bds/gotestbds/inventory"
)

// invByID returns inventory by it id.
func (b *Bot) invByID(id uint32) *inventory.Handle {
	switch id {
	case protocol.WindowIDInventory:
		return b.a.Inventory()
	case protocol.WindowIDOffHand:
		return b.a.Offhand()
	case protocol.WindowIDArmour:
		return b.a.Armour().Inventory()
	case protocol.WindowIDUI:
		return b.a.UiInv()
	case b.currentContainerID:
		if b.currentContainer != nil {
			return b.currentContainer.Inventory()
		}
	}
	return nil
}

// ItemStackRequestError is returned when the server rejected an item stack request.
type ItemStackRequestError struct {
	RequestID int32
	// Status is one of the protocol.ItemStackResponseStatus constants.
	Status uint8
}

// Error ...
func (e *ItemStackRequestError) Error() string {
	return fmt.Sprintf("server rejected item stack request %d with status %d (%s)", e.RequestID, e.Status, stackStatusName(e.Status))
}

// itemStackRequest is a request the server has not answered yet.
type itemStackRequest struct {
	id      int32
	changes *inventory.History
	// result receives exactly one value, nil once the server accepts the request.
	// It is buffered so the tick loop never waits for a caller that gave up.
	result chan error
}

// WriteInventoryAction implement inventory.ActionWriter.
func (b *Bot) WriteInventoryAction(action protocol.StackRequestAction, changes *inventory.History) {
	// decrementing currentRequestID by 2, cause that's how vanilla client does it.
	// Client request IDs are negative and odd (-1, -3, ...); BDS kicks on even ones.
	if b.currentRequestID == 0 {
		b.currentRequestID = 1
	}
	b.currentRequestID -= 2
	request := &itemStackRequest{id: b.currentRequestID, changes: changes, result: make(chan error, 1)}
	b.pendingItemStackRequests[request.id] = request
	if b.startedItemStackRequests != nil {
		*b.startedItemStackRequests = append(*b.startedItemStackRequests, request)
	}

	err := b.conn.WritePacket(&packet.ItemStackRequest{Requests: []protocol.ItemStackRequest{
		{
			RequestID: request.id,
			Actions:   []protocol.StackRequestAction{action},
		},
	}})
	if err != nil {
		b.settleItemStackRequest(request.id, nil, fmt.Errorf("error sending item stack request %d: %w", request.id, err))
	}
}

// settleItemStackRequest resolves a pending request. Its local changes take the
// counts and stack IDs in containers, or are undone when err is not nil. An ID
// that is not pending is ignored.
func (b *Bot) settleItemStackRequest(id int32, containers []protocol.StackResponseContainerInfo, err error) {
	request, ok := b.pendingItemStackRequests[id]
	if !ok {
		return
	}
	delete(b.pendingItemStackRequests, id)
	if err != nil {
		request.changes.Revert()
	} else {
		request.changes.Accept(containers)
	}
	request.result <- err
}

// ExecuteInventoryAction runs fn on the Actor and waits until the server has
// answered every item stack request fn made.
//
// A request that outlives ctx stays pending, so a late rejection still undoes
// the local change.
//
// @param ctx Bounds the wait.
// @param fn Work that moves items through an inventory.Handle.
// @returns an *ItemStackRequestError on a rejection, an error wrapping ctx.Err()
// when no answer came in time, and an error when the bot disconnects first.
func (b *Bot) ExecuteInventoryAction(ctx context.Context, fn func(*actor.Actor) error) error {
	var requests []*itemStackRequest
	started := make(chan error, 1)
	b.Execute(func(a *actor.Actor) {
		if err := ctx.Err(); err != nil {
			started <- fmt.Errorf("gave up before the inventory action ran: %w", err)
			return
		}
		b.startedItemStackRequests = &requests
		defer func() { b.startedItemStackRequests = nil }()
		started <- fn(a)
	})
	if err := b.await(ctx, started, "the inventory action ran"); err != nil {
		return err
	}
	if len(requests) == 0 {
		return errors.New("the inventory action sent no item stack request")
	}

	for _, request := range requests {
		if err := b.await(ctx, request.result, fmt.Sprintf("the server answered item stack request %d", request.id)); err != nil {
			return err
		}
	}
	return nil
}

// await receives from result, giving up when ctx ends or the bot disconnects.
// A result that is already there wins over either.
func (b *Bot) await(ctx context.Context, result <-chan error, event string) error {
	var gaveUp error
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		gaveUp = fmt.Errorf("gave up before %s: %w", event, ctx.Err())
	case <-b.closed:
		gaveUp = fmt.Errorf("bot disconnected before %s", event)
	}
	select {
	case err := <-result:
		return err
	default:
		return gaveUp
	}
}
