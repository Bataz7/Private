package bot

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"

	"clanbot/internal/store"
)

const membersPerPage = 15

// clanCard renders the public profile of a clan.
func (b *Bot) clanCard(ctx context.Context, c store.Clan, viewer actor) ([]discord.LayoutComponent, error) {
	count, err := b.Store.MemberCount(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	week, err := b.Store.ClanStats(ctx, c.GuildID, c.ID, b.Store.SinceDay(store.PeriodWeek))
	if err != nil {
		return nil, err
	}
	month, err := b.Store.ClanStats(ctx, c.GuildID, c.ID, b.Store.SinceDay(store.PeriodMonth))
	if err != nil {
		return nil, err
	}
	all, err := b.Store.ClanStats(ctx, c.GuildID, c.ID, 0)
	if err != nil {
		return nil, err
	}
	board, err := b.Store.ClanLeaderboard(ctx, c.GuildID, b.Store.SinceDay(store.PeriodWeek))
	if err != nil {
		return nil, err
	}
	pos := 0
	for i, s := range board {
		if s.Clan.ID == c.ID {
			pos = i + 1
			break
		}
	}
	daily, err := b.Store.DailyPoints(ctx, c.GuildID, c.ID, 14)
	if err != nil {
		return nil, err
	}
	top, err := b.Store.MemberLeaderboard(ctx, c.GuildID, c.ID, b.Store.SinceDay(store.PeriodWeek), 5)
	if err != nil {
		return nil, err
	}

	title := "## 🛡️ " + c.Display()
	if c.Description != "" {
		title += "\n" + quote(truncate(c.Description, 400))
	}
	parts := []discord.ContainerSubComponent{header(title, c.IconURL)}
	if c.BannerURL != "" {
		parts = append(parts, discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: c.BannerURL}}))
	}

	leader := "بدون قائد ⚠️"
	if c.LeaderID != 0 {
		leader = mention(c.LeaderID)
	}
	capacity := strconv.Itoa(count)
	if c.MaxMembers > 0 {
		capacity += "/" + strconv.Itoa(c.MaxMembers) + "  `" + bar(count, c.MaxMembers, 10) + "`"
	}
	recruit := "🔒 مغلق"
	if c.Recruiting {
		recruit = "🔓 مفتوح"
	}
	info := []string{
		"👑 **القائد:** " + leader,
		"👥 **الأعضاء:** " + capacity,
		"📨 **التقديم:** " + recruit,
		"📅 **التأسيس:** " + ts(c.CreatedAt, "D"),
	}
	if c.RoleID != 0 {
		info = append(info, "🎭 **رتبة الكلان:** <@&"+c.RoleID.String()+">")
	}
	parts = append(parts, sep(), text(strings.Join(info, "\n")))

	posText := "—"
	if pos > 0 {
		posText = fmt.Sprintf("%s من %d", medal(pos-1), len(board))
	}
	activity := []string{
		"### 📈 التفاعل",
		"🏆 **الترتيب (7 أيام):** " + posText,
		fmt.Sprintf("⭐ **النقاط:** %s أسبوع • %s شهر • %s الكل", num(week.Points), num(month.Points), num(all.Points)),
		fmt.Sprintf("💬 **الرسائل (7 أيام):** %s  •  🎙️ **الفويس:** %s", num(week.Messages), minutes(week.Voice)),
		"📊 **آخر 14 يوم:** `" + spark(daily) + "`",
	}
	parts = append(parts, sep(), text(strings.Join(activity, "\n")))

	if len(top) > 0 {
		lines := []string{"### 🌟 الأكثر تفاعلاً (7 أيام)"}
		for i, u := range top {
			lines = append(lines, fmt.Sprintf("%s %s — ⭐ **%s**", medal(i), mention(u.UserID), num(u.Stats.Points)))
		}
		parts = append(parts, sep(), text(strings.Join(lines, "\n")))
	}

	var buttons []discord.InteractiveComponent
	if c.Recruiting && viewer.Member == nil {
		buttons = append(buttons, discord.NewSuccessButton("قدّم على الكلان", "/ap/start/"+idStr(c.ID)).WithEmoji(emoji("📝")))
	}
	buttons = append(buttons,
		discord.NewSecondaryButton("الأعضاء", "/mb/"+idStr(c.ID)+"/0").WithEmoji(emoji("👥")),
		discord.NewSecondaryButton("ترتيب الكلانات", "/lbk/clans/week/0").WithEmoji(emoji("🏆")),
		discord.NewSecondaryButton("ترتيب الأعضاء", "/lbk/members/week/"+idStr(c.ID)).WithEmoji(emoji("🌟")),
	)
	parts = append(parts, sep(), discord.NewActionRow(buttons...))
	return []discord.LayoutComponent{discord.NewContainer(parts...).WithAccentColor(clanColor(c))}, nil
}

