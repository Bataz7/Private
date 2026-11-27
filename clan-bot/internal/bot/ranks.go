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

// canEditRank: rank managers can only edit ranks below their own level; leaders and managers edit all.
func (a actor) canEditRank(c store.Clan, r store.Rank) bool {
	if !a.can(c.ID, store.PermManageRanks) {
		return false
	}
	if a.Manager || a.isLeaderOf(c) {
		return true
	}
	return r.Level < a.level(c.ID)
}

// grantablePerms is the set of permissions an actor may hand out.
func (a actor) grantablePerms(c store.Clan) store.Perm {
	if a.Manager || a.isLeaderOf(c) {
		return store.AllPerms
	}
	if a.Member == nil {
		return 0
	}
	return a.Member.Rank.EffectivePerms()
}

func (b *Bot) ranksView(ctx context.Context, a actor, c store.Clan) ([]discord.LayoutComponent, error) {
	ranks, err := b.Store.Ranks(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	stats, err := b.Store.RankStats(ctx, c.ID, b.Store.SinceDay(store.PeriodWeek))
	if err != nil {
		return nil, err
	}
	var lines []string
	var options []discord.StringSelectMenuOption
	for _, r := range ranks {
		st := stats[r.ID]
		line := fmt.Sprintf("**%s** `مستوى %d`", r.Label(), r.Level)
		if r.RoleID != 0 {
			line += " <@&" + r.RoleID.String() + ">"
		}
		meta := fmt.Sprintf("👥 %d • ⭐ %s نقطة", st.Members, num(st.Points))
		if r.IsLeader {
			meta += " • كل الصلاحيات"
		} else {
			meta += " • " + permLines(r.Perms)
		}
		if r.MinPoints > 0 {
			meta += fmt.Sprintf(" • 🎖️ تلقائي عند %s نقطة", num(r.MinPoints))
		}
		lines = append(lines, line+"\n-# "+meta)
		if a.canEditRank(c, r) {
			options = append(options, discord.NewStringSelectMenuOption(truncate(r.Label(), 100), idStr(r.ID)).
				WithDescription(fmt.Sprintf("مستوى %d • %d عضو", r.Level, st.Members)))
		}
	}
	id := idStr(c.ID)
	parts := []discord.ContainerSubComponent{
		header("## 🏷️ رتب "+c.Display()+"\n-# من الأعلى للأقل • النقاط = تفاعل أعضاء الرتبة آخر 7 أيام", c.IconURL),
		sep(),
		text(strings.Join(lines, "\n")),
		sep(),
	}
	if len(options) > 0 {
		parts = append(parts, discord.NewActionRow(discord.NewStringSelectMenu("/rk/pick/"+id, "✏️ اختر رتبة لتعديلها", options...)))
	}
	parts = append(parts, discord.NewActionRow(
		discord.NewSuccessButton("رتبة جديدة", "/rk/new/"+id).WithEmoji(emoji("➕")).
			WithDisabled(!a.can(c.ID, store.PermManageRanks) || len(ranks) >= store.MaxRanks),
		discord.NewSecondaryButton("رجوع للوحة", "/cp/home/"+id).WithEmoji(emoji("↩️")),
	), footer("المستوى يحدد الأقدمية: الأعلى يقدر يدير الأقل منه • الرتب اللي لها حد نقاط يترقى لها العضو تلقائياً"))
	return []discord.LayoutComponent{discord.NewContainer(parts...).WithAccentColor(clanColor(c))}, nil
}

func (b *Bot) rankEditor(ctx context.Context, a actor, c store.Clan, r store.Rank) ([]discord.LayoutComponent, error) {
	stats, err := b.Store.RankStats(ctx, c.ID, b.Store.SinceDay(store.PeriodWeek))
	if err != nil {
		return nil, err
	}
	st := stats[r.ID]
	role := "بدون"
	if r.RoleID != 0 {
		role = "<@&" + r.RoleID.String() + ">"
	}
	auto := "يدوي فقط"
	if r.MinPoints > 0 {
		auto = "عند " + num(r.MinPoints) + " نقطة في الكلان"
	}
	perms := "كل الصلاحيات"
	if !r.IsLeader {
		perms = permLines(r.Perms)
	}
	parts := []discord.ContainerSubComponent{
		text(fmt.Sprintf("## %s\n-# مستوى %d • %d عضو • ⭐ %s نقطة آخر 7 أيام", r.Label(), r.Level, st.Members, num(st.Points))),
		sep(),
		text(strings.Join([]string{
			"🔑 **الصلاحيات:** " + perms,
			"🎭 **رتبة الديسكورد:** " + role,
			"🎖️ **الترقية التلقائية:** " + auto,
		}, "\n")),
		sep(),
	}
	rid := idStr(r.ID)
	if !r.IsLeader {
		grant := a.grantablePerms(c)
		var options []discord.StringSelectMenuOption
		for _, p := range store.PermList {
			if !grant.Has(p.Perm) {
				continue
			}
			options = append(options, discord.NewStringSelectMenuOption(p.Name, p.Key).WithEmoji(emoji(p.Emoji)).WithDefault(r.Perms.Has(p.Perm)))
		}
		if len(options) > 0 {
			parts = append(parts, discord.NewActionRow(discord.NewStringSelectMenu("/rk/perms/"+rid, "🔑 صلاحيات الرتبة", options...).
				WithMinValues(0).WithMaxValues(len(options))))
		}
	}
	if a.Manager {
		rs := discord.NewRoleSelectMenu("/rk/role/"+rid, "🎭 للمسؤولين: اربط رتبة ديسكورد").WithMinValues(0).WithMaxValues(1)
		if r.RoleID != 0 {
			rs = rs.SetDefaultValues(r.RoleID)
		}
		parts = append(parts, discord.NewActionRow(rs))
	}
	buttons := []discord.InteractiveComponent{
		discord.NewPrimaryButton("تعديل", "/rk/edit/"+rid).WithEmoji(emoji("✏️")),
		discord.NewSecondaryButton("إنشاء رتبة ديسكورد", "/rk/mkrole/"+rid).WithEmoji(emoji("🎭")).WithDisabled(r.RoleID != 0),
	}
	if !r.IsLeader {
		buttons = append(buttons, discord.NewDangerButton("حذف", "/rk/del/"+rid).WithEmoji(emoji("🗑️")))
	}
	buttons = append(buttons, discord.NewSecondaryButton("الرتب", "/rk/view/"+idStr(c.ID)).WithEmoji(emoji("↩️")))
	parts = append(parts, discord.NewActionRow(buttons...))
	return []discord.LayoutComponent{discord.NewContainer(parts...).WithAccentColor(clanColor(c))}, nil
}

// rankCtx loads actor, rank and clan for a rank component and checks edit rights.
func (b *Bot) rankCtx(ctx context.Context, i ictx, rankVar string) (actor, store.Clan, store.Rank, error) {
	a, err := b.actor(ctx, i)
	if err != nil {
		return a, store.Clan{}, store.Rank{}, err
	}
	r, err := b.Store.Rank(ctx, parseID(rankVar))
	if err != nil {
		return a, store.Clan{}, r, fail("الرتبة هذي ما عادت موجودة.")
	}
	c, err := b.clanFromVar(ctx, a.GuildID, idStr(r.ClanID))
	if err != nil {
		return a, c, r, err
	}
	if !a.canEditRank(c, r) {
		return a, c, r, fail("ما تقدر تعدل هذي الرتبة (لازم تكون أعلى منها وعندك صلاحية إدارة الرتب).")
	}
	return a, c, r, nil
}

func (b *Bot) btnRanksView(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], 0)
	if err != nil {
		return err
	}
	comps, err := b.ranksView(e.Ctx, a, c)
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(comps...))
}

