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

var panelPerms = store.PermSettings | store.PermManageRanks | store.PermApplications

// canPanel reports whether the actor has any management power in the clan.
func (a actor) canPanel(clanID int64) bool {
	if a.Manager {
		return true
	}
	return a.Member != nil && a.Member.ClanID == clanID && a.Member.Rank.EffectivePerms()&panelPerms != 0
}

func (b *Bot) panelHome(ctx context.Context, a actor, c store.Clan) ([]discord.LayoutComponent, error) {
	count, err := b.Store.MemberCount(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	pending, err := b.Store.PendingApplications(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	id := idStr(c.ID)
	canSettings := a.can(c.ID, store.PermSettings)

	who := "مسؤول السيرفر"
	if !a.Manager && a.Member != nil {
		who = a.Member.Rank.Label()
	}
	capacity := strconv.Itoa(count)
	if c.MaxMembers > 0 {
		capacity += "/" + strconv.Itoa(c.MaxMembers)
	}
	recruit := "🔒 مغلق"
	if c.Recruiting {
		recruit = "🔓 مفتوح"
	}
	appsCh := "روم السيرفر الافتراضي"
	if c.AppsChannelID != 0 {
		appsCh = "<#" + c.AppsChannelID.String() + ">"
	} else if a.Settings.AppsChannelID == 0 {
		appsCh = "⚠️ غير محدد (الطلبات توصل للقائد بالخاص)"
	}
	role := "بدون"
	if c.RoleID != 0 {
		role = "<@&" + c.RoleID.String() + ">"
	}
	questions := len(c.Questions)
	qLabel := "افتراضية"
	if questions > 0 {
		qLabel = strconv.Itoa(questions) + " مخصصة"
	}

	summary := strings.Join([]string{
		"👑 **القائد:** " + leaderMention(c) + "  •  👥 **الأعضاء:** " + capacity,
		"📨 **التقديم:** " + recruit + "  •  📥 **طلبات معلقة:** " + strconv.Itoa(len(pending)),
		"📬 **روم التقديمات:** " + appsCh,
		"🎭 **رتبة الكلان:** " + role + "  •  📝 **الأسئلة:** " + qLabel,
	}, "\n")

	recruitBtn := discord.NewSuccessButton("فتح التقديم", "/cp/recruit/"+id).WithEmoji(emoji("🔓"))
	if c.Recruiting {
		recruitBtn = discord.NewDangerButton("قفل التقديم", "/cp/recruit/"+id).WithEmoji(emoji("🔒"))
	}

	parts := []discord.ContainerSubComponent{
		header("## 🎛️ لوحة تحكم "+c.Display()+"\n-# دخولك بصفة: "+who, c.IconURL),
		sep(),
		text(summary),
		sep(),
		discord.NewActionRow(
			discord.NewPrimaryButton("الملف", "/cp/profile/"+id).WithEmoji(emoji("✏️")).WithDisabled(!canSettings),
			discord.NewSecondaryButton("الصور", "/cp/images/"+id).WithEmoji(emoji("🖼️")).WithDisabled(!canSettings),
			discord.NewSecondaryButton("أسئلة التقديم", "/cp/questions/"+id).WithEmoji(emoji("📝")).WithDisabled(!canSettings),
			recruitBtn.WithDisabled(!canSettings),
		),
		discord.NewActionRow(
			discord.NewPrimaryButton("الرتب", "/rk/view/"+id).WithEmoji(emoji("🏷️")),
			discord.NewPrimaryButton(fmt.Sprintf("التقديمات (%d)", len(pending)), "/cp/apps/"+id).WithEmoji(emoji("📨")).
				WithDisabled(!a.can(c.ID, store.PermApplications)),
			discord.NewSecondaryButton("الحد الأقصى", "/cp/limit/"+id).WithEmoji(emoji("👥")).WithDisabled(!a.Manager),
			discord.NewSecondaryButton("إنشاء رتبة للكلان", "/cp/mkrole/"+id).WithEmoji(emoji("🎭")).WithDisabled(!canSettings || c.RoleID != 0),
		),
	}
	if canSettings {
		chSelect := discord.NewChannelSelectMenu("/cp/appch/"+id, "📬 اختر روم استقبال التقديمات").
			WithChannelTypes(discord.ChannelTypeGuildText).WithMinValues(0).WithMaxValues(1)
		if c.AppsChannelID != 0 {
			chSelect = chSelect.SetDefaultValues(c.AppsChannelID)
		}
		parts = append(parts, discord.NewActionRow(chSelect))
	}
	if a.Manager {
		roleSelect := discord.NewRoleSelectMenu("/cp/role/"+id, "🎭 للمسؤولين: اربط رتبة ديسكورد موجودة بالكلان").WithMinValues(0).WithMaxValues(1)
		if c.RoleID != 0 {
			roleSelect = roleSelect.SetDefaultValues(c.RoleID)
		}
		parts = append(parts, discord.NewActionRow(roleSelect))
	}
	parts = append(parts, footer("التعديلات تنحفظ مباشرة وتنسجل في سجل الكلان"))
	return []discord.LayoutComponent{discord.NewContainer(parts...).WithAccentColor(clanColor(c))}, nil
}

// panelCtx loads the actor and clan for a panel component and checks access.
func (b *Bot) panelCtx(ctx context.Context, i ictx, clanVar string, perm store.Perm) (actor, store.Clan, error) {
	a, err := b.actor(ctx, i)
	if err != nil {
		return a, store.Clan{}, err
	}
	c, err := b.clanFromVar(ctx, a.GuildID, clanVar)
	if err != nil {
		return a, c, err
	}
	if perm == 0 {
		if !a.canPanel(c.ID) {
			return a, c, fail("ما عندك صلاحيات إدارة في هذا الكلان.")
		}
	} else if !a.can(c.ID, perm) {
		return a, c, fail("ما عندك صلاحية لهذا الإجراء.")
	}
	return a, c, nil
}

func (b *Bot) cmdClanPanel(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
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
	if !a.canPanel(c.ID) {
		return fail("لوحة التحكم للقائد والرتب اللي عندها صلاحيات إدارة.")
	}
	comps, err := b.panelHome(e.Ctx, a, c)
	if err != nil {
		return err
	}
	return e.CreateMessage(ephemeral(comps...))
}

func (b *Bot) btnPanelHome(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], 0)
	if err != nil {
		return err
	}
	comps, err := b.panelHome(e.Ctx, a, c)
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(comps...))
}

