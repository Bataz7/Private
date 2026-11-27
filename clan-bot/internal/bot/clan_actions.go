package bot

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"

	"clanbot/internal/store"
)

// targetMember loads the clan membership of a user option.
func (b *Bot) targetMember(ctx context.Context, guildID snowflake.ID, u discord.User) (store.MemberWithRank, store.Clan, error) {
	if u.Bot {
		return store.MemberWithRank{}, store.Clan{}, fail("البوتات ما تنضم للكلانات.")
	}
	m, err := b.Store.Member(ctx, guildID, u.ID)
	if errors.Is(err, store.ErrNotFound) {
		return m, store.Clan{}, fail("%s مو في أي كلان.", mention(u.ID))
	}
	if err != nil {
		return m, store.Clan{}, err
	}
	c, err := b.Store.Clan(ctx, m.ClanID)
	return m, c, err
}

// ---------------------------------------------------------------------------
// kick

func (b *Bot) cmdClanKick(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	target := data.User("user")
	reason := strings.TrimSpace(data.String("reason"))
	tm, c, err := b.targetMember(e.Ctx, a.GuildID, target)
	if err != nil {
		return err
	}
	if target.ID == a.ID {
		return fail("ما تقدر تطرد نفسك، استخدم `/clan leave`.")
	}
	if !a.can(c.ID, store.PermKick) {
		return fail("ما عندك صلاحية الطرد في **%s**.", c.Name)
	}
	if tm.Rank.IsLeader {
		return fail("ما ينفع تطرد قائد الكلان. المسؤولين يقدرون يعينون قائد جديد بـ `/manage setleader`.")
	}
	if !a.above(tm) {
		return fail("ما تقدر تطرد شخص رتبته مساوية لرتبتك أو أعلى.")
	}
	if _, err := b.Store.RemoveMember(e.Ctx, a.GuildID, target.ID); err != nil {
		return err
	}
	details := ""
	if reason != "" {
		details = "📝 **السبب:** " + truncate(reason, 300)
	}
	if err := e.CreateMessage(ephemeral(successBox(fmt.Sprintf("تم طرد %s من **%s**.", mention(target.ID), c.Display())))); err != nil {
		return err
	}
	b.warnAfter(e, b.revokeClanRoles(e.Ctx, c, tm.Rank, target.ID))
	b.audit(e.Ctx, c, a.ID, target.ID, actKick, details)
	body := "تم إخراجك من الكلان بواسطة " + mention(a.ID) + "."
	if reason != "" {
		body += "\n📝 **السبب:** " + truncate(reason, 300)
	}
	b.dm(target.ID, msg(box(colorDanger, "🚪 تم طردك من "+c.Display(), body)))
	return nil
}

// ---------------------------------------------------------------------------
// promote / demote / setrank

func (b *Bot) changeRank(e *handler.CommandEvent, target discord.User, pick func(a actor, tm store.MemberWithRank) (store.Rank, error)) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	tm, c, err := b.targetMember(e.Ctx, a.GuildID, target)
	if err != nil {
		return err
	}
	if !a.can(c.ID, store.PermPromote) {
		return fail("ما عندك صلاحية الترقية والتنزيل في **%s**.", c.Name)
	}
	if tm.Rank.IsLeader {
		return fail("رتبة القائد ما تتغير هنا. استخدم `/clan transfer`.")
	}
	if !a.above(tm) {
		return fail("ما تقدر تغير رتبة شخص رتبته مساوية لرتبتك أو أعلى.")
	}
	newRank, err := pick(a, tm)
	if err != nil {
		return err
	}
	if newRank.ID == tm.Rank.ID {
		return fail("%s أصلاً على رتبة %s.", mention(target.ID), newRank.Label())
	}
	if newRank.Level >= a.level(c.ID) {
		return fail("ما تقدر تعطي رتبة مساوية لرتبتك أو أعلى منها.")
	}
	if _, _, err := b.Store.SetMemberRank(e.Ctx, a.GuildID, target.ID, newRank.ID); err != nil {
		return err
	}
	action, verb, icon := actPromote, "ترقية", "⏫"
	if newRank.Level < tm.Rank.Level {
		action, verb, icon = actDemote, "تنزيل", "⏬"
	}
	if err := e.CreateMessage(msg(box(clanColor(c), icon+" "+verb+" رتبة",
		fmt.Sprintf("%s صار **%s** في %s\n-# من %s • بواسطة %s", mention(target.ID), newRank.Label(), c.Display(), tm.Rank.Label(), mention(a.ID))))); err != nil {
		return err
	}
	b.warnAfter(e, b.swapRankRoles(e.Ctx, a.GuildID, target.ID, tm.Rank, newRank))
	b.audit(e.Ctx, c, a.ID, target.ID, action, tm.Rank.Label()+" ← "+newRank.Label())
	return nil
}