func (b *Bot) selRankPick(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	sel, ok := data.(discord.StringSelectMenuInteractionData)
	if !ok || len(sel.Values) == 0 {
		return nil
	}
	a, c, r, err := b.rankCtx(e.Ctx, e, sel.Values[0])
	if err != nil {
		return err
	}
	comps, err := b.rankEditor(e.Ctx, a, c, r)
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(comps...))
}

func (b *Bot) showRankEditor(ctx context.Context, e interface {
	UpdateMessage(discord.MessageUpdate, ...restOpt) error
}, a actor, c store.Clan, rankID int64) error {
	r, err := b.Store.Rank(ctx, rankID)
	if err != nil {
		return err
	}
	comps, err := b.rankEditor(ctx, a, c, r)
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(comps...))
}

func (b *Bot) selRankPerms(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	a, c, r, err := b.rankCtx(e.Ctx, e, e.Vars["rank"])
	if err != nil {
		return err
	}
	if r.IsLeader {
		return fail("القائد عنده كل الصلاحيات دائماً.")
	}
	sel, _ := data.(discord.StringSelectMenuInteractionData)
	grant := a.grantablePerms(c)
	var chosen store.Perm
	for _, v := range sel.Values {
		for _, p := range store.PermList {
			if p.Key == v && grant.Has(p.Perm) {
				chosen |= p.Perm
			}
		}
	}
	r.Perms = (r.Perms &^ grant) | chosen
	if _, err := b.Store.UpdateRank(e.Ctx, r); err != nil {
		return err
	}
	b.audit(e.Ctx, c, a.ID, 0, actRanks, "صلاحيات "+r.Label()+": "+permLines(r.Perms))
	return b.showRankEditor(e.Ctx, e, a, c, r.ID)
}