func (b *Bot) cmdClanInfo(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	var c store.Clan
	if v := data.String("clan"); v != "" {
		c, err = b.resolveClan(e.Ctx, a.GuildID, v)
	} else {
		c, err = b.ownClan(e.Ctx, a)
		if err != nil {
			return fail("أنت مو في كلان. حدد الكلان من خيار `clan` أو شوف `/clan list`.")
		}
	}
	if err != nil {
		return err
	}
	comps, err := b.clanCard(e.Ctx, c, a)
	if err != nil {
		return err
	}
	return e.CreateMessage(msg(comps...))
}

func (b *Bot) btnClanInfo(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	c, err := b.clanFromVar(e.Ctx, a.GuildID, e.Vars["clan"])
	if err != nil {
		return err
	}
	comps, err := b.clanCard(e.Ctx, c, a)
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(comps...))
}

// ---------------------------------------------------------------------------
// members

func (b *Bot) membersPage(ctx context.Context, c store.Clan, page int) ([]discord.LayoutComponent, error) {
	members, err := b.Store.ClanMembers(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	stats, err := b.Store.ClanMemberStats(ctx, c.ID, b.Store.SinceDay(store.PeriodWeek))
	if err != nil {
		return nil, err
	}
	pages := (len(members) + membersPerPage - 1) / membersPerPage
	if pages == 0 {
		pages = 1
	}
	page = max(0, min(page, pages-1))

	capacity := strconv.Itoa(len(members))
	if c.MaxMembers > 0 {
		capacity += "/" + strconv.Itoa(c.MaxMembers)
	}
	parts := []discord.ContainerSubComponent{
		header("## 👥 أعضاء "+c.Display()+"\n-# "+capacity+" عضو • النقاط لآخر 7 أيام", c.IconURL),
		sep(),
	}
	var lines []string
	var lastRank int64 = -1
	start := page * membersPerPage
	for _, m := range members[start:min(start+membersPerPage, len(members))] {
		if m.Rank.ID != lastRank {
			if lastRank != -1 {
				lines = append(lines, "")
			}
			lines = append(lines, "**"+m.Rank.Label()+"**")
			lastRank = m.Rank.ID
		}
		st := stats[m.UserID]
		line := fmt.Sprintf("%s — ⭐ %s", mention(m.UserID), num(st.Points))
		if st.LastDay > 0 {
			line += " • آخر نشاط " + ts(b.Store.DayTime(st.LastDay), "R")
		} else {
			line += " • بدون نشاط"
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		lines = append(lines, "ما فيه أعضاء.")
	}
	parts = append(parts, text(strings.Join(lines, "\n")), sep(), footer(fmt.Sprintf("صفحة %d من %d", page+1, pages)))
	id := idStr(c.ID)
	parts = append(parts, discord.NewActionRow(
		discord.NewSecondaryButton("", "/mb/"+id+"/"+strconv.Itoa(page-1)).WithEmoji(emoji("◀️")).WithDisabled(page == 0),
		discord.NewSecondaryButton("", "/mb/"+id+"/"+strconv.Itoa(page+1)).WithEmoji(emoji("▶️")).WithDisabled(page >= pages-1),
		discord.NewSecondaryButton("بطاقة الكلان", "/ci/"+id).WithEmoji(emoji("🛡️")),
	))
	return []discord.LayoutComponent{discord.NewContainer(parts...).WithAccentColor(clanColor(c))}, nil
}

func (b *Bot) cmdClanMembers(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	var c store.Clan
	if v := data.String("clan"); v != "" {
		c, err = b.resolveClan(e.Ctx, a.GuildID, v)
	} else {
		c, err = b.ownClan(e.Ctx, a)
	}
	if err != nil {
		return err
	}
	comps, err := b.membersPage(e.Ctx, c, 0)
	if err != nil {
		return err
	}
	return e.CreateMessage(msg(comps...))
}

func (b *Bot) btnMembers(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	c, err := b.clanFromVar(e.Ctx, *e.GuildID(), e.Vars["clan"])
	if err != nil {
		return err
	}
	page, _ := strconv.Atoi(e.Vars["page"])
	comps, err := b.membersPage(e.Ctx, c, page)
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(comps...))
}

// ---------------------------------------------------------------------------
// list

func (b *Bot) cmdClanList(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	gid := *e.GuildID()
	board, err := b.Store.ClanLeaderboard(e.Ctx, gid, b.Store.SinceDay(store.PeriodWeek))
	if err != nil {
		return err
	}
	if len(board) == 0 {
		return e.CreateMessage(ephemeral(box(colorMuted, "🛡️ الكلانات", "ما فيه كلانات للحين. المسؤولين يقدرون ينشئون كلان بـ `/manage create`.")))
	}
	var lines []string
	var options []discord.StringSelectMenuOption
	for i, s := range board {
		if i >= 25 {
			lines = append(lines, fmt.Sprintf("-# و %d كلانات ثانية…", len(board)-25))
			break
		}
		lock := "🔒"
		if s.Clan.Recruiting {
			lock = "🔓"
		}
		capacity := strconv.Itoa(s.Members)
		if s.Clan.MaxMembers > 0 {
			capacity += "/" + strconv.Itoa(s.Clan.MaxMembers)
		}
		lines = append(lines, fmt.Sprintf("%s **%s** %s\n-# 👥 %s • ⭐ %s (7 أيام) • 👑 %s", medal(i), s.Clan.Display(), lock, capacity, num(s.Stats.Points), leaderMention(s.Clan)))
		options = append(options, discord.NewStringSelectMenuOption(truncate(s.Clan.Display(), 100), idStr(s.Clan.ID)).
			WithDescription(fmt.Sprintf("%s عضو • %s نقطة", capacity, num(s.Stats.Points))))
	}
	return e.CreateMessage(msg(discord.NewContainer(
		text("## 🛡️ كلانات السيرفر"),
		footer(fmt.Sprintf("%d كلان • مرتبة حسب تفاعل آخر 7 أيام • 🔓 التقديم مفتوح", len(board))),
		sep(),
		text(strings.Join(lines, "\n")),
		sep(),
		discord.NewActionRow(discord.NewStringSelectMenu("/cl/pick", "اختر كلان لعرض بطاقته", options...)),
	).WithAccentColor(colorPrimary)))
}

func leaderMention(c store.Clan) string {
	if c.LeaderID == 0 {
		return "بدون قائد"
	}
	return mention(c.LeaderID)
}

func (b *Bot) selClanList(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	sel, ok := data.(discord.StringSelectMenuInteractionData)
	if !ok || len(sel.Values) == 0 {
		return nil
	}
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	c, err := b.clanFromVar(e.Ctx, a.GuildID, sel.Values[0])
	if err != nil {
		return err
	}
	comps, err := b.clanCard(e.Ctx, c, a)
	if err != nil {
		return err
	}
	return e.CreateMessage(ephemeral(comps...))
}

// ---------------------------------------------------------------------------
// profile

func (b *Bot) cmdProfile(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	gid := *e.GuildID()
	user := e.User()
	if u, ok := data.OptUser("user"); ok {
		user = u
	}
	if user.Bot {
		return fail("البوتات ما لها ملف تفاعل.")
	}
	ctx := e.Ctx
	day, err := b.Store.UserStats(ctx, gid, user.ID, b.Store.SinceDay(store.PeriodDay))
	if err != nil {
		return err
	}
	week, err := b.Store.UserStats(ctx, gid, user.ID, b.Store.SinceDay(store.PeriodWeek))
	if err != nil {
		return err
	}
	month, err := b.Store.UserStats(ctx, gid, user.ID, b.Store.SinceDay(store.PeriodMonth))
	if err != nil {
		return err
	}
	all, err := b.Store.UserStats(ctx, gid, user.ID, 0)
	if err != nil {
		return err
	}
	pos, err := b.Store.UserRankInGuild(ctx, gid, user.ID, b.Store.SinceDay(store.PeriodWeek))
	if err != nil {
		return err
	}

	color := colorPrimary
	head := "## 👤 " + user.EffectiveName()
	var progress []string
	mem, merr := b.Store.Member(ctx, gid, user.ID)
	if merr == nil {
		c, err := b.Store.Clan(ctx, mem.ClanID)
		if err != nil {
			return err
		}
		color = clanColor(c)
		head += fmt.Sprintf("\n🛡️ **الكلان:** %s\n🎖️ **الرتبة:** %s\n📅 **انضم:** %s", c.Display(), mem.Rank.Label(), ts(mem.JoinedAt, "R"))
		next, ok, err := b.nextAutoRank(ctx, mem)
		if err != nil {
			return err
		}
		if ok {
			pts, err := b.Store.UserClanPoints(ctx, gid, user.ID, mem.ClanID)
			if err != nil {
				return err
			}
			progress = append(progress, "### ⏫ الترقية التلقائية القادمة",
				fmt.Sprintf("%s — `%s` %s/%s", next.Label(), bar(pts, next.MinPoints, 12), num(pts), num(next.MinPoints)))
		}
	} else {
		head += "\n🛡️ **الكلان:** بدون كلان"
	}

	stats := []string{
		"### 📊 التفاعل",
		fmt.Sprintf("⭐ **النقاط:** %s اليوم • %s أسبوع • %s شهر • %s الكل", num(day.Points), num(week.Points), num(month.Points), num(all.Points)),
		fmt.Sprintf("💬 **الرسائل:** %s أسبوع • %s الكل", num(week.Messages), num(all.Messages)),
		fmt.Sprintf("🎙️ **الفويس:** %s أسبوع • %s الكل", minutes(week.Voice), minutes(all.Voice)),
		fmt.Sprintf("🏅 **ترتيبك بالسيرفر (7 أيام):** #%d", pos),
	}
	parts := []discord.ContainerSubComponent{
		header(head, user.EffectiveAvatarURL()),
		sep(),
		text(strings.Join(stats, "\n")),
	}
	if len(progress) > 0 {
		parts = append(parts, sep(), text(strings.Join(progress, "\n")))
	}
	return e.CreateMessage(msg(discord.NewContainer(parts...).WithAccentColor(color)))
}

// nextAutoRank returns the lowest rank above the member's current one that has an auto-promotion threshold.
func (b *Bot) nextAutoRank(ctx context.Context, m store.MemberWithRank) (store.Rank, bool, error) {
	ranks, err := b.Store.Ranks(ctx, m.ClanID)
	if err != nil {
		return store.Rank{}, false, err
	}
	var best store.Rank
	found := false
	for _, r := range ranks {
		if r.IsLeader || r.MinPoints <= 0 || r.Level <= m.Rank.Level {
			continue
		}
		if !found || r.Level < best.Level {
			best, found = r, true
		}
	}
	return best, found, nil
}

// ---------------------------------------------------------------------------
// history

func (b *Bot) cmdClanHistory(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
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
	entries, err := b.Store.ClanLogs(e.Ctx, c.ID, 15)
	if err != nil {
		return err
	}
	var lines []string
	for _, en := range entries {
		lines = append(lines, historyLine(en))
	}
	if len(lines) == 0 {
		lines = append(lines, "ما فيه أحداث للحين.")
	}
	return e.CreateMessage(ephemeral(discord.NewContainer(
		text("## 📜 سجل "+c.Display()),
		footer("آخر 15 حدث"),
		sep(),
		text(strings.Join(lines, "\n")),
	).WithAccentColor(clanColor(c))))
}

// ---------------------------------------------------------------------------
// help

func (b *Bot) cmdHelp(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	sections := []string{
		"### 🛡️ للجميع\n" +
			"`/clan list` كل الكلانات • `/clan info` بطاقة كلان • `/clan members` الأعضاء\n" +
			"`/clan apply` قدّم على كلان • `/clan leave` اطلع من كلانك\n" +
			"`/profile` ملفك وتفاعلك • `/leaderboard` ترتيب الكلانات والأعضاء",
		"### 👑 للقادة والرتب العليا\n" +
			"`/clan panel` لوحة التحكم: الإعدادات، الرتب، أسئلة التقديم والطلبات\n" +
			"`/clan add` إضافة عضو • `/clan kick` طرد • `/clan promote` / `demote` ترقية وتنزيل\n" +
			"`/clan setrank` رتبة محددة • `/clan transfer` نقل القيادة\n" +
			"`/clan inactive` الأعضاء الأقل تفاعلاً • `/clan history` سجل الكلان",
		"### ⚙️ للمسؤولين\n" +
			"`/manage setup` إعدادات النظام • `/manage create` إنشاء كلان • `/manage delete` حذف\n" +
			"`/manage setleader` تعيين قائد • `/manage forceadd` / `forceremove`\n" +
			"`/manage points` / `clanpoints` نقاط إضافية أو خصم\n" +
			"`/manage leaderboard` لوحة ترتيب تلقائية • `/manage applypanel` لوحة تقديم عامة",
		"### 📈 كيف ينحسب التفاعل؟\n" +
			"💬 كل رسالة تعطي نقاط (مع وقت انتظار ضد السبام)\n" +
			"🎙️ كل دقيقة في الفويس تعطي نقاط (لازم يكون معك أحد وما تكون مسوي ديفن)\n" +
			"🎖️ الرتب اللي لها حد نقاط تترقى لها تلقائياً لما توصله",
	}
	parts := []discord.ContainerSubComponent{text("## 📖 دليل بوت الكلانات")}
	for _, s := range sections {
		parts = append(parts, sep(), text(s))
	}
	return e.CreateMessage(ephemeral(discord.NewContainer(parts...).WithAccentColor(colorPrimary)))
}

// ---------------------------------------------------------------------------
// autocomplete

func (b *Bot) autocomplete(e *handler.AutocompleteEvent) error {
	if e.GuildID() == nil {
		return e.AutocompleteResult(nil)
	}
	gid := *e.GuildID()
	focused := e.Data.Focused()
	query := strings.TrimSpace(focused.String())
	var choices []discord.AutocompleteChoice

	switch focused.Name {
	case "clan":
		onlyRecruiting := e.Data.CommandPath() == "/clan/apply"
		clans, err := b.Store.SearchClans(e.Ctx, gid, query, onlyRecruiting, 25)
		if err != nil {
			return err
		}
		for _, c := range clans {
			choices = append(choices, discord.AutocompleteChoiceString{Name: truncate(c.Display(), 100), Value: idStr(c.ID)})
		}
	case "rank":
		var clanID int64
		if uid, ok := e.Data.Option("user"); ok {
			if id, err := snowflake.Parse(strings.Trim(string(uid.Value), `"`)); err == nil {
				clanID, _ = b.Store.ClanIDOf(e.Ctx, gid, id)
			}
		}
		if clanID == 0 {
			clanID, _ = b.Store.ClanIDOf(e.Ctx, gid, e.User().ID)
		}
		if clanID != 0 {
			ranks, err := b.Store.Ranks(e.Ctx, clanID)
			if err != nil {
				return err
			}
			for _, r := range ranks {
				if r.IsLeader {
					continue
				}
				if query != "" && !strings.Contains(strings.ToLower(r.Name), strings.ToLower(query)) {
					continue
				}
				choices = append(choices, discord.AutocompleteChoiceString{
					Name:  truncate(fmt.Sprintf("%s (مستوى %d)", r.Label(), r.Level), 100),
					Value: idStr(r.ID),
				})
			}
		}
	}
	if len(choices) > 25 {
		choices = choices[:25]
	}
	return e.AutocompleteResult(choices)
}