// refreshPanel answers a component/modal interaction by re-rendering the panel.
func (b *Bot) refreshPanel(ctx context.Context, e interface {
	UpdateMessage(discord.MessageUpdate, ...restOpt) error
}, a actor, clanID int64) error {
	c, err := b.Store.Clan(ctx, clanID)
	if err != nil {
		return err
	}
	comps, err := b.panelHome(ctx, a, c)
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(comps...))
}

func (b *Bot) btnPanelRecruit(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], store.PermSettings)
	if err != nil {
		return err
	}
	open := !c.Recruiting
	if _, err := b.Store.UpdateClan(e.Ctx, c.ID, store.ClanUpdate{Recruiting: &open}); err != nil {
		return err
	}
	state := "قفل التقديم"
	if open {
		state = "فتح التقديم"
	}
	b.audit(e.Ctx, c, a.ID, 0, actSettings, state)
	return b.refreshPanel(e.Ctx, e, a, c.ID)
}

// ---------------------------------------------------------------------------
// modals

func (b *Bot) btnPanelProfile(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	_, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], store.PermSettings)
	if err != nil {
		return err
	}
	return e.Modal(discord.ModalCreate{
		CustomID: "/cpm/profile/" + idStr(c.ID),
		Title:    "ملف الكلان",
		Components: []discord.LayoutComponent{
			discord.NewLabel("اسم الكلان", discord.NewShortTextInput("name").WithValue(c.Name).WithMinLength(2).WithMaxLength(32).WithRequired(true)),
			discord.NewLabel("التاق", discord.NewShortTextInput("tag").WithValue(c.Tag).WithMinLength(2).WithMaxLength(6).WithRequired(true)),
			discord.NewLabel("الوصف", discord.NewParagraphTextInput("desc").WithValue(c.Description).WithMaxLength(400).WithRequired(false)),
			discord.NewLabel("اللون (HEX)", discord.NewShortTextInput("color").WithValue(colorHex(c.Color)).WithMaxLength(9).WithRequired(false).
				WithPlaceholder("#E67E22")),
		},
	})
}

func (b *Bot) modalPanelProfile(e *handler.ModalEvent) error {
	a, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], store.PermSettings)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(e.Data.Text("name"))
	tag := strings.ToUpper(strings.TrimSpace(e.Data.Text("tag")))
	desc := strings.TrimSpace(e.Data.Text("desc"))
	color, ok := parseColor(e.Data.Text("color"))
	if !ok {
		return fail("اللون لازم يكون HEX مثل `#E67E22`.")
	}
	if strings.ContainsAny(name+tag, "[]`*_~|<>@") {
		return fail("الاسم والتاق ما يحتوون رموز مثل `[ ] * _ ~ | < > @`.")
	}
	if _, err := b.Store.UpdateClan(e.Ctx, c.ID, store.ClanUpdate{Name: &name, Tag: &tag, Description: &desc, Color: &color}); err != nil {
		return err
	}
	b.audit(e.Ctx, c, a.ID, 0, actSettings, "تعديل ملف الكلان")
	return b.refreshPanel(e.Ctx, e, a, c.ID)
}

