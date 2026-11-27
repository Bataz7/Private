package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"clanbot/internal/store"
)

// applyCheck validates that the actor may apply to the clan right now.
func (b *Bot) applyCheck(ctx context.Context, a actor, c store.Clan) error {
	if a.Member != nil {
		if a.Member.ClanID == c.ID {
			return fail("أنت عضو في **%s** أصلاً.", c.Name)
		}
		return fail("أنت في كلان ثاني. اطلع منه أول بـ `/clan leave`.")
	}
	if !c.Recruiting {
		return fail("التقديم على **%s** مغلق حالياً.", c.Name)
	}
	count, err := b.Store.MemberCount(ctx, c.ID)
	if err != nil {
		return err
	}
	if c.MaxMembers > 0 && count >= c.MaxMembers {
		return fail("**%s** ممتلئ (%d/%d).", c.Name, count, c.MaxMembers)
	}
	pending, err := b.Store.UserPendingApplications(ctx, a.GuildID, a.ID)
	if err != nil {
		return err
	}
	for _, p := range pending {
		if p.ClanID == c.ID {
			return fail("عندك طلب معلّق على **%s** من %s، انتظر الرد.", c.Name, ts(p.CreatedAt, "R"))
		}
	}
	if len(pending) >= 3 {
		return fail("عندك 3 طلبات معلقة. انتظر الرد عليها أو اسحب واحد منها.")
	}
	if a.Settings.ReapplyHours > 0 {
		last, err := b.Store.LastRejection(ctx, a.GuildID, a.ID, c.ID)
		if err != nil {
			return err
		}
		if next := last.Add(time.Duration(a.Settings.ReapplyHours) * time.Hour); !last.IsZero() && time.Now().Before(next) {
			return fail("انرفض طلبك على **%s** قبل فترة. تقدر تقدم مرة ثانية %s.", c.Name, ts(next, "R"))
		}
	}
	return nil
}

func applyModal(c store.Clan) discord.ModalCreate {
	comps := []discord.LayoutComponent{}
	for i, q := range c.EffectiveQuestions() {
		if i >= store.MaxQuestions {
			break
		}
		comps = append(comps, discord.NewLabel(truncate(q, 45),
			discord.NewParagraphTextInput("q"+strconv.Itoa(i)).WithRequired(true).WithMinLength(2).WithMaxLength(500)))
	}
	return discord.ModalCreate{CustomID: "/apf/" + idStr(c.ID), Title: truncate("تقديم على "+c.Name, 45), Components: comps}
}

// applyMenu lists the clans the actor can apply to, plus their pending applications.
func (b *Bot) applyMenu(ctx context.Context, a actor) ([]discord.LayoutComponent, error) {
	if a.Member != nil {
		return nil, fail("أنت في كلان أصلاً. اطلع منه أول بـ `/clan leave` لو تبي تقدم على غيره.")
	}
	board, err := b.Store.ClanLeaderboard(ctx, a.GuildID, b.Store.SinceDay(store.PeriodWeek))
	if err != nil {
		return nil, err
	}
	var options []discord.StringSelectMenuOption
	for _, s := range board {
		if !s.Clan.Recruiting || (s.Clan.MaxMembers > 0 && s.Members >= s.Clan.MaxMembers) || len(options) >= 25 {
			continue
		}
		capacity := strconv.Itoa(s.Members)
		if s.Clan.MaxMembers > 0 {
			capacity += "/" + strconv.Itoa(s.Clan.MaxMembers)
		}
		options = append(options, discord.NewStringSelectMenuOption(truncate(s.Clan.Display(), 100), idStr(s.Clan.ID)).
			WithDescription(truncate(fmt.Sprintf("👥 %s • ⭐ %s نقطة هالأسبوع", capacity, num(s.Stats.Points)), 100)).
			WithEmoji(emoji("🛡️")))
	}
	parts := []discord.ContainerSubComponent{text("## 📝 التقديم على كلان")}
	pending, err := b.Store.UserPendingApplications(ctx, a.GuildID, a.ID)
	if err != nil {
		return nil, err
	}
	for _, p := range pending {
		c, err := b.Store.Clan(ctx, p.ClanID)
		if err != nil {
			continue
		}
		parts = append(parts, discord.NewSection(text(fmt.Sprintf("⏳ طلبك على **%s** معلّق من %s", c.Display(), ts(p.CreatedAt, "R")))).
			WithAccessory(discord.NewSecondaryButton("سحب الطلب", "/ap/cancel/"+idStr(p.ID))))
	}
	if len(options) == 0 {
		parts = append(parts, text("ما فيه كلانات فاتحة التقديم حالياً. ارجع بعدين!"))
	} else {
		parts = append(parts,
			text("اختر الكلان اللي تبي تنضم له، وبيطلع لك نموذج التقديم."),
			discord.NewActionRow(discord.NewStringSelectMenu("/ap/pick", "اختر الكلان…", options...)),
		)
	}
	return []discord.LayoutComponent{discord.NewContainer(parts...).WithAccentColor(colorPrimary)}, nil
}

