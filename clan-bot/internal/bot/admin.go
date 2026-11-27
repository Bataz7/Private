package bot

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"clanbot/internal/store"
)

func (b *Bot) manager(ctx context.Context, i ictx) (actor, error) {
	a, err := b.actor(ctx, i)
	if err != nil {
		return a, err
	}
	return a, a.requireManager()
}

// ---------------------------------------------------------------------------
// create / delete

func (b *Bot) cmdManageCreate(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(data.String("name"))
	tag := strings.ToUpper(strings.TrimSpace(data.String("tag")))
	if strings.ContainsAny(name+tag, "[]`*_~|<>@") {
		return fail("الاسم والتاق ما يحتوون رموز مثل `[ ] * _ ~ | < > @`.")
	}
	leader := data.User("leader")
	if leader.Bot {
		return fail("ما ينفع البوت يكون قائد.")
	}
	color, ok := parseColor(data.String("color"))
	if !ok {
		return fail("اللون لازم يكون HEX مثل `#E67E22`.")
	}
	maxMembers := a.Settings.DefaultMaxMembers
	if v, ok := data.OptInt("max_members"); ok {
		maxMembers = v
	}
	var roleID snowflake.ID
	if role, ok := data.OptRole("role"); ok {
		if err := b.checkLinkableRole(a.GuildID, role); err != nil {
			return err
		}
		roleID = role.ID
	}

	c, err := b.Store.CreateClan(e.Ctx, store.ClanCreate{
		GuildID: a.GuildID, Name: name, Tag: tag, LeaderID: leader.ID, Color: color,
		RoleID: roleID, MaxMembers: maxMembers, CreatedBy: a.ID,
	})
	if errors.Is(err, store.ErrAlreadyInClan) {
		return fail("%s موجود في كلان ثاني، لازم يطلع منه أول.", mention(leader.ID))
	}
	if err != nil {
		return err
	}

	var warn error
	createRole := true
	if v, ok := data.OptBool("create_role"); ok {
		createRole = v
	}
	if roleID == 0 && createRole {
		role, err := b.createPlainRole(e.Ctx, a.GuildID, c.Display(), color)
		if err != nil {
			warn = err
		} else if c, err = b.Store.UpdateClan(e.Ctx, c.ID, store.ClanUpdate{RoleID: &role.ID}); err != nil {
			return err
		}
	}

	leaderRank, err := b.Store.LeaderRank(e.Ctx, c.ID)
	if err != nil {
		return err
	}
	if err := e.CreateMessage(msg(discord.NewContainer(
		text("## 🏗️ تم تأسيس "+c.Display()),
		text(fmt.Sprintf("👑 **القائد:** %s\n👥 **الحد:** %d عضو\n🏷️ **الرتب:** %d رتب افتراضية (يقدر القائد يعدلها)\n🎭 **رتبة الكلان:** %s",
			mention(leader.ID), c.MaxMembers, len(store.DefaultRanks), roleOrDash(c.RoleID))),
		footer("القائد يقدر يدير كل شي من /clan panel"),
	).WithAccentColor(clanColor(c)))); err != nil {
		return err
	}
	if warn == nil {
		warn = b.grantClanRoles(e.Ctx, c, leaderRank, leader.ID)
	}
	b.warnAfter(e, warn)
	b.audit(e.Ctx, c, a.ID, leader.ID, actCreate, "")
	b.dm(leader.ID, msg(box(clanColor(c), "👑 صرت قائد "+c.Display(),
		"تم تأسيس كلانك! استخدم `/clan panel` عشان تعدل الرتب، أسئلة التقديم، الصور والإعدادات.")))
	return nil
}

func roleOrDash(id snowflake.ID) string {
	if id == 0 {
		return "—"
	}
	return "<@&" + id.String() + ">"
}

