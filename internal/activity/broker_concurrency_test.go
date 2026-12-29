package activity

import (
	"sync"
	"testing"
	"time"
)

func TestConcurrentPublishersDeliverToManySubscribers(t *testing.T) {
	const (
		subscriberCount = 40
		publisherCount  = 8
		eventsPerPub    = 80
		eventCount      = publisherCount * eventsPerPub
	)

	broker := NewBroker(eventCount)
	type subscription struct {
		events <-chan Event
		cancel func()
	}
	subs := make([]subscription, subscriberCount)
	var subscribeWG sync.WaitGroup
	for i := range subs {
		subscribeWG.Add(1)
		go func(i int) {
			defer subscribeWG.Done()
			subs[i].events, subs[i].cancel = broker.Subscribe()
		}(i)
	}
	subscribeWG.Wait()
	if got := broker.Subscribers(); got != subscriberCount {
		t.Fatalf("subscribers = %d, want %d", got, subscriberCount)
	}
	defer func() {
		for _, sub := range subs {
			sub.cancel()
		}
	}()

	start := make(chan struct{})
	var publishWG sync.WaitGroup
	for publisher := 0; publisher < publisherCount; publisher++ {
		publishWG.Add(1)
		go func(publisher int) {
			defer publishWG.Done()
			<-start
			for i := 0; i < eventsPerPub; i++ {
				broker.Publish(Event{ID: int64(publisher*eventsPerPub + i + 1)})
			}
		}(publisher)
	}

	close(start)
	published := make(chan struct{})
	go func() {
		publishWG.Wait()
		close(published)
	}()
	select {
	case <-published:
	case <-time.After(10 * time.Second):
		t.Fatal("concurrent publishers deadlocked")
	}

	for subscriber, sub := range subs {
		seen := make(map[int64]struct{}, eventCount)
		for i := 0; i < eventCount; i++ {
			select {
			case event := <-sub.events:
				if _, exists := seen[event.ID]; exists {
					t.Fatalf("subscriber %d received duplicate event %d", subscriber, event.ID)
				}
				seen[event.ID] = struct{}{}
			case <-time.After(5 * time.Second):
				t.Fatalf("subscriber %d received %d/%d events", subscriber, i, eventCount)
			}
		}
		if len(seen) != eventCount {
			t.Fatalf("subscriber %d received %d unique events, want %d", subscriber, len(seen), eventCount)
		}
	}

	for _, sub := range subs {
		sub.cancel()
	}
	if got := broker.Subscribers(); got != 0 {
		t.Fatalf("subscribers after cancellation = %d, want 0", got)
	}
}
