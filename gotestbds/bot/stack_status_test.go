package bot

import (
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// TestStackStatusName fails when the protocol gains or loses a status, which
// would shift the names after it.
func TestStackStatusName(t *testing.T) {
	if last := protocol.ItemStackResponseStatusScreenStackError; len(stackStatusNames) != last+1 {
		t.Fatalf("%d names for %d statuses", len(stackStatusNames), last+1)
	}
	for status, want := range map[uint8]string{
		protocol.ItemStackResponseStatusRequestAlreadyInProgress: "RequestAlreadyInProgress",
		protocol.ItemStackResponseStatusFailedToValidateDstSlot:  "FailedToValidateDstSlot",
		protocol.ItemStackResponseStatusCannotPlaceItem:          "CannotPlaceItem",
		protocol.ItemStackResponseStatusScreenStackError:         "ScreenStackError",
		255: "unknown reason 255",
	} {
		if got := stackStatusName(status); got != want {
			t.Errorf("status %d: want %s, got %s", status, want, got)
		}
	}
	err := &ItemStackRequestError{RequestID: -3, Status: protocol.ItemStackResponseStatusCannotPlaceItem}
	if want := "server rejected item stack request -3 with status 55 (CannotPlaceItem)"; err.Error() != want {
		t.Errorf("want %q, got %q", want, err)
	}
}