func (b *Bot) cmdManageDelete(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	c, err := b.resolveClan(e.Ctx, a.GuildID, data.String("clan"))
	if err != nil {
		return err
	}
	count, err := b.Store.MemberCount(e.Ctx, c.ID)
	if err != nil {
		return err
	}
	id := idStr(c.ID)
	return e.CreateMessage(ephemeral(discord.NewContainer(
		text("### 🗑️ حذف "+c.Display()+"؟"),
		text(fmt.Sprintf("بينطرد كل الأعضاء (%d) وتنحذف الرتب والطلبات. نقاط الأعضاء الشخصية تبقى.\nهذا الإجراء **ما يتراجع عنه**.", count)),
		discord.NewActionRow(
			discord.NewDangerButton("احذف الكلان", "/md/ok/"+id+"/0"),
			discord.NewDangerButton("احذف الكلان ورتب الديسكورد", "/md/ok/"+id+"/1"),
			discord.NewSecondaryButton("إلغاء", "/lv/no"),
		),
	).WithAccentColor(colorDanger)))
}

func (b *Bot) btnManageDeleteConfirm(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	c, err := b.clanFromVar(e.Ctx, a.GuildID, e.Vars["clan"])
	if err != nil {
		return err
	}
	deleteRoles := e.Vars["roles"] == "1"
	ranks, err := b.Store.Ranks(e.Ctx, c.ID)
	if err != nil {
		return err
	}
	members, err := b.Store.DeleteClan(e.Ctx, c.ID)
	if err != nil {
		return err
	}
	if err := e.UpdateMessage(upd(successBox(fmt.Sprintf("تم حذف **%s** (%d عضو).", c.Display(), len(members))))); err != nil {
		return err
	}
	b.audit(e.Ctx, c, a.ID, 0, actDelete, fmt.Sprintf("%d عضو", len(members)))
	go func() {
		ctx := context.Background()
		if deleteRoles {
			ids := []snowflake.ID{c.RoleID}
			for _, r := range ranks {
				ids = append(ids, r.RoleID)
			}
			for _, id := range ids {
				if id != 0 {
					_ = b.Client.Rest.DeleteRole(c.GuildID, id, rest.WithCtx(ctx))
				}
			}
			return
		}
		for _, m := range members {
			_ = b.revokeClanRoles(ctx, c, m.Rank, m.UserID)
		}
	}()
	return nil
}

// ---------------------------------------------------------------------------
// membership overrides

func (b *Bot) cmdManageSetLeader(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	c, err := b.resolveClan(e.Ctx, a.GuildID, data.String("clan"))
	if err != nil {
		return err
	}
	u := data.User("user")
	if u.Bot {
		return fail("ما ينفع البوت يكون قائد.")
	}
	current, err := b.Store.ClanIDOf(e.Ctx, a.GuildID, u.ID)
	if err != nil {
		return err
	}
	if current != 0 && current != c.ID {
		return fail("%s في كلان ثاني، أخرجه أول بـ `/manage forceremove`.", mention(u.ID))
	}
	added := false
	if current == 0 {
		if _, err := b.Store.AddMember(e.Ctx, a.GuildID, c.ID, u.ID); err != nil {
			return err
		}
		added = true
	}
	if err := b.transferLeadership(e.Ctx, e, a, c, u.ID); err != nil {
		return err
	}
	if added && c.RoleID != 0 {
		b.warnAfter(e, b.syncRoles(e.Ctx, a.GuildID, u.ID, []snowflake.ID{c.RoleID}, nil))
	}
	return nil
}

func (b *Bot) cmdManageForceAdd(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	c, err := b.resolveClan(e.Ctx, a.GuildID, data.String("clan"))
	if err != nil {
		return err
	}
	u := data.User("user")
	if u.Bot {
		return fail("البوتات ما تنضم للكلانات.")
	}
	return b.directAdd(e.Ctx, e, a.ID, c, u.ID)
}

