package bot

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"clanbot/internal/store"
)

// Audit actions.
const (
	actCreate      = "create"
	actDelete      = "delete"
	actJoin        = "join"
	actLeave       = "leave"
	actKick        = "kick"
	actPromote     = "promote"
	actDemote      = "demote"
	actAutoPromote = "auto_promote"
	actTransfer    = "transfer"
	actAppAccept   = "app_accept"
	actAppReject   = "app_reject"
	actInvite      = "invite"
	actSettings    = "settings"
	actRanks       = "ranks"
	actPoints      = "points"
	actLeaderGone  = "leader_gone"
)

type actionInfo struct {
	label string
	emoji string
	color int
}

var actions = map[string]actionInfo{
	actCreate:      {"تأسيس كلان", "🏗️", colorSuccess},
	actDelete:      {"حذف كلان", "🗑️", colorDanger},
	actJoin:        {"انضمام عضو", "📥", colorSuccess},
	actLeave:       {"خروج عضو", "📤", colorWarn},
	actKick:        {"طرد عضو", "🚪", colorDanger},
	actPromote:     {"ترقية", "⏫", colorPrimary},
	actDemote:      {"تنزيل رتبة", "⏬", colorWarn},
	actAutoPromote: {"ترقية تلقائية", "🎖️", colorGold},
	actTransfer:    {"نقل القيادة", "👑", colorGold},
	actAppAccept:   {"قبول تقديم", "✅", colorSuccess},
	actAppReject:   {"رفض تقديم", "❌", colorDanger},
	actInvite:      {"دعوة عضو", "📩", colorPrimary},
	actSettings:    {"تعديل الإعدادات", "⚙️", colorMuted},
	actRanks:       {"تعديل الرتب", "🏷️", colorMuted},
	actPoints:      {"تعديل نقاط", "🎯", colorGold},
	actLeaderGone:  {"خروج القائد", "⚠️", colorWarn},
}

func actionOf(a string) actionInfo {
	if info, ok := actions[a]; ok {
		return info
	}
	return actionInfo{a, "📝", colorMuted}
}

// audit stores a clan history entry and mirrors it to the guild log channel.
func (b *Bot) audit(ctx context.Context, c store.Clan, actorID, targetID snowflake.ID, action, details string) {
	if err := b.Store.AddLog(ctx, c.GuildID, c.ID, actorID, targetID, action, details); err != nil {
		b.Log.Warn("audit store failed", slog.Any("err", err))
	}
	st, err := b.Store.Settings(ctx, c.GuildID)
	if err != nil || st.LogChannelID == 0 {
		return
	}
	info := actionOf(action)
	var lines []string
	lines = append(lines, "🛡️ **الكلان:** "+c.Display())
	if actorID != 0 {
		lines = append(lines, "👤 **بواسطة:** "+mention(actorID))
	}
	if targetID != 0 && targetID != actorID {
		lines = append(lines, "🎯 **العضو:** "+mention(targetID))
	}
	if details != "" {
		lines = append(lines, details)
	}
	m := msg(discord.NewContainer(
		text("### "+info.emoji+" "+info.label),
		text(strings.Join(lines, "\n")),
		footer(ts(time.Now(), "f")),
	).WithAccentColor(info.color))
	go func() {
		cctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := b.Client.Rest.CreateMessage(st.LogChannelID, m, rest.WithCtx(cctx)); err != nil {
			b.Log.Warn("log channel post failed", slog.String("channel", st.LogChannelID.String()), slog.Any("err", err))
		}
	}()
}

// historyLine renders a clan history entry.
func historyLine(e store.LogEntry) string {
	info := actionOf(e.Action)
	line := info.emoji + " **" + info.label + "**"
	if e.TargetID != 0 && e.TargetID != e.ActorID {
		line += " — " + mention(e.TargetID)
	}
	if e.ActorID != 0 {
		line += " • بواسطة " + mention(e.ActorID)
	}
	line += " • " + ts(e.CreatedAt, "R")
	if e.Details != "" {
		line += "\n-# " + truncate(strings.ReplaceAll(e.Details, "\n", " "), 120)
	}
	return line
}
