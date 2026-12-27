package telemetry

import "sync"

// Broker fans immutable snapshots out to bounded consumer queues. Publishing
// never waits for a slow consumer; a full queue is coalesced to the newest
// snapshot and marked for resynchronization.
type Broker struct {
	mu          sync.Mutex
	current     Snapshot
	capacity    int
	nextID      uint64
	subscribers map[uint64]chan Snapshot
}

// NewBroker creates a broker with a bounded queue capacity per subscriber.
func NewBroker(initial Snapshot, capacity int) *Broker {
	if capacity <= 0 {
		panic("telemetry: subscriber capacity must be positive")
	}
	return &Broker{
		current:     initial,
		capacity:    capacity,
		subscribers: make(map[uint64]chan Snapshot),
	}
}

// Publish offers a snapshot to every subscriber without blocking.
func (b *Broker) Publish(snapshot Snapshot) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.current = snapshot
	for _, queue := range b.subscribers {
		select {
		case queue <- snapshot:
		default:
			// Drop the oldest queued frame, then offer the newest state. The
			// resync flag tells clients not to treat the gap as a complete stream.
			select {
			case <-queue:
			default:
			}
			latest := snapshot
			latest.ResyncRequired = true
			select {
			case queue <- latest:
			default:
			}
		}
	}
}

// Subscribe returns a queue containing the current snapshot immediately. The
// returned cancel function is idempotent and closes the queue after removal.
func (b *Broker) Subscribe() (<-chan Snapshot, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	id := b.nextID
	queue := make(chan Snapshot, b.capacity)
	queue <- b.current
	b.subscribers[id] = queue
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			if queued, ok := b.subscribers[id]; ok {
				delete(b.subscribers, id)
				close(queued)
			}
		})
	}
	return queue, cancel
}
