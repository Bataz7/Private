package bot

import (
	"context"
	"errors"
	"slices"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"clanbot/internal/store"
)

// managerLevel outranks every clan rank.
const managerLevel = 1000

// actor is the user performing an action, with their server and clan powers.
type actor struct {
	ID       snowflake.ID
	GuildID  snowflake.ID
	Manager  bool
	Member   *store.MemberWithRank
	Settings store.Settings
}

func (b *Bot) actor(ctx context.Context, i ictx) (actor, error) {
	gid := *i.GuildID()
	a := actor{ID: i.User().ID, GuildID: gid}
	st, err := b.Store.Settings(ctx, gid)
	if err != nil {
		return a, err
	}
	a.Settings = st
	if m := i.Member(); m != nil {
		a.Manager = m.Permissions.Has(discord.PermissionAdministrator) ||
			m.Permissions.Has(discord.PermissionManageGuild) ||
			(st.ManagerRoleID != 0 && slices.Contains(m.RoleIDs, st.ManagerRoleID))
	}
	mem, err := b.Store.Member(ctx, gid, a.ID)
	if err == nil {
		a.Member = &mem
	} else if !errors.Is(err, store.ErrNotFound) {
		return a, err
	}
	return a, nil
}

func (a actor) clanID() int64 {
	if a.Member == nil {
		return 0
	}
	return a.Member.ClanID
}

// level is the seniority of the actor inside a clan.
func (a actor) level(clanID int64) int {
	if a.Manager {
		return managerLevel
	}
	if a.Member != nil && a.Member.ClanID == clanID {
		return a.Member.Rank.Level
	}
	return 0
}

// can reports whether the actor has a permission in a clan.
func (a actor) can(clanID int64, p store.Perm) bool {
	if a.Manager {
		return true
	}
	return a.Member != nil && a.Member.ClanID == clanID && a.Member.Rank.EffectivePerms().Has(p)
}

// above reports whether the actor outranks a member.
func (a actor) above(t store.MemberWithRank) bool {
	return a.level(t.ClanID) > t.Rank.Level
}

func (a actor) isLeaderOf(c store.Clan) bool {
	return c.LeaderID == a.ID
}

// requireManager fails unless the actor is a server manager.
func (a actor) requireManager() error {
	if !a.Manager {
		return fail("هذا الأمر لمسؤولي السيرفر فقط (صلاحية Manage Server أو رتبة المسؤولين).")
	}
	return nil
}

// ownClan returns the actor's clan or a friendly error.
func (b *Bot) ownClan(ctx context.Context, a actor) (store.Clan, error) {
	if a.Member == nil {
		return store.Clan{}, fail("أنت مو في أي كلان.")
	}
	return b.Store.Clan(ctx, a.Member.ClanID)
}

// manageTarget resolves the clan an actor wants to manage: managers may pass any clan; everyone else
// manages their own clan and must hold perm there.
func (b *Bot) manageTarget(ctx context.Context, a actor, optValue string, perm store.Perm) (store.Clan, error) {
	var c store.Clan
	var err error
	if optValue != "" {
		c, err = b.resolveClan(ctx, a.GuildID, optValue)
		if err != nil {
			return c, err
		}
	} else {
		c, err = b.ownClan(ctx, a)
		if err != nil {
			return c, fail("أنت مو في كلان. المسؤولين يقدرون يحددون الكلان من خيار `clan`.")
		}
	}
	if !a.can(c.ID, perm) {
		return c, fail("ما عندك صلاحية لهذا الإجراء في كلان **%s**.", c.Name)
	}
	return c, nil
}

// requirePerm checks a permission for a component interaction on a clan.
func (b *Bot) requirePerm(ctx context.Context, i ictx, clanID int64, perm store.Perm) (actor, error) {
	a, err := b.actor(ctx, i)
	if err != nil {
		return a, err
	}
	if !a.can(clanID, perm) {
		return a, fail("ما عندك صلاحية لهذا الإجراء.")
	}
	return a, nil
}
