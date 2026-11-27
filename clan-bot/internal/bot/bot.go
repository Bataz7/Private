// Package bot is the Discord layer: slash commands, Components V2 panels and gateway listeners.
package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"clanbot/internal/store"
	"clanbot/internal/tracker"
)

// Bot holds the dependencies of every handler.
type Bot struct {
	Client  *bot.Client
	Store   *store.Store
	Tracker *tracker.Tracker
	Log     *slog.Logger
}

// New creates the bot. Client is set later (after disgo.New) because the router is needed to build it.
func New(s *store.Store, t *tracker.Tracker, log *slog.Logger) *Bot {
	b := &Bot{Store: s, Tracker: t, Log: log}
	t.OnFlush = b.autoPromote
	return b
}

// Router builds the interaction router.
func (b *Bot) Router() *handler.Mux {
	r := handler.New()
	r.Use(b.recoverer, b.guard)
	r.Error(b.onError)
	r.DefaultContext(func() context.Context { return context.Background() })

	// slash commands
	r.Route("/clan", func(r handler.Router) {
		r.SlashCommand("/info", b.cmdClanInfo)
		r.SlashCommand("/list", b.cmdClanList)
		r.SlashCommand("/members", b.cmdClanMembers)
		r.SlashCommand("/apply", b.cmdClanApply)
		r.SlashCommand("/leave", b.cmdClanLeave)
		r.SlashCommand("/add", b.cmdClanAdd)
		r.SlashCommand("/kick", b.cmdClanKick)
		r.SlashCommand("/promote", b.cmdClanPromote)
		r.SlashCommand("/demote", b.cmdClanDemote)
		r.SlashCommand("/setrank", b.cmdClanSetRank)
		r.SlashCommand("/transfer", b.cmdClanTransfer)
		r.SlashCommand("/inactive", b.cmdClanInactive)
		r.SlashCommand("/panel", b.cmdClanPanel)
		r.SlashCommand("/history", b.cmdClanHistory)
	})
	r.Autocomplete("/clan", b.autocomplete)
	r.Route("/manage", func(r handler.Router) {
		r.SlashCommand("/setup", b.cmdManageSetup)
		r.SlashCommand("/create", b.cmdManageCreate)
		r.SlashCommand("/delete", b.cmdManageDelete)
		r.SlashCommand("/setleader", b.cmdManageSetLeader)
		r.SlashCommand("/forceadd", b.cmdManageForceAdd)
		r.SlashCommand("/forceremove", b.cmdManageForceRemove)
		r.SlashCommand("/points", b.cmdManagePoints)
		r.SlashCommand("/clanpoints", b.cmdManageClanPoints)
		r.SlashCommand("/leaderboard", b.cmdManageLeaderboard)
		r.SlashCommand("/applypanel", b.cmdManageApplyPanel)
	})
	r.Autocomplete("/manage", b.autocomplete)
	r.SlashCommand("/leaderboard", b.cmdLeaderboard)
	r.Autocomplete("/leaderboard", b.autocomplete)
	r.SlashCommand("/profile", b.cmdProfile)
	r.SlashCommand("/help", b.cmdHelp)

	// clan cards
	r.ButtonComponent("/ci/{clan}", b.btnClanInfo)
	r.ButtonComponent("/mb/{clan}/{page}", b.btnMembers)
	r.SelectMenuComponent("/cl/pick", b.selClanList)

	// applications
	r.ButtonComponent("/ap/start/{clan}", b.btnApplyStart)
	r.ButtonComponent("/ap/menu", b.btnApplyMenu)
	r.SelectMenuComponent("/ap/pick", b.selApplyPick)
	r.ButtonComponent("/ap/acc/{app}", b.btnAppAccept)
	r.ButtonComponent("/ap/rej/{app}", b.btnAppReject)
	r.ButtonComponent("/ap/cancel/{app}", b.btnAppCancel)
	r.SelectMenuComponent("/ap/show", b.selAppShow)
	r.Modal("/apf/{clan}", b.modalApplyForm)
	r.Modal("/apr/{app}", b.modalAppReject)

	// invites & leave
	r.ButtonComponent("/iv/yes/{inv}", b.btnInviteAccept)
	r.ButtonComponent("/iv/no/{inv}", b.btnInviteDecline)
	r.ButtonComponent("/lv/yes", b.btnLeaveConfirm)
	r.ButtonComponent("/lv/no", b.btnCancel)

	// clan control panel
	r.ButtonComponent("/cp/home/{clan}", b.btnPanelHome)
	r.ButtonComponent("/cp/apps/{clan}", b.btnPanelApps)
	r.ButtonComponent("/cp/recruit/{clan}", b.btnPanelRecruit)
	r.ButtonComponent("/cp/profile/{clan}", b.btnPanelProfile)
	r.ButtonComponent("/cp/images/{clan}", b.btnPanelImages)
	r.ButtonComponent("/cp/questions/{clan}", b.btnPanelQuestions)
	r.ButtonComponent("/cp/limit/{clan}", b.btnPanelLimit)
	r.ButtonComponent("/cp/mkrole/{clan}", b.btnPanelMakeRole)
	r.SelectMenuComponent("/cp/appch/{clan}", b.selPanelAppsChannel)
	r.SelectMenuComponent("/cp/role/{clan}", b.selPanelClanRole)
	r.Modal("/cpm/profile/{clan}", b.modalPanelProfile)
	r.Modal("/cpm/images/{clan}", b.modalPanelImages)
	r.Modal("/cpm/questions/{clan}", b.modalPanelQuestions)
	r.Modal("/cpm/limit/{clan}", b.modalPanelLimit)

	// ranks
	r.ButtonComponent("/rk/view/{clan}", b.btnRanksView)
	r.ButtonComponent("/rk/new/{clan}", b.btnRankNew)
	r.SelectMenuComponent("/rk/pick/{clan}", b.selRankPick)
	r.SelectMenuComponent("/rk/perms/{rank}", b.selRankPerms)
	r.SelectMenuComponent("/rk/role/{rank}", b.selRankRole)
	r.ButtonComponent("/rk/edit/{rank}", b.btnRankEdit)
	r.ButtonComponent("/rk/mkrole/{rank}", b.btnRankMakeRole)
	r.ButtonComponent("/rk/del/{rank}", b.btnRankDelete)
	r.ButtonComponent("/rk/delok/{rank}", b.btnRankDeleteConfirm)
	r.Modal("/rkm/new/{clan}", b.modalRankNew)
	r.Modal("/rkm/edit/{rank}", b.modalRankEdit)

	// leaderboards
	r.SelectMenuComponent("/lb/{kind}/{clan}", b.selLeaderboardPeriod)
	r.ButtonComponent("/lbk/{kind}/{period}/{clan}", b.btnLeaderboardKind)

	// server setup
	r.SelectMenuComponent("/st/mgr", b.selSetupManager)
	r.SelectMenuComponent("/st/log", b.selSetupLog)
	r.SelectMenuComponent("/st/apps", b.selSetupApps)
	r.SelectMenuComponent("/st/ignore", b.selSetupIgnore)
	r.ButtonComponent("/st/points", b.btnSetupPoints)
	r.ButtonComponent("/st/limits", b.btnSetupLimits)
	r.ButtonComponent("/st/direct", b.btnSetupDirect)
	r.Modal("/stm/points", b.modalSetupPoints)
	r.Modal("/stm/limits", b.modalSetupLimits)
	r.ButtonComponent("/md/ok/{clan}/{roles}", b.btnManageDeleteConfirm)

	r.NotFound(func(e *handler.InteractionEvent) error {
		if e.Type() == discord.InteractionTypeAutocomplete {
			return nil
		}
		return fail("هذا الزر قديم أو غير معروف. جرّب الأمر من جديد.")
	})
	return r
}

