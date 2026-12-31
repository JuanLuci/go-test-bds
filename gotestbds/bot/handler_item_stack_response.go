package bot

import (
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
)

// ItemStackResponseHandler handlers ItemsStackResponse packet.
type ItemStackResponseHandler struct{}

// Handle ...
func (*ItemStackResponseHandler) Handle(p packet.Packet, b *Bot, a *actor.Actor) error {
	itemStackResponse := p.(*packet.ItemStackResponse)
	for _, response := range itemStackResponse.Responses {
		// Every status but OK is a rejection, not only ItemStackResponseStatusError.
		var err error
		if response.Status != protocol.ItemStackResponseStatusOK {
			err = &ItemStackRequestError{RequestID: response.RequestID, Status: response.Status}
		}
		b.settleItemStackRequest(response.RequestID, response.ContainerInfo, err)
	}
	return nil
}
