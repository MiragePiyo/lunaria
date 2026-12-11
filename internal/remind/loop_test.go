package remind

import (
	"context"
	"strings"
	"testing"
	"time"
)

type mem struct {
	items []Item
	fired []int64
}

func (m *mem) Due(context.Context, time.Time) ([]Item, error) { return m.items, nil }
func (m *mem) MarkFired(_ context.Context, id int64, _ time.Time) error {
	m.fired = append(m.fired, id)
	return nil
}

func TestFireMentionsTheAuthor(t *testing.T) {
	st := &mem{items: []Item{{ID: 3, DiscordID: "42", ChannelID: "c", Body: "集合"}}}
	var got []string
	Fire(context.Background(), st, func(channelID, text string) error {
		got = append(got, channelID+":"+text)
		return nil
	}, time.Now())
	if len(got) != 1 || !strings.Contains(got[0], "<@42>") || !strings.Contains(got[0], "集合の時間だよ") {
		t.Fatalf("%v", got)
	}
	if len(st.fired) != 1 || st.fired[0] != 3 {
		t.Fatalf("fired %v", st.fired)
	}
}