// ---------------------------------------------------------------------------
// errors & middleware

type userError struct{ text string }

func (e userError) Error() string { return e.text }

// fail returns an error that is shown to the user as is.
func fail(format string, a ...any) error {
	if len(a) == 0 {
		return userError{format}
	}
	return userError{fmt.Sprintf(format, a...)}
}

// friendly maps store errors to user-facing errors.
func friendly(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrNotFound):
		return fail("ما لقيت اللي تدور عليه.")
	case errors.Is(err, store.ErrAlreadyInClan):
		return fail("هذا العضو موجود في كلان ثاني.")
	case errors.Is(err, store.ErrClanFull):
		return fail("الكلان وصل الحد الأقصى للأعضاء.")
	case errors.Is(err, store.ErrNameTaken):
		return fail("الاسم أو التاق مستخدم لكلان ثاني.")
	case errors.Is(err, store.ErrAlreadyHandled):
		return fail("هذا الطلب تم التعامل معه من قبل.")
	case errors.Is(err, store.ErrPendingExists):
		return fail("عندك طلب معلّق لهذا الكلان، انتظر الرد.")
	case errors.Is(err, store.ErrLastRank):
		return fail("لازم يبقى رتبة وحدة على الأقل غير القائد.")
	case errors.Is(err, store.ErrLeaderRank):
		return fail("رتبة القائد ما تتغير بهالطريقة. استخدم `/clan transfer`.")
	case errors.Is(err, store.ErrRankLevelTaken):
		return fail("فيه رتبة ثانية بنفس المستوى. كل رتبة لازم مستواها مختلف.")
	case errors.Is(err, store.ErrTooManyRanks):
		return fail("وصلت الحد الأقصى للرتب (%d).", store.MaxRanks)
	case errors.Is(err, store.ErrInvalidArgument):
		return fail("فيه قيمة غير صحيحة، راجع المدخلات.")
	}
	return err
}

