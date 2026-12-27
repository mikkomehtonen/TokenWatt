package telemetry

import (
	"testing"
	"time"
)

func TestBrokerCoalescesSlowConsumerWithoutBlocking(t *testing.T) {
	broker := NewBroker(Snapshot{Revision: 0}, 2)
	queue, cancel := broker.Subscribe()
	defer cancel()
	done := make(chan struct{})
	go func() {
		for i := 1; i <= 10; i++ {
			broker.Publish(Snapshot{Revision: uint64(i)})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("broker blocked on a slow consumer")
	}
	if got := len(queue); got != 2 {
		t.Fatalf("queued frames = %d, want bounded capacity 2", got)
	}
	first := <-queue
	second := <-queue
	if first.Revision != 9 || second.Revision != 10 || !second.ResyncRequired {
		t.Fatalf("coalesced frames = %+v and %+v", first, second)
	}
}

func TestBrokerSubscribeGetsInitialSnapshotAndCancelCloses(t *testing.T) {
	broker := NewBroker(Snapshot{Revision: 42}, 1)
	queue, cancel := broker.Subscribe()
	initial := <-queue
	if initial.Revision != 42 {
		t.Fatalf("initial revision = %d", initial.Revision)
	}
	cancel()
	cancel()
	if _, open := <-queue; open {
		t.Fatal("cancelled subscriber queue remains open")
	}
}
