package bot

import (
	"context"
	"log/slog"
	"slices"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"clanbot/internal/store"
)

// dangerousPerms may never be handed out through clan roles.
const dangerousPerms = discord.PermissionAdministrator | discord.PermissionManageGuild | discord.PermissionManageRoles |
	discord.PermissionManageChannels | discord.PermissionKickMembers | discord.PermissionBanMembers |
	discord.PermissionManageMessages | discord.PermissionMentionEveryone | discord.PermissionManageWebhooks |
	discord.PermissionModerateMembers | discord.PermissionManageNicknames | discord.PermissionManageGuildExpressions |
	discord.PermissionViewAuditLog | discord.PermissionMoveMembers | discord.PermissionMuteMembers | discord.PermissionDeafenMembers

var errRoleSync = fail("ما قدرت أعدّل رتب الديسكورد للعضو. تأكد إن رتبة البوت أعلى من رتب الكلان وعنده صلاحية **Manage Roles**.")

func memberRoles(c store.Clan, r store.Rank) []snowflake.ID {
	return []snowflake.ID{c.RoleID, r.RoleID}
}

// syncRoles removes then adds roles; zero ids are ignored, as are roles in both lists.
func (b *Bot) syncRoles(ctx context.Context, guildID, userID snowflake.ID, add, remove []snowflake.ID) error {
	var failed bool
	for _, id := range remove {
		if id == 0 || slices.Contains(add, id) {
			continue
		}
		if err := b.Client.Rest.RemoveMemberRole(guildID, userID, id, rest.WithCtx(ctx)); err != nil && !b.ignorableRoleErr(err) {
			b.Log.Warn("remove role failed", slog.String("user", userID.String()), slog.String("role", id.String()), slog.Any("err", err))
			failed = true
		}
	}
	for _, id := range add {
		if id == 0 {
			continue
		}
		if err := b.Client.Rest.AddMemberRole(guildID, userID, id, rest.WithCtx(ctx)); err != nil && !b.ignorableRoleErr(err) {
			b.Log.Warn("add role failed", slog.String("user", userID.String()), slog.String("role", id.String()), slog.Any("err", err))
			failed = true
		}
	}
	if failed {
		return errRoleSync
	}
	return nil
}

func (b *Bot) ignorableRoleErr(err error) bool {
	return isRestCode(err, rest.JSONErrorCodeUnknownMember) || isRestCode(err, rest.JSONErrorCodeUnknownRole) || isRestCode(err, rest.JSONErrorCodeUnknownUser)
}

func (b *Bot) grantClanRoles(ctx context.Context, c store.Clan, r store.Rank, userID snowflake.ID) error {
	return b.syncRoles(ctx, c.GuildID, userID, memberRoles(c, r), nil)
}

func (b *Bot) revokeClanRoles(ctx context.Context, c store.Clan, r store.Rank, userID snowflake.ID) error {
	return b.syncRoles(ctx, c.GuildID, userID, nil, memberRoles(c, r))
}

func (b *Bot) swapRankRoles(ctx context.Context, guildID, userID snowflake.ID, old, new store.Rank) error {
	if old.RoleID == new.RoleID {
		return nil
	}
	return b.syncRoles(ctx, guildID, userID, []snowflake.ID{new.RoleID}, []snowflake.ID{old.RoleID})
}

// botTopPosition returns the position of the bot's highest role (-1 if unknown).
func (b *Bot) botTopPosition(guildID snowflake.ID) int {
	self, ok := b.Client.Caches.SelfMember(guildID)
	if !ok {
		return -1
	}
	top := 0
	for _, id := range self.RoleIDs {
		if r, ok := b.Client.Caches.Role(guildID, id); ok && r.Position > top {
			top = r.Position
		}
	}
	return top
}

// checkLinkableRole validates a Discord role before linking it to a clan or rank.
func (b *Bot) checkLinkableRole(guildID snowflake.ID, role discord.Role) error {
	if role.ID == guildID {
		return fail("ما ينفع تربط رتبة @everyone.")
	}
	if role.Managed {
		return fail("هذي رتبة تابعة لبوت أو تكامل، ما ينفع تنربط.")
	}
	if role.Permissions&dangerousPerms != 0 {
		return fail("الرتبة %s فيها صلاحيات إدارية. لأمان السيرفر رتب الكلانات لازم تكون بدون صلاحيات إدارية.", role.Mention())
	}
	if top := b.botTopPosition(guildID); top >= 0 && role.Position >= top {
		return fail("الرتبة %s أعلى من رتبة البوت أو مساوية لها، ارفع رتبة البوت فوقها أول.", role.Mention())
	}
	return nil
}

// createPlainRole creates a role without permissions (safe for leaders to create).
func (b *Bot) createPlainRole(ctx context.Context, guildID snowflake.ID, name string, color int) (*discord.Role, error) {
	none := discord.PermissionsNone
	role, err := b.Client.Rest.CreateRole(guildID, discord.RoleCreate{
		Name:        truncate(name, 100),
		Permissions: &none,
		Color:       color,
	}, rest.WithCtx(ctx))
	if err != nil {
		if isPermissionError(err) {
			return nil, fail("البوت ما عنده صلاحية **Manage Roles** عشان ينشئ الرتبة.")
		}
		return nil, err
	}
	return role, nil
}

// applyRoleToMembers gives a newly linked role to every member that should have it (background).
func (b *Bot) applyRoleToMembers(guildID snowflake.ID, oldRole, newRole snowflake.ID, users []snowflake.ID) {
	if oldRole == newRole || len(users) == 0 {
		return
	}
	go func() {
		ctx := context.Background()
		for _, u := range users {
			_ = b.syncRoles(ctx, guildID, u, []snowflake.ID{newRole}, []snowflake.ID{oldRole})
		}
	}()
}