func (b *Bot) cmdClanApply(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	if v := data.String("clan"); v != "" {
		c, err := b.resolveClan(e.Ctx, a.GuildID, v)
		if err != nil {
			return err
		}
		if err := b.applyCheck(e.Ctx, a, c); err != nil {
			return err
		}
		return e.Modal(applyModal(c))
	}
	comps, err := b.applyMenu(e.Ctx, a)
	if err != nil {
		return err
	}
	return e.CreateMessage(ephemeral(comps...))
}

func (b *Bot) btnApplyMenu(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	comps, err := b.applyMenu(e.Ctx, a)
	if err != nil {
		return err
	}
	return e.CreateMessage(ephemeral(comps...))
}

func (b *Bot) btnApplyStart(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	c, err := b.clanFromVar(e.Ctx, a.GuildID, e.Vars["clan"])
	if err != nil {
		return err
	}
	if err := b.applyCheck(e.Ctx, a, c); err != nil {
		return err
	}
	return e.Modal(applyModal(c))
}

func (b *Bot) selApplyPick(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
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
	if err := b.applyCheck(e.Ctx, a, c); err != nil {
		return err
	}
	return e.Modal(applyModal(c))
}

func (b *Bot) modalApplyForm(e *handler.ModalEvent) error {
	a, err := b.actor(e.Ctx, e)
	if err != nil {
		return err
	}
	c, err := b.clanFromVar(e.Ctx, a.GuildID, e.Vars["clan"])
	if err != nil {
		return err
	}
	if err := b.applyCheck(e.Ctx, a, c); err != nil {
		return err
	}
	var answers []store.Answer
	for i, q := range c.EffectiveQuestions() {
		if i >= store.MaxQuestions {
			break
		}
		answers = append(answers, store.Answer{Question: q, Answer: strings.TrimSpace(e.Data.Text("q" + strconv.Itoa(i)))})
	}
	app, err := b.Store.CreateApplication(e.Ctx, store.Application{GuildID: a.GuildID, ClanID: c.ID, UserID: a.ID, Answers: answers})
	if err != nil {
		return err
	}

	channelID := c.AppsChannelID
	if channelID == 0 {
		channelID = a.Settings.AppsChannelID
	}
	posted := false
	if channelID != 0 {
		card, err := b.appCard(e.Ctx, app, c)
		if err != nil {
			return err
		}
		m, err := b.Client.Rest.CreateMessage(channelID, msg(card...), rest.WithCtx(e.Ctx))
		if err != nil {
			b.Log.Warn("posting application failed", slog.String("channel", channelID.String()), slog.Any("err", err))
		} else {
			posted = true
			if err := b.Store.SetApplicationMessage(e.Ctx, app.ID, channelID, m.ID); err != nil {
				b.Log.Warn("saving application message failed", slog.Any("err", err))
			}
		}
	}
	if !posted && c.LeaderID != 0 {
		b.dm(c.LeaderID, msg(box(colorPrimary, "📨 طلب انضمام جديد على "+c.Display(),
			mention(a.ID)+" قدّم على الكلان. راجع الطلبات من `/clan panel` ← **التقديمات**.")))
	}
	return e.CreateMessage(ephemeral(discord.NewContainer(
		text("### ✅ وصل طلبك!"),
		text(fmt.Sprintf("تم إرسال طلبك على **%s**. بيوصلك رد بالخاص أول ما تتم مراجعته.", c.Display())),
		discord.NewActionRow(discord.NewSecondaryButton("سحب الطلب", "/ap/cancel/"+idStr(app.ID)).WithEmoji(emoji("↩️"))),
	).WithAccentColor(colorSuccess)))
}

