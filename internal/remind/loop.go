package remind

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// Item は期限が来た声かけ。
type Item struct {
	ID        int64
	DiscordID string
	ChannelID string
	Body      string
}

// Store は期限の読み出しと、鳴らし済みの印。
type Store interface {
	Due(ctx context.Context, now time.Time) ([]Item, error)
	MarkFired(ctx context.Context, id int64, now time.Time) error
}

// Loop はプロセスが生きているあいだ、期限を見てチャンネルへ書く。
func Loop(ctx context.Context, st Store, send func(channelID, text string) error, every time.Duration) {
	if st == nil || send == nil {
		return
	}
	if every <= 0 {
		every = 20 * time.Second
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	Fire(ctx, st, send, time.Now())
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			Fire(ctx, st, send, now)
		}
	}
}

// Fire は今より前の未処理を、本人へのメンション付きで送る。
func Fire(ctx context.Context, st Store, send func(channelID, text string) error, now time.Time) {
	items, err := st.Due(ctx, now)
	if err != nil {
		slog.Warn("reminder due", "err", err)
		return
	}
	for _, item := range items {
		if item.ChannelID == "" || item.DiscordID == "" {
			continue
		}
		body := item.Body
		if body == "" {
			body = "声かけ"
		}
		text := fmt.Sprintf("<@%s> %sの時間だよ", item.DiscordID, body)
		if err := send(item.ChannelID, text); err != nil {
			slog.Warn("reminder send", "err", err, "id", item.ID)
			continue
		}
		if err := st.MarkFired(ctx, item.ID, now); err != nil {
			slog.Warn("reminder mark", "err", err, "id", item.ID)
		}
	}
}
