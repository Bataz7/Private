package bot

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"clanbot/internal/store"
)

const (
	lbClans   = "clans"
	lbMembers = "members"
)

func (b *Bot) clanBoard(ctx context.Context, guildID snowflake.ID, period store.Period, limit int) (string, error) {
	board, err := b.Store.ClanLeaderboard(ctx, guildID, b.Store.SinceDay(period))
	if err != nil {
		return "", err
	}
	if len(board) == 0 {
		return "ما فيه كلانات للحين.", nil
	}
	var lines []string
	for i, s := range board {
		if i >= limit {
			break
		}
		name := s.Clan.Display()
		if i < 3 {
			name = "**" + name + "**"
		}
		lines = append(lines, fmt.Sprintf("%s %s — ⭐ **%s**\n-# 👥 %d • 💬 %s • 🎙️ %s • 👑 %s",
			medal(i), name, num(s.Stats.Points), s.Members, num(s.Stats.Messages), minutes(s.Stats.Voice), leaderMention(s.Clan)))
	}
	return strings.Join(lines, "\n"), nil
}

func (b *Bot) memberBoard(ctx context.Context, guildID snowflake.ID, clanID int64, period store.Period, limit int) (string, error) {
	board, err := b.Store.MemberLeaderboard(ctx, guildID, clanID, b.Store.SinceDay(period), limit)
	if err != nil {
		return "", err
	}
	tags := map[int64]string{}
	var lines []string
	for i, u := range board {
		if u.Stats.Points <= 0 && clanID == 0 {
			continue
		}
		extra := ""
		if clanID == 0 && u.ClanID != 0 {
			tag, ok := tags[u.ClanID]
			if !ok {
				if c, err := b.Store.Clan(ctx, u.ClanID); err == nil {
					tag = "`" + c.Tag + "` "
				}
				tags[u.ClanID] = tag
			}
			extra = tag
		}
		lines = append(lines, fmt.Sprintf("%s %s%s — ⭐ **%s**\n-# 💬 %s • 🎙️ %s",
			medal(i), extra, mention(u.UserID), num(u.Stats.Points), num(u.Stats.Messages), minutes(u.Stats.Voice)))
	}
	if len(lines) == 0 {
		return "ما فيه تفاعل في هذي الفترة.", nil
	}
	return strings.Join(lines, "\n"), nil
}

// leaderboardView renders an interactive leaderboard.
func (b *Bot) leaderboardView(ctx context.Context, guildID snowflake.ID, kind string, period store.Period, clanID int64) ([]discord.LayoutComponent, error) {
	var title, body string
	var err error
	color := colorGold
	thumb := ""
	if kind == lbMembers {
		title = "## 🌟 ترتيب الأعضاء"
		if clanID != 0 {
			c, cerr := b.Store.Clan(ctx, clanID)
			if cerr != nil || c.GuildID != guildID {
				return nil, fail("الكلان هذا ما عاد موجود.")
			}
			title = "## 🌟 ترتيب أعضاء " + c.Display()
			color = clanColor(c)
			thumb = c.IconURL
		}
		body, err = b.memberBoard(ctx, guildID, clanID, period, 10)
	} else {
		kind = lbClans
		title = "## 🏆 ترتيب الكلانات"
		body, err = b.clanBoard(ctx, guildID, period, 10)
	}
	if err != nil {
		return nil, err
	}

	cid := idStr(clanID)
	var options []discord.StringSelectMenuOption
	for _, p := range store.Periods {
		options = append(options, discord.NewStringSelectMenuOption(p.Label(), string(p)).WithDefault(p == period).WithEmoji(emoji("📅")))
	}
	other := discord.NewSecondaryButton("ترتيب الأعضاء", "/lbk/members/"+string(period)+"/0").WithEmoji(emoji("🌟"))
	if kind == lbMembers {
		other = discord.NewSecondaryButton("ترتيب الكلانات", "/lbk/clans/"+string(period)+"/0").WithEmoji(emoji("🏆"))
	}
	buttons := []discord.InteractiveComponent{other}
	if clanID != 0 {
		buttons = append(buttons, discord.NewSecondaryButton("بطاقة الكلان", "/ci/"+cid).WithEmoji(emoji("🛡️")))
	}
	return []discord.LayoutComponent{discord.NewContainer(
		header(title+"\n-# "+period.Label()+" • النقاط من الرسائل والفويس", thumb),
		sep(),
		text(body),
		sep(),
		discord.NewActionRow(discord.NewStringSelectMenu("/lb/"+kind+"/"+cid, "الفترة", options...)),
		discord.NewActionRow(buttons...),
	).WithAccentColor(color)}, nil
}

