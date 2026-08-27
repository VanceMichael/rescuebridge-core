package clock

import (
	"testing"
	"time"
)

func TestManualClockCanAdvanceAndSet(t *testing.T) {
	start := time.Date(2026, 8, 27, 1, 2, 3, 0, time.FixedZone("CST", 8*3600))
	clock := NewManual(start)
	if got := clock.Now(); !got.Equal(start.UTC()) {
		t.Fatalf("start: %s", got)
	}
	clock.Advance(90 * time.Second)
	if got := clock.Now(); !got.Equal(start.UTC().Add(90 * time.Second)) {
		t.Fatalf("advance: %s", got)
	}
	clock.Set(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC))
	if got := clock.Now(); got.Day() != 1 {
		t.Fatalf("set: %s", got)
	}
}