func (b *Bot) selRankRole(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	a, c, r, err := b.rankCtx(e.Ctx, e, e.Vars["rank"])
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
	if err := b.linkRankRole(e.Ctx, a, c, r, roleID); err != nil {
		return err
	}
	return b.showRankEditor(e.Ctx, e, a, c, r.ID)
}

func (b *Bot) btnRankMakeRole(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, c, r, err := b.rankCtx(e.Ctx, e, e.Vars["rank"])
	if err != nil {
		return err
	}
	if r.RoleID != 0 {
		return fail("الرتبة مربوطة برتبة ديسكورد أصلاً.")
	}
	role, err := b.createPlainRole(e.Ctx, a.GuildID, "["+c.Tag+"] "+r.Name, 0)
	if err != nil {
		return err
	}
	if err := b.linkRankRole(e.Ctx, a, c, r, role.ID); err != nil {
		return err
	}
	return b.showRankEditor(e.Ctx, e, a, c, r.ID)
}

func (b *Bot) linkRankRole(ctx context.Context, a actor, c store.Clan, r store.Rank, roleID snowflake.ID) error {
	old := r.RoleID
	r.RoleID = roleID
	if _, err := b.Store.UpdateRank(ctx, r); err != nil {
		return err
	}
	members, err := b.Store.ClanMembers(ctx, c.ID)
	if err != nil {
		return err
	}
	var users []snowflake.ID
	for _, m := range members {
		if m.RankID == r.ID {
			users = append(users, m.UserID)
		}
	}
	b.applyRoleToMembers(c.GuildID, old, roleID, users)
	detail := "إلغاء ربط رتبة ديسكورد من " + r.Label()
	if roleID != 0 {
		detail = r.Label() + " ← <@&" + roleID.String() + ">"
	}
	b.audit(ctx, c, a.ID, 0, actRanks, detail)
	return nil
}

// ---------------------------------------------------------------------------
// create / edit

func rankModal(customID, title string, r store.Rank) discord.ModalCreate {
	comps := []discord.LayoutComponent{
		discord.NewLabel("اسم الرتبة", discord.NewShortTextInput("name").WithValue(r.Name).WithMinLength(1).WithMaxLength(32).WithRequired(true)),
		discord.NewLabel("الإيموجي", discord.NewShortTextInput("emoji").WithValue(r.Emoji).WithMaxLength(32).WithRequired(false).WithPlaceholder("⚔️")),
	}
	if !r.IsLeader {
		level := ""
		if r.Level > 0 {
			level = strconv.Itoa(r.Level)
		}
		comps = append(comps,
			discord.NewLabel("المستوى (1-99)", discord.NewShortTextInput("level").WithValue(level).WithMaxLength(2).WithRequired(true)).
				WithDescription("الأعلى = أقدم. القائد مستواه 100"),
			discord.NewLabel("نقاط الترقية التلقائية", discord.NewShortTextInput("points").WithValue(strconv.Itoa(r.MinPoints)).WithMaxLength(7).WithRequired(false)).
				WithDescription("0 = يدوي فقط. غيرها = يترقى العضو لها تلقائياً لما يوصل النقاط"),
		)
	}
	return discord.ModalCreate{CustomID: customID, Title: title, Components: comps}
}

// readRankModal parses the rank modal; for the leader rank only name and emoji are read.
func readRankModal(e *handler.ModalEvent, r store.Rank) (store.Rank, error) {
	r.Name = strings.TrimSpace(e.Data.Text("name"))
	r.Emoji = strings.TrimSpace(e.Data.Text("emoji"))
	if r.Name == "" {
		return r, fail("اسم الرتبة مطلوب.")
	}
	if r.IsLeader {
		return r, nil
	}
	level, err := strconv.Atoi(strings.TrimSpace(e.Data.Text("level")))
	if err != nil || level < 1 || level >= store.LeaderLevel {
		return r, fail("المستوى لازم يكون رقم من 1 إلى 99.")
	}
	r.Level = level
	pts := 0
	if v := strings.TrimSpace(e.Data.Text("points")); v != "" {
		pts, err = strconv.Atoi(v)
		if err != nil || pts < 0 {
			return r, fail("نقاط الترقية لازم تكون رقم 0 أو أكثر.")
		}
	}
	r.MinPoints = pts
	return r, nil
}

