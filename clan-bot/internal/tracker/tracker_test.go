package tracker

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"clanbot/internal/store"
)

func TestCooldownAndFlush(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(filepath.Join(t.TempDir(), "t.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clan, err := s.CreateClan(ctx, store.ClanCreate{GuildID: 1, Name: "A", Tag: "A", LeaderID: 7, MaxMembers: 10})
	if err != nil {
		t.Fatal(err)
	}

	tr := New(s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	var touched []Touched
	tr.OnFlush = func(_ context.Context, list []Touched) { touched = list }

	base := time.Now()
	tr.TrackMessage(ctx, Message{GuildID: 1, ChannelID: 2, UserID: 7, Content: "hello", At: base})
	tr.TrackMessage(ctx, Message{GuildID: 1, ChannelID: 2, UserID: 7, Content: "spam!", At: base.Add(time.Second)})
	tr.TrackMessage(ctx, Message{GuildID: 1, ChannelID: 2, UserID: 7, Content: "hi", At: base.Add(2 * time.Second)}) // too short
	tr.TrackMessage(ctx, Message{GuildID: 1, ChannelID: 2, UserID: 7, Content: "later", At: base.Add(20 * time.Second)})
	tr.TrackVoice(ctx, 1, 7, 3, base)
	tr.Flush(ctx)

	st, err := s.UserStats(ctx, 1, 7, 0)
	if err != nil {
		t.Fatal(err)
	}
	if st.Messages != 3 || st.Points != 2+3 || st.Voice != 3 {
		t.Fatalf("stats = %+v", st)
	}
	if len(touched) != 1 || touched[0].ClanID != clan.ID {
		t.Fatalf("touched = %+v", touched)
	}
}
