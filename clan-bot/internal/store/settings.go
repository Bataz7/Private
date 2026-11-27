package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/disgoorg/snowflake/v2"
)

// Settings is the per-guild configuration.
type Settings struct {
	GuildID           snowflake.ID
	ManagerRoleID     snowflake.ID
	LogChannelID      snowflake.ID
	AppsChannelID     snowflake.ID
	LBChannelID       snowflake.ID
	LBMessageID       snowflake.ID
	MsgPoints         int
	MsgCooldown       int // seconds
	MsgMinLength      int
	VoicePoints       int // per minute
	VoiceMinUsers     int
	DefaultMaxMembers int
	DirectAdd         bool
	ReapplyHours      int
	IgnoredChannels   []snowflake.ID
}

// DefaultSettings returns the defaults for a guild that never ran setup.
func DefaultSettings(guildID snowflake.ID) Settings {
	return Settings{
		GuildID:           guildID,
		MsgPoints:         1,
		MsgCooldown:       15,
		MsgMinLength:      3,
		VoicePoints:       1,
		VoiceMinUsers:     2,
		DefaultMaxMembers: 30,
		ReapplyHours:      24,
	}
}

// IsIgnored reports whether activity in the channel should not be counted.
func (s Settings) IsIgnored(channelID snowflake.ID) bool {
	return slices.Contains(s.IgnoredChannels, channelID)
}

// Settings returns the guild settings (cached).
func (s *Store) Settings(ctx context.Context, guildID snowflake.ID) (Settings, error) {
	s.mu.RLock()
	st, ok := s.settings[guildID]
	s.mu.RUnlock()
	if ok {
		return st, nil
	}

	st = DefaultSettings(guildID)
	var ignored string
	var directAdd int
	err := s.db.QueryRowContext(ctx, `SELECT manager_role_id, log_channel_id, apps_channel_id, lb_channel_id, lb_message_id,
		msg_points, msg_cooldown, msg_min_length, voice_points, voice_min_users, default_max_members, direct_add,
		reapply_hours, ignored_channels FROM settings WHERE guild_id = ?`, guildID).Scan(
		&st.ManagerRoleID, &st.LogChannelID, &st.AppsChannelID, &st.LBChannelID, &st.LBMessageID,
		&st.MsgPoints, &st.MsgCooldown, &st.MsgMinLength, &st.VoicePoints, &st.VoiceMinUsers, &st.DefaultMaxMembers,
		&directAdd, &st.ReapplyHours, &ignored)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return st, err
	}
	st.DirectAdd = directAdd == 1
	st.IgnoredChannels = parseIDs(ignored)

	s.mu.Lock()
	s.settings[guildID] = st
	s.mu.Unlock()
	return st, nil
}

// UpdateSettings loads the settings, applies fn and saves the result.
func (s *Store) UpdateSettings(ctx context.Context, guildID snowflake.ID, fn func(st *Settings)) (Settings, error) {
	st, err := s.Settings(ctx, guildID)
	if err != nil {
		return st, err
	}
	fn(&st)
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings (guild_id, manager_role_id, log_channel_id, apps_channel_id,
		lb_channel_id, lb_message_id, msg_points, msg_cooldown, msg_min_length, voice_points, voice_min_users,
		default_max_members, direct_add, reapply_hours, ignored_channels)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (guild_id) DO UPDATE SET
			manager_role_id = excluded.manager_role_id, log_channel_id = excluded.log_channel_id,
			apps_channel_id = excluded.apps_channel_id, lb_channel_id = excluded.lb_channel_id,
			lb_message_id = excluded.lb_message_id, msg_points = excluded.msg_points,
			msg_cooldown = excluded.msg_cooldown, msg_min_length = excluded.msg_min_length,
			voice_points = excluded.voice_points, voice_min_users = excluded.voice_min_users,
			default_max_members = excluded.default_max_members, direct_add = excluded.direct_add,
			reapply_hours = excluded.reapply_hours, ignored_channels = excluded.ignored_channels`,
		guildID, st.ManagerRoleID, st.LogChannelID, st.AppsChannelID, st.LBChannelID, st.LBMessageID,
		st.MsgPoints, st.MsgCooldown, st.MsgMinLength, st.VoicePoints, st.VoiceMinUsers, st.DefaultMaxMembers,
		boolInt(st.DirectAdd), st.ReapplyHours, joinIDs(st.IgnoredChannels))
	if err != nil {
		return st, err
	}
	s.mu.Lock()
	s.settings[guildID] = st
	s.mu.Unlock()
	return st, nil
}

// LeaderboardTargets returns all guilds with an auto-updating leaderboard.
func (s *Store) LeaderboardTargets(ctx context.Context) ([]Settings, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT guild_id FROM settings WHERE lb_channel_id <> 0`)
	if err != nil {
		return nil, err
	}
	var ids []snowflake.ID
	for rows.Next() {
		var id snowflake.ID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Settings, 0, len(ids))
	for _, id := range ids {
		st, err := s.Settings(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

func parseIDs(s string) []snowflake.ID {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]snowflake.ID, 0, len(parts))
	for _, p := range parts {
		if id, err := snowflake.Parse(strings.TrimSpace(p)); err == nil && id != 0 {
			out = append(out, id)
		}
	}
	return out
}

func joinIDs(ids []snowflake.ID) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = id.String()
	}
	return strings.Join(parts, ",")
}