func (b *Bot) cmdManageForceRemove(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	u := data.User("user")
	tm, c, err := b.targetMember(e.Ctx, a.GuildID, u)
	if err != nil {
		return err
	}
	if _, err := b.Store.RemoveMember(e.Ctx, a.GuildID, u.ID); err != nil {
		return err
	}
	if err := e.CreateMessage(ephemeral(successBox(fmt.Sprintf("تم إخراج %s من **%s**.", mention(u.ID), c.Display())))); err != nil {
		return err
	}
	b.warnAfter(e, b.revokeClanRoles(e.Ctx, c, tm.Rank, u.ID))
	b.audit(e.Ctx, c, a.ID, u.ID, actKick, "إخراج بواسطة الإدارة")
	if tm.Rank.IsLeader {
		b.handleLeaderGone(e.Ctx, c)
	}
	return nil
}

// ---------------------------------------------------------------------------
// points

func (b *Bot) cmdManagePoints(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	u := data.User("user")
	amount := data.Int("amount")
	if amount == 0 {
		return fail("العدد لازم يكون غير صفر.")
	}
	reason := strings.TrimSpace(data.String("reason"))
	clanID, err := b.Store.ClanIDOf(e.Ctx, a.GuildID, u.ID)
	if err != nil {
		return err
	}
	if err := b.Store.AddAdjustment(e.Ctx, store.Adjustment{GuildID: a.GuildID, ClanID: clanID, UserID: u.ID, Amount: amount, Reason: reason, ByID: a.ID}); err != nil {
		return err
	}
	verb := "إضافة"
	if amount < 0 {
		verb = "خصم"
	}
	body := fmt.Sprintf("%s **%s** نقطة لـ %s", verb, num(abs(amount)), mention(u.ID))
	if reason != "" {
		body += "\n📝 " + reason
	}
	if err := e.CreateMessage(msg(box(colorGold, "🎯 تعديل نقاط", body))); err != nil {
		return err
	}
	if clanID != 0 {
		if c, err := b.Store.Clan(e.Ctx, clanID); err == nil {
			b.audit(e.Ctx, c, a.ID, u.ID, actPoints, body)
		}
	}
	return nil
}