// appCard renders an application review card. Pending applications get accept / reject buttons.
func (b *Bot) appCard(ctx context.Context, app store.Application, c store.Clan) ([]discord.LayoutComponent, error) {
	user, avatar, joined := b.userInfo(ctx, app.GuildID, app.UserID)
	week, err := b.Store.UserStats(ctx, app.GuildID, app.UserID, b.Store.SinceDay(store.PeriodWeek))
	if err != nil {
		return nil, err
	}
	pos, err := b.Store.UserRankInGuild(ctx, app.GuildID, app.UserID, b.Store.SinceDay(store.PeriodWeek))
	if err != nil {
		return nil, err
	}

	head := fmt.Sprintf("## 📨 طلب انضمام — %s\n👤 %s", c.Display(), mention(app.UserID))
	if user != "" {
		head += " (`" + user + "`)"
	}
	head += "\n🗓️ **الحساب:** " + ts(app.UserID.Time(), "R")
	if !joined.IsZero() {
		head += " • **بالسيرفر:** " + ts(joined, "R")
	}
	parts := []discord.ContainerSubComponent{
		header(head, avatar),
		sep(),
		text(fmt.Sprintf("### 📊 تفاعله (آخر 7 أيام)\n⭐ **%s** نقطة • 💬 %s رسالة • 🎙️ %s\n🏅 ترتيبه بالسيرفر: #%d",
			num(week.Points), num(week.Messages), minutes(week.Voice), pos)),
		sep(),
	}
	var qa []string
	for _, ans := range app.Answers {
		qa = append(qa, "**"+ans.Question+"**\n"+quote(truncate(ans.Answer, 450)))
	}
	parts = append(parts, text("### 📝 الإجابات\n"+strings.Join(qa, "\n\n")), sep())

	color := colorPrimary
	switch app.Status {
	case store.StatusPending:
		parts = append(parts,
			footer(fmt.Sprintf("طلب #%d • %s", app.ID, ts(app.CreatedAt, "R"))),
			discord.NewActionRow(
				discord.NewSuccessButton("قبول", "/ap/acc/"+idStr(app.ID)).WithEmoji(emoji("✅")),
				discord.NewDangerButton("رفض", "/ap/rej/"+idStr(app.ID)).WithEmoji(emoji("✖️")),
			))
	case store.StatusAccepted:
		color = colorSuccess
		parts = append(parts, text(fmt.Sprintf("✅ **تم القبول** بواسطة %s • %s", mention(app.ReviewerID), ts(app.ReviewedAt, "R"))))
	case store.StatusRejected:
		color = colorDanger
		line := fmt.Sprintf("❌ **تم الرفض** بواسطة %s • %s", mention(app.ReviewerID), ts(app.ReviewedAt, "R"))
		if app.Reason != "" {
			line += "\n📝 **السبب:** " + truncate(app.Reason, 300)
		}
		parts = append(parts, text(line))
	default:
		color = colorMuted
		line := "↩️ **الطلب ملغي**"
		if app.Reason != "" {
			line += " — " + app.Reason
		}
		parts = append(parts, text(line))
	}
	return []discord.LayoutComponent{discord.NewContainer(parts...).WithAccentColor(color)}, nil
}