func (b *Bot) cmdClanPromote(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	return b.changeRank(e, data.User("user"), func(a actor, tm store.MemberWithRank) (store.Rank, error) {
		r, err := b.Store.AdjacentRank(e.Ctx, tm.ClanID, tm.Rank.Level, true)
		if errors.Is(err, store.ErrNotFound) {
			return r, fail("هذي أعلى رتبة قبل القائد.")
		}
		return r, err
	})
}

func (b *Bot) cmdClanDemote(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	return b.changeRank(e, data.User("user"), func(a actor, tm store.MemberWithRank) (store.Rank, error) {
		r, err := b.Store.AdjacentRank(e.Ctx, tm.ClanID, tm.Rank.Level, false)
		if errors.Is(err, store.ErrNotFound) {
			return r, fail("هذي أقل رتبة في الكلان. لو تبي تخرجه استخدم `/clan kick`.")
		}
		return r, err
	})
}

func (b *Bot) cmdClanSetRank(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	value := strings.TrimSpace(data.String("rank"))
	return b.changeRank(e, data.User("user"), func(a actor, tm store.MemberWithRank) (store.Rank, error) {
		if id := parseID(value); id > 0 {
			if r, err := b.Store.Rank(e.Ctx, id); err == nil && r.ClanID == tm.ClanID {
				return r, nil
			}
		}
		r, err := b.Store.RankByName(e.Ctx, tm.ClanID, value)
		if errors.Is(err, store.ErrNotFound) {
			return r, fail("ما لقيت رتبة باسم **%s** في كلان العضو.", truncate(value, 40))
		}
		if err == nil && r.IsLeader {
			return r, fail("رتبة القائد ما تنعطى هنا. استخدم `/clan transfer`.")
		}
		return r, err
	})
}

// ---------------------------------------------------------------------------
// transfer

func (b *Bot) cmdClanTransfer(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	var c store.Clan
	if v := data.String("clan"); v != "" {
		if err := a.requireManager(); err != nil {
			return err
		}
		if c, err = b.resolveClan(e.Ctx, a.GuildID, v); err != nil {
			return err
		}
	} else {
		if c, err = b.ownClan(e.Ctx, a); err != nil {
			return err
		}
		if !a.isLeaderOf(c) && !a.Manager {
			return fail("بس قائد الكلان يقدر ينقل القيادة.")
		}
	}
	target := data.User("user")
	if target.Bot {
		return fail("ما ينفع البوت يكون قائد.")
	}
	tm, err := b.Store.Member(e.Ctx, a.GuildID, target.ID)
	if err != nil || tm.ClanID != c.ID {
		return fail("%s لازم يكون عضو في **%s** أول.", mention(target.ID), c.Name)
	}
	return b.transferLeadership(e.Ctx, e, a, c, target.ID)
}

// transferLeadership performs the leader change, answers the interaction and syncs roles.
func (b *Bot) transferLeadership(ctx context.Context, e *handler.CommandEvent, a actor, c store.Clan, newLeader snowflake.ID) error {
	ch, err := b.Store.TransferLeadership(ctx, c.ID, newLeader)
	if errors.Is(err, store.ErrAlreadyHandled) {
		return fail("%s هو القائد أصلاً.", mention(newLeader))
	}
	if err != nil {
		return err
	}
	body := fmt.Sprintf("%s صار قائد **%s**", mention(newLeader), c.Display())
	if ch.OldLeader != 0 && ch.OldLeaderRank.ID != 0 {
		body += fmt.Sprintf("\n-# القائد السابق %s صار %s", mention(ch.OldLeader), ch.OldLeaderRank.Label())
	}
	if err := e.CreateMessage(msg(box(colorGold, "👑 قائد جديد", body))); err != nil {
		return err
	}
	var roleErr error
	if err := b.swapRankRoles(ctx, c.GuildID, newLeader, ch.PrevRank, ch.LeaderRank); err != nil {
		roleErr = err
	}
	if ch.OldLeader != 0 && ch.OldLeaderRank.ID != 0 {
		if err := b.swapRankRoles(ctx, c.GuildID, ch.OldLeader, ch.LeaderRank, ch.OldLeaderRank); err != nil {
			roleErr = err
		}
	}
	b.warnAfter(e, roleErr)
	b.audit(ctx, c, a.ID, newLeader, actTransfer, "")
	b.dm(newLeader, msg(box(colorGold, "👑 صرت قائد "+c.Display(), "استخدم `/clan panel` عشان تدير الكلان: الرتب، التقديمات والإعدادات.")))
	return nil
}

// ---------------------------------------------------------------------------
// leave