func (b *Bot) cmdManageClanPoints(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	c, err := b.resolveClan(e.Ctx, a.GuildID, data.String("clan"))
	if err != nil {
		return err
	}
	amount := data.Int("amount")
	if amount == 0 {
		return fail("العدد لازم يكون غير صفر.")
	}
	reason := strings.TrimSpace(data.String("reason"))
	if err := b.Store.AddAdjustment(e.Ctx, store.Adjustment{GuildID: a.GuildID, ClanID: c.ID, Amount: amount, Reason: reason, ByID: a.ID}); err != nil {
		return err
	}
	verb := "إضافة"
	if amount < 0 {
		verb = "خصم"
	}
	body := fmt.Sprintf("%s **%s** نقطة لكلان **%s**", verb, num(abs(amount)), c.Display())
	if reason != "" {
		body += "\n📝 " + reason
	}
	if err := e.CreateMessage(msg(box(colorGold, "🎯 تعديل نقاط كلان", body))); err != nil {
		return err
	}
	b.audit(e.Ctx, c, a.ID, 0, actPoints, body)
	return nil
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// ---------------------------------------------------------------------------
// public panels

func (b *Bot) cmdManageLeaderboard(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	ch, ok := data.OptChannel("channel")
	if !ok {
		if _, err := b.Store.UpdateSettings(e.Ctx, a.GuildID, func(s *store.Settings) { s.LBChannelID, s.LBMessageID = 0, 0 }); err != nil {
			return err
		}
		return e.CreateMessage(ephemeral(successBox("تم إيقاف لوحة الترتيب التلقائية.")))
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	st, err := b.Store.UpdateSettings(e.Ctx, a.GuildID, func(s *store.Settings) { s.LBChannelID, s.LBMessageID = ch.ID, 0 })
	if err != nil {
		return err
	}
	if err := b.publishBoard(e.Ctx, st); err != nil {
		_, _ = b.Store.UpdateSettings(e.Ctx, a.GuildID, func(s *store.Settings) { s.LBChannelID, s.LBMessageID = 0, 0 })
		if isPermissionError(err) {
			return fail("البوت ما يقدر يرسل في <#%s>. تأكد من صلاحيات **View Channel** و **Send Messages**.", ch.ID)
		}
		return err
	}
	_, err = e.UpdateInteractionResponse(upd(successBox("لوحة الترتيب انتشرت في <#" + ch.ID.String() + "> وبتتحدث كل 5 دقائق.")))
	return err
}

func (b *Bot) cmdManageApplyPanel(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	if _, err := b.manager(e.Ctx, e); err != nil {
		return err
	}
	ch := data.Channel("channel")
	m := msg(discord.NewContainer(
		text("# 🛡️ التقديم على الكلانات"),
		text("تبي تنضم لكلان؟ اضغط الزر تحت، اختر الكلان وعبّ النموذج.\nقادة الكلانات بيراجعون طلبك ويوصلك الرد بالخاص."),
		sep(),
		text("📌 **قبل ما تقدم:**\n• تقدر تكون في كلان واحد بس\n• تفاعلك (رسائل + فويس) هو اللي يرفع كلانك بالترتيب\n• الرتب العليا في الكلان تنعطى بالتفاعل أو من القائد"),
		discord.NewActionRow(
			discord.NewSuccessButton("قدّم على كلان", "/ap/menu").WithEmoji(emoji("📝")),
			discord.NewSecondaryButton("ترتيب الكلانات", "/lbk/clans/week/0").WithEmoji(emoji("🏆")),
		),
	).WithAccentColor(colorPrimary))
	if _, err := b.Client.Rest.CreateMessage(ch.ID, m, rest.WithCtx(e.Ctx)); err != nil {
		if isPermissionError(err) {
			return fail("البوت ما يقدر يرسل في <#%s>.", ch.ID)
		}
		return err
	}
	return e.CreateMessage(ephemeral(successBox("لوحة التقديم انتشرت في <#" + ch.ID.String() + ">.")))
}

// ---------------------------------------------------------------------------
// setup panel

func setupView(st store.Settings) []discord.LayoutComponent {
	mgr := "— (أصحاب صلاحية Manage Server فقط)"
	if st.ManagerRoleID != 0 {
		mgr = "<@&" + st.ManagerRoleID.String() + ">"
	}
	ch := func(id snowflake.ID) string {
		if id == 0 {
			return "—"
		}
		return "<#" + id.String() + ">"
	}
	ignored := "—"
	if len(st.IgnoredChannels) > 0 {
		var parts []string
		for _, id := range st.IgnoredChannels {
			parts = append(parts, ch(id))
		}
		ignored = strings.Join(parts, " ")
	}
	general := strings.Join([]string{
		"🛡️ **رتبة المسؤولين:** " + mgr,
		"📜 **روم السجلات:** " + ch(st.LogChannelID),
		"📬 **روم التقديمات الافتراضي:** " + ch(st.AppsChannelID),
		"🏆 **لوحة الترتيب:** " + ch(st.LBChannelID) + " • `/manage leaderboard`",
		"🚫 **رومات ما ينحسب فيها تفاعل:** " + ignored,
	}, "\n")
	points := fmt.Sprintf("### 🎯 النقاط\n💬 **رسالة:** %d نقطة • مرة كل %d ثانية • أقل طول %d حرف\n🎙️ **فويس:** %d نقطة/دقيقة • لازم %d أشخاص بالروم وبدون ديفن",
		st.MsgPoints, st.MsgCooldown, st.MsgMinLength, st.VoicePoints, st.VoiceMinUsers)
	limits := fmt.Sprintf("### 📏 الحدود\n👥 **الحد الافتراضي للأعضاء:** %d • ⏳ **انتظار بعد الرفض:** %d ساعة\n➕ **الإضافة المباشرة بدون دعوة:** %s",
		st.DefaultMaxMembers, st.ReapplyHours, onOff(st.DirectAdd))

	mgrSel := discord.NewRoleSelectMenu("/st/mgr", "🛡️ رتبة مسؤولي الكلانات").WithMinValues(0).WithMaxValues(1)
	if st.ManagerRoleID != 0 {
		mgrSel = mgrSel.SetDefaultValues(st.ManagerRoleID)
	}
	textTypes := []discord.ChannelType{discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews}
	logSel := discord.NewChannelSelectMenu("/st/log", "📜 روم السجلات").WithChannelTypes(textTypes...).WithMinValues(0).WithMaxValues(1)
	if st.LogChannelID != 0 {
		logSel = logSel.SetDefaultValues(st.LogChannelID)
	}
	appsSel := discord.NewChannelSelectMenu("/st/apps", "📬 روم التقديمات الافتراضي").WithChannelTypes(textTypes...).WithMinValues(0).WithMaxValues(1)
	if st.AppsChannelID != 0 {
		appsSel = appsSel.SetDefaultValues(st.AppsChannelID)
	}
	ignSel := discord.NewChannelSelectMenu("/st/ignore", "🚫 رومات ما ينحسب فيها تفاعل").
		WithChannelTypes(discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews, discord.ChannelTypeGuildVoice,
			discord.ChannelTypeGuildStageVoice, discord.ChannelTypeGuildForum, discord.ChannelTypeGuildCategory).
		WithMinValues(0).WithMaxValues(25)
	if len(st.IgnoredChannels) > 0 {
		ids := st.IgnoredChannels
		if len(ids) > 25 {
			ids = ids[:25]
		}
		ignSel = ignSel.SetDefaultValues(ids...)
	}
	directBtn := discord.NewSecondaryButton("الإضافة المباشرة: "+onOff(st.DirectAdd), "/st/direct")

	return []discord.LayoutComponent{discord.NewContainer(
		text("## ⚙️ إعدادات نظام الكلانات"),
		sep(),
		text(general),
		sep(),
		text(points),
		text(limits),
		sep(),
		discord.NewActionRow(mgrSel),
		discord.NewActionRow(logSel),
		discord.NewActionRow(appsSel),
		discord.NewActionRow(ignSel),
		discord.NewActionRow(
			discord.NewPrimaryButton("النقاط", "/st/points").WithEmoji(emoji("🎯")),
			discord.NewPrimaryButton("الحدود", "/st/limits").WithEmoji(emoji("📏")),
			directBtn,
		),
	).WithAccentColor(colorPrimary)}
}

func (b *Bot) cmdManageSetup(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	return e.CreateMessage(ephemeral(setupView(a.Settings)...))
}

func (b *Bot) updateSetup(e *handler.ComponentEvent, fn func(st *store.Settings)) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	st, err := b.Store.UpdateSettings(e.Ctx, a.GuildID, fn)
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(setupView(st)...))
}

