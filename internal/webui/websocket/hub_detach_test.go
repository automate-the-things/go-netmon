package websocket

import (
	"context"
	"testing"
)

// TestSubscriberListChangeDuringRound changes a query's subscriber list while
// a round holds it. The round must go on with the list it took: every client
// that stays gets exactly one message, and one that joins waits for the next.
func TestSubscriberListChangeDuringRound(t *testing.T) {
	const query = "up"

	tests := []struct {
		name   string
		change func(hub *Hub, leaver, joiner *Client)
		joins  bool
	}{
		{
			name:   "unsubscribe",
			change: func(hub *Hub, leaver, _ *Client) { hub.Unsubscribe(leaver, query) },
		},
		{
			name:   "disconnect",
			change: func(hub *Hub, leaver, _ *Client) { hub.removeClient(leaver) },
		},
		{
			name: "unsubscribe then another subscribes",
			change: func(hub *Hub, leaver, joiner *Client) {
				hub.Unsubscribe(leaver, query)
				hub.Subscribe(joiner, query)
			},
			joins: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The query runs after the round took its list and before it sends.
			querying := make(chan struct{})
			release := make(chan struct{})
			hub := NewHub(func(context.Context, string) ([]MetricValue, error) {
				querying <- struct{}{}
				<-release
				return []MetricValue{{Value: 1, Timestamp: 1}}, nil
			}, nil)

			clients := make([]*Client, 5)
			for i := range clients {
				clients[i] = NewClient(hub, nil)
				hub.clients[clients[i]] = true
				if !hub.Subscribe(clients[i], query) {
					t.Fatalf("client %d: subscription refused", i)
				}
			}
			const leaver = 2
			joiner := NewClient(hub, nil)

			done := make(chan struct{})
			go func() {
				defer close(done)
				hub.streamMetrics(t.Context())
			}()

			<-querying
			tt.change(hub, clients[leaver], joiner)
			close(release)
			<-done

			for i, client := range clients {
				if i == leaver {
					continue
				}
				if got := collectFrames(t, client); len(got) != 1 {
					t.Errorf("client %d got %d messages of the round, want 1: %+v", i, len(got), got)
				}
			}
			if got := collectFrames(t, joiner); len(got) != 0 {
				t.Errorf("the client that joined got %d messages of a round it was not in, want 0", len(got))
			}

			want := len(clients) - 1
			if tt.joins {
				want++
			}
			if got := len(hub.subscriptions[query]); got != want {
				t.Errorf("%d subscribers after the round, want %d", got, want)
			}
		})
	}
}