func (b *Bot) cmdLeaderboard(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	gid := *e.GuildID()
	kind := data.String("type")
	period := store.ParsePeriod(data.String("period"))
	var clanID int64
	if v := data.String("clan"); v != "" {
		c, err := b.resolveClan(e.Ctx, gid, v)
		if err != nil {
			return err
		}
		clanID = c.ID
		kind = lbMembers
	}
	if kind == "" {
		kind = lbClans
	}
	comps, err := b.leaderboardView(e.Ctx, gid, kind, period, clanID)
	if err != nil {
		return err
	}
	return e.CreateMessage(msg(comps...))
}

func (b *Bot) selLeaderboardPeriod(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	sel, ok := data.(discord.StringSelectMenuInteractionData)
	if !ok || len(sel.Values) == 0 {
		return nil
	}
	comps, err := b.leaderboardView(e.Ctx, *e.GuildID(), e.Vars["kind"], store.ParsePeriod(sel.Values[0]), parseID(e.Vars["clan"]))
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(comps...))
}

func (b *Bot) btnLeaderboardKind(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	comps, err := b.leaderboardView(e.Ctx, *e.GuildID(), e.Vars["kind"], store.ParsePeriod(e.Vars["period"]), parseID(e.Vars["clan"]))
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(comps...))
}

// ---------------------------------------------------------------------------
// auto-updating board

func (b *Bot) autoBoard(ctx context.Context, guildID snowflake.ID) ([]discord.LayoutComponent, error) {
	clans, err := b.clanBoard(ctx, guildID, store.PeriodWeek, 10)
	if err != nil {
		return nil, err
	}
	members, err := b.memberBoard(ctx, guildID, 0, store.PeriodWeek, 5)
	if err != nil {
		return nil, err
	}
	return []discord.LayoutComponent{
		discord.NewContainer(
			text("# 🏆 ترتيب الكلانات\n-# آخر 7 أيام • النقاط من الرسائل والفويس"),
			sep(),
			text(clans),
		).WithAccentColor(colorGold),
		discord.NewContainer(
			text("### 🌟 أكثر 5 أعضاء تفاعلاً"),
			text(members),
			sep(),
			footer("يتحدث تلقائياً كل 5 دقائق • آخر تحديث "+ts(time.Now(), "R")),
			discord.NewActionRow(
				discord.NewSuccessButton("قدّم على كلان", "/ap/menu").WithEmoji(emoji("📝")),
				discord.NewSecondaryButton("كل الترتيبات", "/lbk/clans/week/0").WithEmoji(emoji("📊")),
			),
		).WithAccentColor(colorPrimary),
	}, nil
}

// publishBoard edits (or re-creates) the auto leaderboard message of a guild.
func (b *Bot) publishBoard(ctx context.Context, st store.Settings) error {
	if st.LBChannelID == 0 {
		return nil
	}
	comps, err := b.autoBoard(ctx, st.GuildID)
	if err != nil {
		return err
	}
	if st.LBMessageID != 0 {
		_, err := b.Client.Rest.UpdateMessage(st.LBChannelID, st.LBMessageID, upd(comps...), rest.WithCtx(ctx))
		if err == nil {
			return nil
		}
		if !isRestCode(err, rest.JSONErrorCodeUnknownMessage) {
			if isRestCode(err, rest.JSONErrorCodeUnknownChannel) {
				_, _ = b.Store.UpdateSettings(ctx, st.GuildID, func(s *store.Settings) { s.LBChannelID, s.LBMessageID = 0, 0 })
			}
			return err
		}
	}
	m, err := b.Client.Rest.CreateMessage(st.LBChannelID, msg(comps...), rest.WithCtx(ctx))
	if err != nil {
		return err
	}
	_, err = b.Store.UpdateSettings(ctx, st.GuildID, func(s *store.Settings) { s.LBMessageID = m.ID })
	return err
}

// RunBoards refreshes every auto leaderboard periodically.
func (b *Bot) RunBoards(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			targets, err := b.Store.LeaderboardTargets(ctx)
			if err != nil {
				b.Log.Warn("leaderboard targets", slog.Any("err", err))
				continue
			}
			for _, st := range targets {
				cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				if err := b.publishBoard(cctx, st); err != nil {
					b.Log.Warn("leaderboard update failed", slog.String("guild", st.GuildID.String()), slog.Any("err", err))
				}
				cancel()
			}
		}
	}
}