func (b *Bot) btnPanelImages(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	_, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], store.PermSettings)
	if err != nil {
		return err
	}
	return e.Modal(discord.ModalCreate{
		CustomID: "/cpm/images/" + idStr(c.ID),
		Title:    "صور الكلان",
		Components: []discord.LayoutComponent{
			discord.NewLabel("رابط الشعار", discord.NewShortTextInput("icon").WithValue(c.IconURL).WithMaxLength(500).WithRequired(false).
				WithPlaceholder("https://…/logo.png")).WithDescription("يطلع جنب اسم الكلان في البطاقة"),
			discord.NewLabel("رابط البنر", discord.NewShortTextInput("banner").WithValue(c.BannerURL).WithMaxLength(500).WithRequired(false).
				WithPlaceholder("https://…/banner.png")).WithDescription("صورة عريضة تحت اسم الكلان"),
		},
	})
}

func (b *Bot) modalPanelImages(e *handler.ModalEvent) error {
	a, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], store.PermSettings)
	if err != nil {
		return err
	}
	icon := strings.TrimSpace(e.Data.Text("icon"))
	banner := strings.TrimSpace(e.Data.Text("banner"))
	if !validURL(icon) || !validURL(banner) {
		return fail("الروابط لازم تبدأ بـ `https://`.")
	}
	if _, err := b.Store.UpdateClan(e.Ctx, c.ID, store.ClanUpdate{IconURL: &icon, BannerURL: &banner}); err != nil {
		return err
	}
	b.audit(e.Ctx, c, a.ID, 0, actSettings, "تعديل صور الكلان")
	return b.refreshPanel(e.Ctx, e, a, c.ID)
}

func (b *Bot) btnPanelQuestions(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	_, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], store.PermSettings)
	if err != nil {
		return err
	}
	current := c.EffectiveQuestions()
	comps := []discord.LayoutComponent{}
	for i := 0; i < store.MaxQuestions; i++ {
		input := discord.NewShortTextInput("q" + strconv.Itoa(i)).WithMaxLength(45).WithRequired(false)
		if i < len(current) {
			input = input.WithValue(current[i])
		}
		comps = append(comps, discord.NewLabel("السؤال "+strconv.Itoa(i+1), input))
	}
	return e.Modal(discord.ModalCreate{CustomID: "/cpm/questions/" + idStr(c.ID), Title: "أسئلة التقديم (اترك الكل فاضي للافتراضي)", Components: comps})
}

func (b *Bot) modalPanelQuestions(e *handler.ModalEvent) error {
	a, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], store.PermSettings)
	if err != nil {
		return err
	}
	var qs []string
	for i := 0; i < store.MaxQuestions; i++ {
		if q := strings.TrimSpace(e.Data.Text("q" + strconv.Itoa(i))); q != "" {
			qs = append(qs, q)
		}
	}
	if _, err := b.Store.UpdateClan(e.Ctx, c.ID, store.ClanUpdate{Questions: &qs}); err != nil {
		return err
	}
	b.audit(e.Ctx, c, a.ID, 0, actSettings, fmt.Sprintf("تعديل أسئلة التقديم (%d)", len(qs)))
	return b.refreshPanel(e.Ctx, e, a, c.ID)
}

func (b *Bot) btnPanelLimit(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], 0)
	if err != nil {
		return err
	}
	if err := a.requireManager(); err != nil {
		return err
	}
	return e.Modal(discord.ModalCreate{
		CustomID: "/cpm/limit/" + idStr(c.ID),
		Title:    "الحد الأقصى للأعضاء",
		Components: []discord.LayoutComponent{
			discord.NewLabel("عدد الأعضاء", discord.NewShortTextInput("max").WithValue(strconv.Itoa(c.MaxMembers)).WithMaxLength(3).WithRequired(true)).
				WithDescription("من 2 إلى 500"),
		},
	})
}

func (b *Bot) modalPanelLimit(e *handler.ModalEvent) error {
	a, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], 0)
	if err != nil {
		return err
	}
	if err := a.requireManager(); err != nil {
		return err
	}
	n, err := strconv.Atoi(strings.TrimSpace(e.Data.Text("max")))
	if err != nil || n < 2 || n > 500 {
		return fail("الحد لازم يكون رقم من 2 إلى 500.")
	}
	if _, err := b.Store.UpdateClan(e.Ctx, c.ID, store.ClanUpdate{MaxMembers: &n}); err != nil {
		return err
	}
	b.audit(e.Ctx, c, a.ID, 0, actSettings, fmt.Sprintf("الحد الأقصى للأعضاء: %d", n))
	return b.refreshPanel(e.Ctx, e, a, c.ID)
}

// ---------------------------------------------------------------------------
// selects