func (b *Bot) cmdClanLeave(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	c, err := b.ownClan(e.Ctx, a)
	if err != nil {
		return err
	}
	if a.Member.Rank.IsLeader {
		return fail("أنت قائد الكلان. انقل القيادة أول بـ `/clan transfer` وبعدها تقدر تطلع.")
	}
	return e.CreateMessage(ephemeral(discord.NewContainer(
		text("### 📤 متأكد تبي تطلع من "+c.Display()+"؟"),
		text("بتفقد رتبتك في الكلان، ونقاطك الجاية ما تنحسب للكلان."),
		discord.NewActionRow(
			discord.NewDangerButton("إيه، اطلع", "/lv/yes"),
			discord.NewSecondaryButton("إلغاء", "/lv/no"),
		),
	).WithAccentColor(colorWarn)))
}

func (b *Bot) btnLeaveConfirm(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	c, err := b.ownClan(e.Ctx, a)
	if err != nil {
		return err
	}
	if a.Member.Rank.IsLeader {
		return fail("أنت قائد الكلان، انقل القيادة أول.")
	}
	if _, err := b.Store.RemoveMember(e.Ctx, a.GuildID, a.ID); err != nil {
		return err
	}
	if err := e.UpdateMessage(upd(successBox("طلعت من **" + c.Display() + "**."))); err != nil {
		return err
	}
	b.warnAfter(e, b.revokeClanRoles(e.Ctx, c, a.Member.Rank, a.ID))
	b.audit(e.Ctx, c, a.ID, a.ID, actLeave, "")
	return nil
}

func (b *Bot) btnCancel(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	return e.UpdateMessage(upd(box(colorMuted, "تم الإلغاء", "")))
}

// ---------------------------------------------------------------------------
// add / invite

func (b *Bot) cmdClanAdd(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	target := data.User("user")
	if target.Bot {
		return fail("البوتات ما تنضم للكلانات.")
	}
	c, err := b.ownClan(e.Ctx, a)
	if err != nil {
		if a.Manager {
			return fail("أنت مو في كلان. استخدم `/manage forceadd` عشان تضيف لأي كلان.")
		}
		return err
	}
	if !a.can(c.ID, store.PermInvite) {
		return fail("ما عندك صلاحية إضافة أعضاء في **%s**.", c.Name)
	}
	if id, err := b.Store.ClanIDOf(e.Ctx, a.GuildID, target.ID); err != nil {
		return err
	} else if id != 0 {
		return fail("%s موجود في كلان أصلاً.", mention(target.ID))
	}
	if count, err := b.Store.MemberCount(e.Ctx, c.ID); err != nil {
		return err
	} else if c.MaxMembers > 0 && count >= c.MaxMembers {
		return fail("الكلان ممتلئ (%d/%d).", count, c.MaxMembers)
	}

	if a.Settings.DirectAdd {
		return b.directAdd(e.Ctx, e, a.ID, c, target.ID)
	}

	inv, err := b.Store.CreateInvite(e.Ctx, a.GuildID, c.ID, target.ID, a.ID)
	if err != nil {
		return err
	}
	m := msg(discord.NewContainer(
		header(fmt.Sprintf("## 📩 دعوة للانضمام إلى %s\n%s، %s يدعوك تنضم للكلان.", c.Display(), mention(target.ID), mention(a.ID)), c.IconURL),
		footer("الدعوة صالحة لمدة 24 ساعة • بس الشخص المدعو يقدر يرد"),
		discord.NewActionRow(
			discord.NewSuccessButton("قبول", "/iv/yes/"+idStr(inv.ID)).WithEmoji(emoji("✅")),
			discord.NewDangerButton("رفض", "/iv/no/"+idStr(inv.ID)).WithEmoji(emoji("✖️")),
		),
	).WithAccentColor(clanColor(c)))
	m.AllowedMentions = &discord.AllowedMentions{Parse: []discord.AllowedMentionType{}, Roles: []snowflake.ID{}, Users: []snowflake.ID{target.ID}}
	if err := e.CreateMessage(m); err != nil {
		return err
	}
	b.audit(e.Ctx, c, a.ID, target.ID, actInvite, "")
	return nil
}

// directAdd adds a member without asking them (direct-add mode or managers).
func (b *Bot) directAdd(ctx context.Context, e *handler.CommandEvent, actorID snowflake.ID, c store.Clan, userID snowflake.ID) error {
	m, err := b.Store.AddMember(ctx, c.GuildID, c.ID, userID)
	if err != nil {
		return err
	}
	if err := e.CreateMessage(msg(box(colorSuccess, "📥 عضو جديد", fmt.Sprintf("%s انضم إلى **%s** برتبة %s", mention(userID), c.Display(), m.Rank.Label())))); err != nil {
		return err
	}
	b.warnAfter(e, b.grantClanRoles(ctx, c, m.Rank, userID))
	b.audit(ctx, c, actorID, userID, actJoin, "إضافة مباشرة")
	b.dm(userID, msg(box(clanColor(c), "📥 انضميت إلى "+c.Display(), "أضافك "+mention(actorID)+" للكلان. حياك! شوف `/clan info` و `/profile`.")))
	return nil
}