func (b *Bot) btnRankNew(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	_, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], store.PermManageRanks)
	if err != nil {
		return err
	}
	return e.Modal(rankModal("/rkm/new/"+idStr(c.ID), "رتبة جديدة", store.Rank{}))
}

func (b *Bot) modalRankNew(e *handler.ModalEvent) error {
	a, c, err := b.panelCtx(e.Ctx, e, e.Vars["clan"], store.PermManageRanks)
	if err != nil {
		return err
	}
	r, err := readRankModal(e, store.Rank{ClanID: c.ID})
	if err != nil {
		return err
	}
	if !a.Manager && !a.isLeaderOf(c) && r.Level >= a.level(c.ID) {
		return fail("ما تقدر تنشئ رتبة مستواها مساوي لرتبتك أو أعلى.")
	}
	r, err = b.Store.CreateRank(e.Ctx, r)
	if err != nil {
		return err
	}
	b.audit(e.Ctx, c, a.ID, 0, actRanks, fmt.Sprintf("رتبة جديدة: %s (مستوى %d)", r.Label(), r.Level))
	return b.showRankEditor(e.Ctx, e, a, c, r.ID)
}

func (b *Bot) btnRankEdit(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	_, _, r, err := b.rankCtx(e.Ctx, e, e.Vars["rank"])
	if err != nil {
		return err
	}
	return e.Modal(rankModal("/rkm/edit/"+idStr(r.ID), "تعديل "+truncate(r.Name, 30), r))
}

func (b *Bot) modalRankEdit(e *handler.ModalEvent) error {
	a, c, r, err := b.rankCtx(e.Ctx, e, e.Vars["rank"])
	if err != nil {
		return err
	}
	updated, err := readRankModal(e, r)
	if err != nil {
		return err
	}
	if !a.Manager && !a.isLeaderOf(c) && updated.Level >= a.level(c.ID) {
		return fail("ما تقدر ترفع الرتبة لمستوى مساوي لرتبتك أو أعلى.")
	}
	if _, err := b.Store.UpdateRank(e.Ctx, updated); err != nil {
		return err
	}
	b.audit(e.Ctx, c, a.ID, 0, actRanks, fmt.Sprintf("تعديل رتبة: %s ← %s (مستوى %d)", r.Label(), updated.Label(), updated.Level))
	return b.showRankEditor(e.Ctx, e, a, c, r.ID)
}

// ---------------------------------------------------------------------------
// delete

func (b *Bot) btnRankDelete(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	_, c, r, err := b.rankCtx(e.Ctx, e, e.Vars["rank"])
	if err != nil {
		return err
	}
	if r.IsLeader {
		return fail("رتبة القائد ما تنحذف.")
	}
	stats, err := b.Store.RankStats(e.Ctx, c.ID, 0)
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(discord.NewContainer(
		text("### 🗑️ حذف رتبة "+r.Label()+"؟"),
		text(fmt.Sprintf("الأعضاء اللي عليها (%d) بينتقلون لأقرب رتبة تحتها.", stats[r.ID].Members)),
		discord.NewActionRow(
			discord.NewDangerButton("احذف", "/rk/delok/"+idStr(r.ID)),
			discord.NewSecondaryButton("إلغاء", "/rk/view/"+idStr(c.ID)),
		),
	).WithAccentColor(colorDanger)))
}

func (b *Bot) btnRankDeleteConfirm(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, c, r, err := b.rankCtx(e.Ctx, e, e.Vars["rank"])
	if err != nil {
		return err
	}
	moved, fallback, err := b.Store.DeleteRank(e.Ctx, r.ID)
	if err != nil {
		return err
	}
	if r.RoleID != fallback.RoleID {
		go func() {
			ctx := context.Background()
			for _, u := range moved {
				_ = b.swapRankRoles(ctx, c.GuildID, u, r, fallback)
			}
		}()
	}
	b.audit(e.Ctx, c, a.ID, 0, actRanks, fmt.Sprintf("حذف رتبة: %s (%d عضو انتقلوا إلى %s)", r.Label(), len(moved), fallback.Label()))
	comps, err := b.ranksView(e.Ctx, a, c)
	if err != nil {
		return err
	}
	return e.UpdateMessage(upd(comps...))
}
