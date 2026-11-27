package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"clanbot/internal/store"
	"clanbot/internal/tracker"
)

// onMessage feeds guild messages into the activity tracker.
func (b *Bot) onMessage(e *events.GuildMessageCreate) {
	m := e.Message
	if m.Author.Bot || m.Author.System || m.WebhookID != nil {
		return
	}
	if m.Type != discord.MessageTypeDefault && m.Type != discord.MessageTypeReply {
		return
	}
	var parent snowflake.ID
	if ch, ok := b.Client.Caches.Channel(e.ChannelID); ok {
		if p := ch.ParentID(); p != nil {
			parent = *p
		}
	}
	b.Tracker.TrackMessage(context.Background(), tracker.Message{
		GuildID:        e.GuildID,
		ChannelID:      e.ChannelID,
		ParentID:       parent,
		UserID:         m.Author.ID,
		Content:        m.Content,
		HasAttachments: len(m.Attachments) > 0 || len(m.StickerItems) > 0,
		At:             m.CreatedAt,
	})
}

// RunVoice credits one voice minute per minute to every eligible user in voice.
// Eligible: not deafened, not in the AFK channel, not in an ignored channel, and at least
// VoiceMinUsers eligible humans share the channel.
func (b *Bot) RunVoice(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			b.voiceTick(ctx, now)
		}
	}
}

func (b *Bot) voiceTick(ctx context.Context, now time.Time) {
	type guildInfo struct {
		id  snowflake.ID
		afk snowflake.ID
	}
	var guilds []guildInfo
	for g := range b.Client.Caches.Guilds() {
		gi := guildInfo{id: g.ID}
		if g.AfkChannelID != nil {
			gi.afk = *g.AfkChannelID
		}
		guilds = append(guilds, gi)
	}
	for _, g := range guilds {
		st, err := b.Store.Settings(ctx, g.id)
		if err != nil || st.VoicePoints == 0 {
			continue
		}
		var states []discord.VoiceState
		for vs := range b.Client.Caches.VoiceStates(g.id) {
			states = append(states, vs)
		}
		byChannel := map[snowflake.ID][]snowflake.ID{}
		for _, vs := range states {
			if vs.ChannelID == nil || *vs.ChannelID == g.afk || vs.SelfDeaf || vs.GuildDeaf || vs.Suppress {
				continue
			}
			ch := *vs.ChannelID
			if st.IsIgnored(ch) {
				continue
			}
			if c, ok := b.Client.Caches.Channel(ch); ok {
				if p := c.ParentID(); p != nil && st.IsIgnored(*p) {
					continue
				}
			}
			if m, ok := b.Client.Caches.Member(g.id, vs.UserID); ok && m.User.Bot {
				continue
			}
			byChannel[ch] = append(byChannel[ch], vs.UserID)
		}
		for _, users := range byChannel {
			if len(users) < st.VoiceMinUsers {
				continue
			}
			for _, u := range users {
				b.Tracker.TrackVoice(ctx, g.id, u, 1, now)
			}
		}
	}
}

// onMemberLeave removes leavers from their clan and hands leadership over if needed.
func (b *Bot) onMemberLeave(e *events.GuildMemberLeave) {
	ctx := context.Background()
	m, err := b.Store.Member(ctx, e.GuildID, e.User.ID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			b.Log.Warn("member leave lookup", slog.Any("err", err))
		}
		return
	}
	c, err := b.Store.Clan(ctx, m.ClanID)
	if err != nil {
		return
	}
	if _, err := b.Store.RemoveMember(ctx, e.GuildID, e.User.ID); err != nil {
		b.Log.Warn("member leave remove", slog.Any("err", err))
		return
	}
	b.audit(ctx, c, 0, e.User.ID, actLeave, "غادر السيرفر")
	if m.Rank.IsLeader {
		b.handleLeaderGone(ctx, c)
	}
}