func (b *Bot) btnInviteAccept(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	inv, err := b.Store.Invite(e.Ctx, parseID(e.Vars["inv"]))
	if err != nil || inv.GuildID != *e.GuildID() {
		return fail("الدعوة هذي ما عادت موجودة.")
	}
	if inv.UserID != e.User().ID {
		return fail("هذي الدعوة مو لك.")
	}
	inv, m, err := b.Store.AcceptInvite(e.Ctx, inv.ID)
	if errors.Is(err, store.ErrAlreadyHandled) {
		label := "تم الرد على الدعوة من قبل."
		if inv.Status == store.StatusExpired {
			label = "انتهت صلاحية الدعوة."
		}
		_ = e.UpdateMessage(upd(box(colorMuted, "📩 دعوة منتهية", label)))
		return nil
	}
	if err != nil {
		return err
	}
	c, err := b.Store.Clan(e.Ctx, inv.ClanID)
	if err != nil {
		return err
	}
	if err := e.UpdateMessage(upd(box(colorSuccess, "📥 عضو جديد", fmt.Sprintf("%s قبل الدعوة وانضم إلى **%s** برتبة %s", mention(inv.UserID), c.Display(), m.Rank.Label())))); err != nil {
		return err
	}
	b.warnAfter(e, b.grantClanRoles(e.Ctx, c, m.Rank, inv.UserID))
	b.audit(e.Ctx, c, inv.InviterID, inv.UserID, actJoin, "عن طريق دعوة")
	return nil
}

func (b *Bot) btnInviteDecline(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	inv, err := b.Store.Invite(e.Ctx, parseID(e.Vars["inv"]))
	if err != nil || inv.GuildID != *e.GuildID() {
		return fail("الدعوة هذي ما عادت موجودة.")
	}
	if inv.UserID != e.User().ID {
		return fail("هذي الدعوة مو لك.")
	}
	if err := b.Store.DeclineInvite(e.Ctx, inv.ID); err != nil && !errors.Is(err, store.ErrAlreadyHandled) {
		return err
	}
	return e.UpdateMessage(upd(box(colorMuted, "📩 الدعوة مرفوضة", mention(inv.UserID)+" رفض الدعوة.")))
}

// ---------------------------------------------------------------------------
// inactive

func (b *Bot) cmdClanInactive(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	var c store.Clan
	if v := data.String("clan"); v != "" {
		if err := a.requireManager(); err != nil {
			return err
		}
		c, err = b.resolveClan(e.Ctx, a.GuildID, v)
	} else {
		c, err = b.ownClan(e.Ctx, a)
	}
	if err != nil {
		return err
	}
	days := 7
	if d, ok := data.OptInt("days"); ok {
		days = d
	}
	members, err := b.Store.ClanMembers(e.Ctx, c.ID)
	if err != nil {
		return err
	}
	stats, err := b.Store.ClanMemberStats(e.Ctx, c.ID, b.Store.Today()-int64(days-1))
	if err != nil {
		return err
	}
	sort.SliceStable(members, func(i, j int) bool {
		si, sj := stats[members[i].UserID], stats[members[j].UserID]
		if si.Points != sj.Points {
			return si.Points < sj.Points
		}
		return si.LastDay < sj.LastDay
	})
	var lines []string
	zero := 0
	for i, m := range members {
		st := stats[m.UserID]
		if st.Points == 0 {
			zero++
		}
		if i >= 20 {
			continue
		}
		last := "ما له نشاط بالكلان"
		if st.LastDay > 0 {
			last = "آخر نشاط " + ts(b.Store.DayTime(st.LastDay), "R")
		}
		lines = append(lines, fmt.Sprintf("%s %s — ⭐ %s • 💬 %s • 🎙️ %s\n-# %s • انضم %s",
			m.Rank.Emoji, mention(m.UserID), num(st.Points), num(st.Messages), minutes(st.Voice), last, ts(m.JoinedAt, "R")))
	}
	if len(lines) == 0 {
		lines = append(lines, "ما فيه أعضاء.")
	}
	return e.CreateMessage(ephemeral(discord.NewContainer(
		text(fmt.Sprintf("## 💤 الأقل تفاعلاً في %s", c.Display())),
		footer(fmt.Sprintf("آخر %d يوم • %d عضو بدون أي نقاط • الأقل أول", days, zero)),
		sep(),
		text(strings.Join(lines, "\n")),
	).WithAccentColor(colorWarn)))
}