type respondedKey struct{}

func responded(ctx context.Context) bool {
	v, _ := ctx.Value(respondedKey{}).(*atomic.Bool)
	return v != nil && v.Load()
}

// guard rejects interactions outside guilds and tracks whether the interaction was answered.
func (b *Bot) guard(next handler.Handler) handler.Handler {
	return func(e *handler.InteractionEvent) error {
		flag := &atomic.Bool{}
		orig := e.Respond
		e.Respond = func(t discord.InteractionResponseType, d discord.InteractionResponseData, opts ...rest.RequestOpt) error {
			err := orig(t, d, opts...)
			if err == nil {
				flag.Store(true)
			}
			return err
		}
		e.Ctx = context.WithValue(e.Ctx, respondedKey{}, flag)
		if e.GuildID() == nil {
			if e.Type() == discord.InteractionTypeAutocomplete {
				return nil
			}
			return fail("هذا البوت يشتغل داخل السيرفرات فقط.")
		}
		return next(e)
	}
}

func (b *Bot) recoverer(next handler.Handler) handler.Handler {
	return func(e *handler.InteractionEvent) (err error) {
		defer func() {
			if r := recover(); r != nil {
				b.Log.Error("panic in interaction", slog.Any("panic", r), slog.String("stack", string(debug.Stack())))
				err = errors.New("internal panic")
			}
		}()
		return next(e)
	}
}

func (b *Bot) onError(e *handler.InteractionEvent, err error) {
	if e.Type() == discord.InteractionTypeAutocomplete {
		b.Log.Warn("autocomplete error", slog.Any("err", err))
		return
	}
	err = friendly(err)
	var ue userError
	if !errors.As(err, &ue) {
		b.Log.Error("interaction failed", slog.Any("err", err), slog.String("user", e.User().ID.String()))
		ue = userError{"صار خطأ غير متوقع، حاول مرة ثانية. لو تكرر بلّغ الإدارة."}
	}
	m := ephemeral(errorBox(ue.text))
	if responded(e.Ctx) {
		if _, ferr := e.CreateFollowupMessage(m); ferr != nil {
			b.Log.Debug("error followup failed", slog.Any("err", ferr))
		}
		return
	}
	if rerr := e.CreateMessage(m); rerr != nil {
		b.Log.Debug("error response failed", slog.Any("err", rerr))
	}
}

