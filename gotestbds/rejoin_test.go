package gotestbds

import (
	"errors"
	"testing"
	"time"
)

func TestWithinGivesUpOnWhatIsStuck(t *testing.T) {
	stuck := make(chan struct{})
	defer close(stuck)
	if _, err := within(10*time.Millisecond, func() (int, error) { <-stuck; return 1, nil }); !errors.Is(err, errStuck) {
		t.Errorf("stuck: got %v", err)
	}
	failed := errors.New("failed")
	if got, err := within(time.Minute, func() (int, error) { return 2, failed }); got != 2 || !errors.Is(err, failed) {
		t.Errorf("done in time: got %v, %v", got, err)
	}
}