func firstID(data discord.SelectMenuInteractionData) snowflake.ID {
	switch d := data.(type) {
	case discord.RoleSelectMenuInteractionData:
		if len(d.Values) > 0 {
			return d.Values[0]
		}
	case discord.ChannelSelectMenuInteractionData:
		if len(d.Values) > 0 {
			return d.Values[0]
		}
	}
	return 0
}

func (b *Bot) selSetupManager(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	id := firstID(data)
	if id == *e.GuildID() {
		return fail("اختر رتبة غير @everyone.")
	}
	return b.updateSetup(e, func(st *store.Settings) { st.ManagerRoleID = id })
}

func (b *Bot) selSetupLog(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	return b.updateSetup(e, func(st *store.Settings) { st.LogChannelID = firstID(data) })
}

func (b *Bot) selSetupApps(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	return b.updateSetup(e, func(st *store.Settings) { st.AppsChannelID = firstID(data) })
}

func (b *Bot) selSetupIgnore(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	var ids []snowflake.ID
	if d, ok := data.(discord.ChannelSelectMenuInteractionData); ok {
		ids = d.Values
	}
	return b.updateSetup(e, func(st *store.Settings) { st.IgnoredChannels = ids })
}

func (b *Bot) btnSetupDirect(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	return b.updateSetup(e, func(st *store.Settings) { st.DirectAdd = !st.DirectAdd })
}