func (b *Bot) selPanelAppsChannel(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	a, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], store.PermSettings)
	if err != nil {
		return err
	}
	var ch snowflake.ID
	if sel, ok := data.(discord.ChannelSelectMenuInteractionData); ok && len(sel.Values) > 0 {
		ch = sel.Values[0]
	}
	if _, err := b.Store.UpdateClan(e.Ctx, c.ID, store.ClanUpdate{AppsChannelID: &ch}); err != nil {
		return err
	}
	detail := "روم التقديمات: الافتراضي"
	if ch != 0 {
		detail = "روم التقديمات: <#" + ch.String() + ">"
	}
	b.audit(e.Ctx, c, a.ID, 0, actSettings, detail)
	return b.refreshPanel(e.Ctx, e, a, c.ID)
}

func (b *Bot) selPanelClanRole(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	a, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], 0)
	if err != nil {
		return err
	}
	if err := a.requireManager(); err != nil {
		return err
	}
	var roleID snowflake.ID
	if sel, ok := data.(discord.RoleSelectMenuInteractionData); ok && len(sel.Values) > 0 {
		role := sel.Resolved.Roles[sel.Values[0]]
		role.ID = sel.Values[0]
		if err := b.checkLinkableRole(a.GuildID, role); err != nil {
			return err
		}
		roleID = role.ID
	}
	if err := b.linkClanRole(e.Ctx, a, c, roleID); err != nil {
		return err
	}
	return b.refreshPanel(e.Ctx, e, a, c.ID)
}

func (b *Bot) btnPanelMakeRole(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], store.PermSettings)
	if err != nil {
		return err
	}
	if c.RoleID != 0 {
		return fail("الكلان عنده رتبة أصلاً.")
	}
	role, err := b.createPlainRole(e.Ctx, a.GuildID, c.Display(), c.Color)
	if err != nil {
		return err
	}
	if err := b.linkClanRole(e.Ctx, a, c, role.ID); err != nil {
		return err
	}
	return b.refreshPanel(e.Ctx, e, a, c.ID)
}

// linkClanRole stores the clan role and moves every member from the old role to the new one.
func (b *Bot) linkClanRole(ctx context.Context, a actor, c store.Clan, roleID snowflake.ID) error {
	old := c.RoleID
	if _, err := b.Store.UpdateClan(ctx, c.ID, store.ClanUpdate{RoleID: &roleID}); err != nil {
		return err
	}
	members, err := b.Store.ClanMembers(ctx, c.ID)
	if err != nil {
		return err
	}
	users := make([]snowflake.ID, len(members))
	for i, m := range members {
		users[i] = m.UserID
	}
	b.applyRoleToMembers(c.GuildID, old, roleID, users)
	detail := "إلغاء ربط رتبة الكلان"
	if roleID != 0 {
		detail = "رتبة الكلان: <@&" + roleID.String() + ">"
	}
	b.audit(ctx, c, a.ID, 0, actSettings, detail)
	return nil
}

// ---------------------------------------------------------------------------
// pending applications

func (b *Bot) btnPanelApps(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	_, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], store.PermApplications)
	if err != nil {
		return err
	}
	apps, err := b.Store.PendingApplications(e.Ctx, c.ID)
	if err != nil {
		return err
	}
	parts := []discord.ContainerSubComponent{text("## 📨 طلبات " + c.Display() + " المعلقة"), sep()}
	if len(apps) == 0 {
		parts = append(parts, text("ما فيه طلبات معلقة 🎉"))
	} else {
		var lines []string
		var options []discord.StringSelectMenuOption
		for i, app := range apps {
			if i >= 25 {
				break
			}
			line := fmt.Sprintf("`#%d` %s • %s", app.ID, mention(app.UserID), ts(app.CreatedAt, "R"))
			if app.MessageID != 0 {
				line += " • [فتح الرسالة](" + discord.MessageURL(app.GuildID, app.ChannelID, app.MessageID) + ")"
			}
			lines = append(lines, line)
			name := app.UserID.String()
			if m, ok := b.Client.Caches.Member(app.GuildID, app.UserID); ok {
				name = m.User.Username
			}
			options = append(options, discord.NewStringSelectMenuOption(truncate(fmt.Sprintf("#%d — %s", app.ID, name), 100), idStr(app.ID)))
		}
		parts = append(parts, text(strings.Join(lines, "\n")),
			discord.NewActionRow(discord.NewStringSelectMenu("/ap/show", "اختر طلب لمراجعته", options...)))
	}
	parts = append(parts, sep(), discord.NewActionRow(discord.NewSecondaryButton("رجوع", "/cp/home/"+idStr(c.ID)).WithEmoji(emoji("↩️"))))
	return e.UpdateMessage(upd(discord.NewContainer(parts...).WithAccentColor(clanColor(c))))
}
