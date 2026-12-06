package upgrade

import (
	"sync"
	"time"
)

type LogEntry struct {
	ID        uint      `json:"id"`
	JobID     string    `json:"job_id"`
	Level     string    `json:"level"`
	Source    string    `json:"source"`
	Message   string    `json:"message"`
	Timestamp time.Time `json:"timestamp"`
}

type Broadcaster struct {
	mu          sync.RWMutex
	subscribers map[string][]chan LogEntry
}

func NewBroadcaster() *Broadcaster {
	return &Broadcaster{
		subscribers: make(map[string][]chan LogEntry),
	}
}

func (b *Broadcaster) Subscribe(jobID string) chan LogEntry {
	ch := make(chan LogEntry, 100)
	b.mu.Lock()
	b.subscribers[jobID] = append(b.subscribers[jobID], ch)
	b.mu.Unlock()
	return ch
}

func (b *Broadcaster) Unsubscribe(jobID string, ch chan LogEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	subs := b.subscribers[jobID]
	for i, s := range subs {
		if s == ch {
			b.subscribers[jobID] = append(subs[:i], subs[i+1:]...)
			close(ch)
			return
		}
	}
}

func (b *Broadcaster) Publish(entry LogEntry) {
	b.mu.RLock()
	subs := b.subscribers[entry.JobID]
	b.mu.RUnlock()
	for _, ch := range subs {
		select {
		case ch <- entry:
		default:
			// subscriber is slow, drop
		}
	}
}
