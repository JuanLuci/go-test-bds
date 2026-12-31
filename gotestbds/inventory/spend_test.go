package inventory

import (
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// TestSpend uses up an item that no local table knows, such as an add-on's.
func TestSpend(t *testing.T) {
	h := NewHandle(1, protocol.WindowIDInventory, nil)
	it := protocol.ItemInstance{StackNetworkID: 7}
	it.Stack.NetworkID, it.Stack.Count = 30001, 2
	if err := h.SetItem(0, it); err != nil {
		t.Fatal(err)
	}
	for _, want := range []uint16{1, 0} {
		if err := h.Spend(0); err != nil {
			t.Fatal(err)
		}
		if got := h.RawStack(0); got.Count != want || (want == 0) != (got.NetworkID == 0) {
			t.Fatalf("want %d left, got %+v", want, got)
		}
	}
}