// userInfo returns the username, avatar URL and guild join date of a user (best effort).
func (b *Bot) userInfo(ctx context.Context, guildID, userID snowflake.ID) (string, string, time.Time) {
	if m, ok := b.Client.Caches.Member(guildID, userID); ok {
		var joined time.Time
		if m.JoinedAt != nil {
			joined = *m.JoinedAt
		}
		return m.User.Username, m.User.EffectiveAvatarURL(), joined
	}
	m, err := b.Client.Rest.GetMember(guildID, userID, rest.WithCtx(ctx))
	if err == nil {
		var joined time.Time
		if m.JoinedAt != nil {
			joined = *m.JoinedAt
		}
		return m.User.Username, m.User.EffectiveAvatarURL(), joined
	}
	if u, err := b.Client.Rest.GetUser(userID, rest.WithCtx(ctx)); err == nil {
		return u.Username, u.EffectiveAvatarURL(), time.Time{}
	}
	return "", "", time.Time{}
}

// refreshAppMessage re-renders the public review message of an application (unless it is the
// message the interaction came from, which is updated through the interaction response).
func (b *Bot) refreshAppMessage(app store.Application, c store.Clan, except snowflake.ID) {
	if app.ChannelID == 0 || app.MessageID == 0 || app.MessageID == except {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		card, err := b.appCard(ctx, app, c)
		if err != nil {
			return
		}
		if _, err := b.Client.Rest.UpdateMessage(app.ChannelID, app.MessageID, upd(card...), rest.WithCtx(ctx)); err != nil {
			b.Log.Debug("refresh application message failed", slog.Any("err", err))
		}
	}()
}

func (b *Bot) loadApp(ctx context.Context, guildID snowflake.ID, v string) (store.Application, store.Clan, error) {
	app, err := b.Store.Application(ctx, parseID(v))
	if err != nil || app.GuildID != guildID {
		return app, store.Clan{}, fail("الطلب هذا ما عاد موجود.")
	}
	c, err := b.Store.Clan(ctx, app.ClanID)
	if err != nil {
		return app, c, fail("الكلان هذا ما عاد موجود.")
	}
	return app, c, nil
}

func (b *Bot) btnAppAccept(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	gid := *e.GuildID()
	app, c, err := b.loadApp(e.Ctx, gid, e.Vars["app"])
	if err != nil {
		return err
	}
	a, err := b.requirePerm(e.Ctx, e, c.ID, store.PermApplications)
	if err != nil {
		return err
	}
	app, m, err := b.Store.AcceptApplication(e.Ctx, app.ID, a.ID)
	switch {
	case errors.Is(err, store.ErrAlreadyHandled):
		card, cerr := b.appCard(e.Ctx, app, c)
		if cerr != nil {
			return cerr
		}
		return e.UpdateMessage(upd(card...))
	case errors.Is(err, store.ErrAlreadyInClan):
		app, _ = b.Store.RejectApplication(e.Ctx, app.ID, a.ID, "المتقدم انضم لكلان ثاني", store.StatusCancelled)
		card, cerr := b.appCard(e.Ctx, app, c)
		if cerr != nil {
			return cerr
		}
		if err := e.UpdateMessage(upd(card...)); err != nil {
			return err
		}
		b.refreshAppMessage(app, c, e.Message.ID)
		return nil
	case errors.Is(err, store.ErrClanFull):
		return fail("الكلان ممتلئ. زِد الحد أو اطرد عضو قبل القبول.")
	case err != nil:
		return err
	}
	card, err := b.appCard(e.Ctx, app, c)
	if err != nil {
		return err
	}
	if err := e.UpdateMessage(upd(card...)); err != nil {
		return err
	}
	b.refreshAppMessage(app, c, e.Message.ID)
	b.warnAfter(e, b.grantClanRoles(e.Ctx, c, m.Rank, app.UserID))
	b.audit(e.Ctx, c, a.ID, app.UserID, actAppAccept, fmt.Sprintf("طلب #%d", app.ID))
	b.dm(app.UserID, msg(box(colorSuccess, "🎉 انقبلت في "+c.Display(),
		fmt.Sprintf("تم قبول طلبك وصرت عضو برتبة %s. حياك!\nتفاعلك من الحين ينحسب للكلان — شوف `/profile` و `/clan info`.", m.Rank.Label()))))
	return nil
}