// ---------------------------------------------------------------------------
// shared helpers

// ictx is implemented by every typed interaction event.
type ictx interface {
	GuildID() *snowflake.ID
	User() discord.User
	Member() *discord.ResolvedMember
}

type restOpt = rest.RequestOpt

// followup sends an ephemeral follow-up (used for warnings after the main response).
type followuper interface {
	CreateFollowupMessage(discord.MessageCreate, ...rest.RequestOpt) (*discord.Message, error)
}

func (b *Bot) warnAfter(e followuper, err error) {
	if err == nil {
		return
	}
	var ue userError
	if !errors.As(err, &ue) {
		ue = userError{err.Error()}
	}
	if _, ferr := e.CreateFollowupMessage(ephemeral(warnBox("تنبيه", ue.text))); ferr != nil {
		b.Log.Debug("warning followup failed", slog.Any("err", ferr))
	}
}

// dm sends a direct message in the background; failures (closed DMs) are ignored.
func (b *Bot) dm(userID snowflake.ID, m discord.MessageCreate) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		ch, err := b.Client.Rest.CreateDMChannel(userID, rest.WithCtx(ctx))
		if err != nil {
			return
		}
		if _, err := b.Client.Rest.CreateMessage(ch.ID(), m, rest.WithCtx(ctx)); err != nil {
			b.Log.Debug("dm failed", slog.String("user", userID.String()), slog.Any("err", err))
		}
	}()
}

// resolveClan finds a clan from an option value: the autocomplete value is the clan id, but users
// may also type a name or tag.
func (b *Bot) resolveClan(ctx context.Context, guildID snowflake.ID, value string) (store.Clan, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return store.Clan{}, fail("حدد الكلان.")
	}
	if id := parseID(value); id > 0 {
		if c, err := b.Store.Clan(ctx, id); err == nil && c.GuildID == guildID {
			return c, nil
		}
	}
	c, err := b.Store.ClanByName(ctx, guildID, value)
	if errors.Is(err, store.ErrNotFound) {
		return c, fail("ما لقيت كلان باسم **%s**.", truncate(value, 50))
	}
	return c, err
}

// clanFromVar loads the clan referenced by a custom id variable and checks the guild.
func (b *Bot) clanFromVar(ctx context.Context, guildID snowflake.ID, v string) (store.Clan, error) {
	c, err := b.Store.Clan(ctx, parseID(v))
	if err != nil || c.GuildID != guildID {
		return c, fail("الكلان هذا ما عاد موجود.")
	}
	return c, nil
}

func isRestCode(err error, code rest.JSONErrorCode) bool {
	var re *rest.Error
	return errors.As(err, &re) && re.Code == code
}

func isPermissionError(err error) bool {
	return isRestCode(err, rest.JSONErrorCodeLackPermissionsToPerformAction) || isRestCode(err, rest.JSONErrorCodeMissingAccess)
}

// Listeners returns the gateway listeners (activity tracking, cleanup).
func (b *Bot) Listeners() []bot.EventListener {
	return []bot.EventListener{
		bot.NewListenerFunc(b.onMessage),
		bot.NewListenerFunc(b.onMemberLeave),
		bot.NewListenerFunc(b.onRoleDelete),
		bot.NewListenerFunc(func(e *events.Ready) {
			b.Log.Info("connected to discord", slog.String("user", e.User.Username), slog.Int("guilds", len(e.Guilds)))
		}),
	}
}