func numInput(id string, v int, maxLen int) discord.TextInputComponent {
	return discord.NewShortTextInput(id).WithValue(strconv.Itoa(v)).WithMaxLength(maxLen).WithRequired(true)
}

func (b *Bot) btnSetupPoints(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	st := a.Settings
	return e.Modal(discord.ModalCreate{
		CustomID: "/stm/points",
		Title:    "إعدادات النقاط",
		Components: []discord.LayoutComponent{
			discord.NewLabel("نقاط الرسالة", numInput("mp", st.MsgPoints, 3)).WithDescription("0 إلى 100"),
			discord.NewLabel("وقت الانتظار بين الرسائل (ثانية)", numInput("mc", st.MsgCooldown, 4)).WithDescription("ضد السبام: رسالة وحدة تنحسب كل هالمدة"),
			discord.NewLabel("أقل طول للرسالة (حروف)", numInput("ml", st.MsgMinLength, 3)),
			discord.NewLabel("نقاط دقيقة الفويس", numInput("vp", st.VoicePoints, 3)).WithDescription("0 = إيقاف حساب الفويس"),
			discord.NewLabel("أقل عدد أشخاص بروم الفويس", numInput("vm", st.VoiceMinUsers, 2)).WithDescription("ضد الجلوس لحالك للتفريم"),
		},
	})
}

func readInt(e *handler.ModalEvent, id string, lo, hi int, label string) (int, error) {
	v, err := strconv.Atoi(strings.TrimSpace(e.Data.Text(id)))
	if err != nil || v < lo || v > hi {
		return 0, fail("%s لازم يكون رقم من %d إلى %d.", label, lo, hi)
	}
	return v, nil
}

func (b *Bot) modalSetupPoints(e *handler.ModalEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	mp, err := readInt(e, "mp", 0, 100, "نقاط الرسالة")
	if err != nil {
		return err
	}
	mc, err := readInt(e, "mc", 0, 3600, "وقت الانتظار")
	if err != nil {
		return err
	}
	ml, err := readInt(e, "ml", 0, 200, "أقل طول")
	if err != nil {
		return err
	}
	vp, err := readInt(e, "vp", 0, 100, "نقاط الفويس")
	if err != nil {
		return err
	}
	vm, err := readInt(e, "vm", 1, 25, "أقل عدد أشخاص")
	if err != nil {
		return err
	}
	st, err := b.Store.UpdateSettings(e.Ctx, a.GuildID, func(s *store.Settings) {
		s.MsgPoints, s.MsgCooldown, s.MsgMinLength, s.VoicePoints, s.VoiceMinUsers = mp, mc, ml, vp, vm
	})
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(setupView(st)...))
}

func (b *Bot) btnSetupLimits(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	st := a.Settings
	return e.Modal(discord.ModalCreate{
		CustomID: "/stm/limits",
		Title:    "الحدود",
		Components: []discord.LayoutComponent{
			discord.NewLabel("الحد الافتراضي لأعضاء الكلان", numInput("max", st.DefaultMaxMembers, 3)).WithDescription("للكلانات الجديدة • من 2 إلى 500"),
			discord.NewLabel("ساعات الانتظار بعد رفض التقديم", numInput("re", st.ReapplyHours, 3)).WithDescription("0 = يقدر يقدم فوراً"),
		},
	})
}

func (b *Bot) modalSetupLimits(e *handler.ModalEvent) error {
	a, err := b.manager(e.Ctx, e)
	if err != nil {
		return err
	}
	mx, err := readInt(e, "max", 2, 500, "الحد الافتراضي")
	if err != nil {
		return err
	}
	re, err := readInt(e, "re", 0, 720, "ساعات الانتظار")
	if err != nil {
		return err
	}
	st, err := b.Store.UpdateSettings(e.Ctx, a.GuildID, func(s *store.Settings) { s.DefaultMaxMembers, s.ReapplyHours = mx, re })
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(setupView(st)...))
}