func (b *Bot) btnAppReject(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	gid := *e.GuildID()
	app, c, err := b.loadApp(e.Ctx, gid, e.Vars["app"])
	if err != nil {
		return err
	}
	if _, err := b.requirePerm(e.Ctx, e, c.ID, store.PermApplications); err != nil {
		return err
	}
	if app.Status != store.StatusPending {
		card, err := b.appCard(e.Ctx, app, c)
		if err != nil {
			return err
		}
		return e.UpdateMessage(upd(card...))
	}
	return e.Modal(discord.ModalCreate{
		CustomID: "/apr/" + idStr(app.ID),
		Title:    "رفض الطلب",
		Components: []discord.LayoutComponent{
			discord.NewLabel("سبب الرفض", discord.NewParagraphTextInput("reason").WithRequired(false).WithMaxLength(300).
				WithPlaceholder("اختياري — بيوصل للمتقدم بالخاص")),
		},
	})
}

func (b *Bot) modalAppReject(e *handler.ModalEvent) error {
	gid := *e.GuildID()
	app, c, err := b.loadApp(e.Ctx, gid, e.Vars["app"])
	if err != nil {
		return err
	}
	a, err := b.requirePerm(e.Ctx, e, c.ID, store.PermApplications)
	if err != nil {
		return err
	}
	reason := strings.TrimSpace(e.Data.Text("reason"))
	app, err = b.Store.RejectApplication(e.Ctx, app.ID, a.ID, reason, store.StatusRejected)
	if err != nil && !errors.Is(err, store.ErrAlreadyHandled) {
		return err
	}
	handled := errors.Is(err, store.ErrAlreadyHandled)
	card, err := b.appCard(e.Ctx, app, c)
	if err != nil {
		return err
	}
	if err := e.UpdateMessage(upd(card...)); err != nil {
		return err
	}
	if handled {
		return nil
	}
	var except snowflake.ID
	if e.Message != nil {
		except = e.Message.ID
	}
	b.refreshAppMessage(app, c, except)
	details := fmt.Sprintf("طلب #%d", app.ID)
	if reason != "" {
		details += "\n📝 **السبب:** " + truncate(reason, 300)
	}
	b.audit(e.Ctx, c, a.ID, app.UserID, actAppReject, details)
	body := "للأسف ما تم قبول طلبك هالمرة."
	if reason != "" {
		body += "\n📝 **السبب:** " + truncate(reason, 300)
	}
	b.dm(app.UserID, msg(box(colorDanger, "📨 رد على طلبك في "+c.Display(), body)))
	return nil
}

func (b *Bot) btnAppCancel(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	gid := *e.GuildID()
	app, c, err := b.loadApp(e.Ctx, gid, e.Vars["app"])
	if err != nil {
		return err
	}
	if app.UserID != e.User().ID {
		return fail("هذا مو طلبك.")
	}
	app, err = b.Store.RejectApplication(e.Ctx, app.ID, e.User().ID, "سحبه المتقدم", store.StatusCancelled)
	if errors.Is(err, store.ErrAlreadyHandled) {
		return e.UpdateMessage(upd(box(colorMuted, "الطلب تم التعامل معه من قبل", "")))
	}
	if err != nil {
		return err
	}
	b.refreshAppMessage(app, c, e.Message.ID)
	return e.UpdateMessage(upd(box(colorMuted, "↩️ تم سحب الطلب", "سحبت طلبك على **"+c.Display()+"**.")))
}

// selAppShow opens a pending application from the clan panel.
func (b *Bot) selAppShow(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	sel, ok := data.(discord.StringSelectMenuInteractionData)
	if !ok || len(sel.Values) == 0 {
		return nil
	}
	app, c, err := b.loadApp(e.Ctx, *e.GuildID(), sel.Values[0])
	if err != nil {
		return err
	}
	if _, err := b.requirePerm(e.Ctx, e, c.ID, store.PermApplications); err != nil {
		return err
	}
	card, err := b.appCard(e.Ctx, app, c)
	if err != nil {
		return err
	}
	return e.CreateMessage(ephemeral(card...))
}
