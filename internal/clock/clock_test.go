package clock

import (
	"testing"
	"time"
)

func TestManualClockAndTicker(t *testing.T) {
	start := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	manual := NewManual(start)
	ticker := manual.NewTicker(time.Second)
	defer ticker.Stop()
	if got := manual.Now(); !got.Equal(start) {
		t.Fatalf("Now() = %v, want %v", got, start)
	}
	manual.Advance(time.Second)
	select {
	case got := <-ticker.C():
		if !got.Equal(start.Add(time.Second)) {
			t.Fatalf("tick = %v", got)
		}
	default:
		t.Fatal("Advance did not notify ticker")
	}
	ticker.Stop()
	manual.Advance(time.Second)
	select {
	case <-ticker.C():
		t.Fatal("stopped ticker was notified")
	default:
	}
}
