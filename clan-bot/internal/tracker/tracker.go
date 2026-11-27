// Package tracker buffers member activity (messages, voice minutes) in memory and
// flushes it to the store periodically, so a busy server does not cause a write per message.
package tracker

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/disgoorg/snowflake/v2"

	"clanbot/internal/store"
)

type bufKey struct {
	guild snowflake.ID
	user  snowflake.ID
	clan  int64
	day   int64
}

type userKey struct {
	guild snowflake.ID
	user  snowflake.ID
}

// Touched identifies a clan member whose points changed since the last flush.
type Touched struct {
	GuildID snowflake.ID
	UserID  snowflake.ID
	ClanID  int64
}

// Tracker accumulates activity and writes it in batches.
type Tracker struct {
	store *store.Store
	log   *slog.Logger

	mu      sync.Mutex
	buf     map[bufKey]*store.Delta
	lastMsg map[userKey]time.Time
	touched map[Touched]struct{}

	// CheckLength enables the minimum message length rule. It needs the Message Content intent;
	// without it Discord sends empty content, so the rule must be off.
	CheckLength bool

	// OnFlush is called (in the flushing goroutine) with the clan members whose points
	// changed, after their activity has been persisted. Used for automatic rank promotion.
	OnFlush func(ctx context.Context, touched []Touched)
}

// New creates a tracker.
func New(s *store.Store, log *slog.Logger) *Tracker {
	return &Tracker{
		CheckLength: true,
		store:       s,
		log:         log,
		buf:         make(map[bufKey]*store.Delta),
		lastMsg:     make(map[userKey]time.Time),
		touched:     make(map[Touched]struct{}),
	}
}

// Message is the information the tracker needs about a guild message.
type Message struct {
	GuildID        snowflake.ID
	ChannelID      snowflake.ID
	ParentID       snowflake.ID // parent channel for threads (0 otherwise)
	UserID         snowflake.ID
	Content        string
	HasAttachments bool
	At             time.Time
}

// TrackMessage counts a message if it passes the guild rules (ignored channels, minimum
// length). Points are only awarded once per cooldown window to make spamming useless.
func (t *Tracker) TrackMessage(ctx context.Context, m Message) {
	st, err := t.store.Settings(ctx, m.GuildID)
	if err != nil {
		t.log.Warn("tracker: settings", slog.Any("err", err))
		return
	}
	if st.IsIgnored(m.ChannelID) || (m.ParentID != 0 && st.IsIgnored(m.ParentID)) {
		return
	}
	if t.CheckLength && utf8.RuneCountInString(strings.TrimSpace(m.Content)) < st.MsgMinLength && !m.HasAttachments {
		return
	}
	clanID, err := t.store.ClanIDOf(ctx, m.GuildID, m.UserID)
	if err != nil {
		t.log.Warn("tracker: clan lookup", slog.Any("err", err))
		return
	}

	uk := userKey{m.GuildID, m.UserID}
	points := 0
	t.mu.Lock()
	defer t.mu.Unlock()
	if last, ok := t.lastMsg[uk]; !ok || m.At.Sub(last) >= time.Duration(st.MsgCooldown)*time.Second {
		t.lastMsg[uk] = m.At
		points = st.MsgPoints
	}
	d := t.delta(m.GuildID, m.UserID, clanID, t.store.Day(m.At))
	d.Messages++
	d.Points += points
	if clanID != 0 && points != 0 {
		t.touched[Touched{m.GuildID, m.UserID, clanID}] = struct{}{}
	}
}

// TrackVoice credits voice minutes to a user.
func (t *Tracker) TrackVoice(ctx context.Context, guildID, userID snowflake.ID, minutes int, at time.Time) {
	st, err := t.store.Settings(ctx, guildID)
	if err != nil {
		return
	}
	clanID, err := t.store.ClanIDOf(ctx, guildID, userID)
	if err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	d := t.delta(guildID, userID, clanID, t.store.Day(at))
	d.Voice += minutes
	d.Points += minutes * st.VoicePoints
	if clanID != 0 && st.VoicePoints != 0 {
		t.touched[Touched{guildID, userID, clanID}] = struct{}{}
	}
}

// must be called with t.mu held
func (t *Tracker) delta(guildID, userID snowflake.ID, clanID, day int64) *store.Delta {
	k := bufKey{guildID, userID, clanID, day}
	d, ok := t.buf[k]
	if !ok {
		d = &store.Delta{GuildID: guildID, UserID: userID, ClanID: clanID, Day: day}
		t.buf[k] = d
	}
	return d
}

// Flush writes the buffered activity. On failure the data is merged back for the next attempt.
func (t *Tracker) Flush(ctx context.Context) {
	t.mu.Lock()
	if len(t.buf) == 0 {
		t.mu.Unlock()
		return
	}
	buf := t.buf
	touched := t.touched
	t.buf = make(map[bufKey]*store.Delta, len(buf))
	t.touched = make(map[Touched]struct{})
	// forget cooldown entries that cannot matter anymore
	cutoff := time.Now().Add(-10 * time.Minute)
	for k, v := range t.lastMsg {
		if v.Before(cutoff) {
			delete(t.lastMsg, k)
		}
	}
	t.mu.Unlock()

	deltas := make([]store.Delta, 0, len(buf))
	for _, d := range buf {
		deltas = append(deltas, *d)
	}
	if err := t.store.ApplyDeltas(ctx, deltas); err != nil {
		t.log.Error("tracker: flush failed, will retry", slog.Any("err", err), slog.Int("rows", len(deltas)))
		t.mu.Lock()
		for k, d := range buf {
			cur := t.delta(k.guild, k.user, k.clan, k.day)
			cur.Messages += d.Messages
			cur.Voice += d.Voice
			cur.Points += d.Points
		}
		for k := range touched {
			t.touched[k] = struct{}{}
		}
		t.mu.Unlock()
		return
	}
	if t.OnFlush != nil && len(touched) > 0 {
		list := make([]Touched, 0, len(touched))
		for k := range touched {
			list = append(list, k)
		}
		t.OnFlush(ctx, list)
	}
}

// Run flushes every interval until ctx is cancelled, then flushes one last time.
func (t *Tracker) Run(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			final, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			t.Flush(final)
			cancel()
			return
		case <-tick.C:
			t.Flush(ctx)
		}
	}
}