// handleLeaderGone promotes the most senior member to leader, or marks the clan leaderless.
func (b *Bot) handleLeaderGone(ctx context.Context, c store.Clan) {
	succ, err := b.Store.SuccessorCandidate(ctx, c.ID)
	if errors.Is(err, store.ErrNotFound) {
		if err := b.Store.ClearLeader(ctx, c.ID); err != nil {
			b.Log.Warn("clear leader", slog.Any("err", err))
		}
		b.audit(ctx, c, 0, 0, actLeaderGone, "الكلان صار بدون أعضاء ولا قائد. عيّن قائد بـ `/manage setleader` أو احذفه.")
		return
	}
	if err != nil {
		b.Log.Warn("successor lookup", slog.Any("err", err))
		return
	}
	ch, err := b.Store.TransferLeadership(ctx, c.ID, succ.UserID)
	if err != nil {
		b.Log.Warn("auto transfer", slog.Any("err", err))
		return
	}
	_ = b.swapRankRoles(ctx, c.GuildID, succ.UserID, ch.PrevRank, ch.LeaderRank)
	b.audit(ctx, c, 0, succ.UserID, actLeaderGone, "القيادة انتقلت تلقائياً لأعلى عضو رتبة: "+mention(succ.UserID))
	b.dm(succ.UserID, msg(box(colorGold, "👑 صرت قائد "+c.Display(),
		"القائد السابق طلع، وانتقلت لك القيادة لأنك أعلى رتبة. استخدم `/clan panel` لإدارة الكلان.")))
}

// onRoleDelete forgets Discord roles that were deleted.
func (b *Bot) onRoleDelete(e *events.RoleDelete) {
	if err := b.Store.ClearRoleReferences(context.Background(), e.GuildID, e.RoleID); err != nil {
		b.Log.Warn("clear role references", slog.Any("err", err))
	}
}

// autoPromote is called by the tracker after each flush with the members whose points changed.
// A member is promoted to the most senior rank whose threshold they reached (never demoted).
func (b *Bot) autoPromote(ctx context.Context, touched []tracker.Touched) {
	ranksCache := map[int64][]store.Rank{}
	for _, t := range touched {
		ranks, ok := ranksCache[t.ClanID]
		if !ok {
			var err error
			ranks, err = b.Store.Ranks(ctx, t.ClanID)
			if err != nil {
				continue
			}
			ranksCache[t.ClanID] = ranks
		}
		m, err := b.Store.Member(ctx, t.GuildID, t.UserID)
		if err != nil || m.ClanID != t.ClanID || m.Rank.IsLeader {
			continue
		}
		var candidates []store.Rank
		for _, r := range ranks {
			if !r.IsLeader && r.MinPoints > 0 && r.Level > m.Rank.Level {
				candidates = append(candidates, r)
			}
		}
		if len(candidates) == 0 {
			continue
		}
		pts, err := b.Store.UserClanPoints(ctx, t.GuildID, t.UserID, t.ClanID)
		if err != nil {
			continue
		}
		var target store.Rank
		for _, r := range candidates { // ranks are sorted by level desc: first match is the most senior
			if pts >= r.MinPoints {
				target = r
				break
			}
		}
		if target.ID == 0 {
			continue
		}
		if _, _, err := b.Store.SetMemberRank(ctx, t.GuildID, t.UserID, target.ID); err != nil {
			continue
		}
		c, err := b.Store.Clan(ctx, t.ClanID)
		if err != nil {
			continue
		}
		_ = b.swapRankRoles(ctx, t.GuildID, t.UserID, m.Rank, target)
		b.audit(ctx, c, 0, t.UserID, actAutoPromote, fmt.Sprintf("%s ← %s (وصل %s نقطة)", m.Rank.Label(), target.Label(), num(pts)))
		b.dm(t.UserID, msg(box(colorGold, "🎖️ ترقية تلقائية!",
			fmt.Sprintf("مبروك! تفاعلك في **%s** وصلك لرتبة **%s** (%s نقطة). كمّل 💪", c.Display(), target.Label(), num(pts)))))
	}
}
