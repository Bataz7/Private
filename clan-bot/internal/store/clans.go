package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

// MaxQuestions is the number of application questions a clan can define (modal limit).
const MaxQuestions = 5

// DefaultQuestions are used when a clan has no custom application questions.
var DefaultQuestions = []string{
	"عرّف عن نفسك باختصار",
	"ليش تبي تنضم للكلان؟",
	"كم ساعة تتواجد باليوم تقريباً؟",
}

// Clan is a clan inside a guild.
type Clan struct {
	ID            int64
	GuildID       snowflake.ID
	Name          string
	Tag           string
	Description   string
	Color         int
	IconURL       string
	BannerURL     string
	LeaderID      snowflake.ID
	RoleID        snowflake.ID
	AppsChannelID snowflake.ID
	Recruiting    bool
	MaxMembers    int
	Questions     []string
	CreatedBy     snowflake.ID
	CreatedAt     time.Time
}

// EffectiveQuestions returns the clan questions or the defaults.
func (c Clan) EffectiveQuestions() []string {
	if len(c.Questions) == 0 {
		return DefaultQuestions
	}
	return c.Questions
}

// Display returns "[TAG] Name".
func (c Clan) Display() string {
	return "[" + c.Tag + "] " + c.Name
}

const clanColumns = `id, guild_id, name, tag, description, color, icon_url, banner_url, leader_id, role_id,
	apps_channel_id, recruiting, max_members, questions, created_by, created_at`

type scanner interface{ Scan(dest ...any) error }

func scanClan(r scanner) (Clan, error) {
	var c Clan
	var recruiting int
	var questions string
	var created int64
	err := r.Scan(&c.ID, &c.GuildID, &c.Name, &c.Tag, &c.Description, &c.Color, &c.IconURL, &c.BannerURL,
		&c.LeaderID, &c.RoleID, &c.AppsChannelID, &recruiting, &c.MaxMembers, &questions, &c.CreatedBy, &created)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return c, ErrNotFound
		}
		return c, err
	}
	c.Recruiting = recruiting == 1
	c.CreatedAt = time.Unix(created, 0)
	_ = json.Unmarshal([]byte(questions), &c.Questions)
	return c, nil
}

// ClanCreate holds the data needed to create a clan.
type ClanCreate struct {
	GuildID    snowflake.ID
	Name       string
	Tag        string
	LeaderID   snowflake.ID
	Color      int
	RoleID     snowflake.ID
	MaxMembers int
	CreatedBy  snowflake.ID
}

// CreateClan creates a clan with the default rank ladder and adds the leader as its first member.
func (s *Store) CreateClan(ctx context.Context, in ClanCreate) (Clan, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Tag = strings.TrimSpace(in.Tag)
	if in.Name == "" || in.Tag == "" {
		return Clan{}, ErrInvalidArgument
	}
	var clanID int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM clans WHERE guild_id = ? AND (name = ? OR tag = ?)`,
			in.GuildID, in.Name, in.Tag).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrNameTaken
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM members WHERE guild_id = ? AND user_id = ?`,
			in.GuildID, in.LeaderID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrAlreadyInClan
		}

		res, err := tx.ExecContext(ctx, `INSERT INTO clans (guild_id, name, tag, color, leader_id, role_id, max_members, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			in.GuildID, clip(in.Name, 64), clip(in.Tag, 16), in.Color, in.LeaderID, in.RoleID, in.MaxMembers, in.CreatedBy, now())
		if err != nil {
			return err
		}
		clanID, err = res.LastInsertId()
		if err != nil {
			return err
		}

		var leaderRankID int64
		for _, r := range DefaultRanks {
			res, err := tx.ExecContext(ctx, `INSERT INTO ranks (clan_id, name, emoji, level, perms, min_points, is_leader)
				VALUES (?, ?, ?, ?, ?, ?, ?)`, clanID, r.Name, r.Emoji, r.Level, int64(r.Perms), r.MinPoints, boolInt(r.IsLeader))
			if err != nil {
				return err
			}
			if r.IsLeader {
				leaderRankID, _ = res.LastInsertId()
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO members (guild_id, user_id, clan_id, rank_id, joined_at) VALUES (?, ?, ?, ?, ?)`,
			in.GuildID, in.LeaderID, clanID, leaderRankID, now())
		if err != nil {
			return err
		}
		return cancelPendingFor(ctx, tx, in.GuildID, in.LeaderID)
	})
	if err != nil {
		return Clan{}, err
	}
	s.setClanOf(in.GuildID, in.LeaderID, clanID)
	return s.Clan(ctx, clanID)
}

// Clan returns a clan by id (cached).
func (s *Store) Clan(ctx context.Context, id int64) (Clan, error) {
	s.mu.RLock()
	c, ok := s.clanCache[id]
	s.mu.RUnlock()
	if ok {
		return c, nil
	}
	c, err := scanClan(s.db.QueryRowContext(ctx, `SELECT `+clanColumns+` FROM clans WHERE id = ?`, id))
	if err != nil {
		return c, err
	}
	s.mu.Lock()
	s.clanCache[id] = c
	s.mu.Unlock()
	return c, nil
}

// ClanByName finds a clan by name or tag (case-insensitive).
func (s *Store) ClanByName(ctx context.Context, guildID snowflake.ID, nameOrTag string) (Clan, error) {
	nameOrTag = strings.TrimSpace(nameOrTag)
	return scanClan(s.db.QueryRowContext(ctx, `SELECT `+clanColumns+` FROM clans WHERE guild_id = ? AND (name = ? OR tag = ?)`,
		guildID, nameOrTag, nameOrTag))
}

// Clans lists every clan of a guild ordered by name.
func (s *Store) Clans(ctx context.Context, guildID snowflake.ID) ([]Clan, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+clanColumns+` FROM clans WHERE guild_id = ? ORDER BY name`, guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Clan
	for rows.Next() {
		c, err := scanClan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SearchClans returns clans whose name or tag contains query (for autocomplete).
func (s *Store) SearchClans(ctx context.Context, guildID snowflake.ID, query string, onlyRecruiting bool, limit int) ([]Clan, error) {
	q := `SELECT ` + clanColumns + ` FROM clans WHERE guild_id = ? AND (name LIKE ? ESCAPE '!' OR tag LIKE ? ESCAPE '!')`
	if onlyRecruiting {
		q += ` AND recruiting = 1`
	}
	q += ` ORDER BY name LIMIT ?`
	like := "%" + escapeLike(query) + "%"
	rows, err := s.db.QueryContext(ctx, q, guildID, like, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Clan
	for rows.Next() {
		c, err := scanClan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`!`, `!!`, `%`, `!%`, `_`, `!_`)
	return r.Replace(s)
}

// ClanUpdate holds optional fields to update; nil means unchanged.
type ClanUpdate struct {
	Name          *string
	Tag           *string
	Description   *string
	Color         *int
	IconURL       *string
	BannerURL     *string
	RoleID        *snowflake.ID
	AppsChannelID *snowflake.ID
	Recruiting    *bool
	MaxMembers    *int
	Questions     *[]string
}

// UpdateClan applies a partial update.
func (s *Store) UpdateClan(ctx context.Context, id int64, u ClanUpdate) (Clan, error) {
	var sets []string
	var args []any
	add := func(col string, v any) {
		sets = append(sets, col+" = ?")
		args = append(args, v)
	}
	c, err := s.Clan(ctx, id)
	if err != nil {
		return c, err
	}
	if u.Name != nil || u.Tag != nil {
		name, tag := c.Name, c.Tag
		if u.Name != nil {
			name = strings.TrimSpace(*u.Name)
		}
		if u.Tag != nil {
			tag = strings.TrimSpace(*u.Tag)
		}
		if name == "" || tag == "" {
			return c, ErrInvalidArgument
		}
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM clans WHERE guild_id = ? AND id <> ? AND (name = ? OR tag = ? OR name = ? OR tag = ?)`,
			c.GuildID, id, name, tag, tag, name).Scan(&n); err != nil {
			return c, err
		}
		if n > 0 {
			return c, ErrNameTaken
		}
		add("name", clip(name, 64))
		add("tag", clip(tag, 16))
	}
	if u.Description != nil {
		add("description", clip(*u.Description, 1000))
	}
	if u.Color != nil {
		add("color", *u.Color)
	}
	if u.IconURL != nil {
		add("icon_url", clip(*u.IconURL, 600))
	}
	if u.BannerURL != nil {
		add("banner_url", clip(*u.BannerURL, 600))
	}
	if u.RoleID != nil {
		add("role_id", *u.RoleID)
	}
	if u.AppsChannelID != nil {
		add("apps_channel_id", *u.AppsChannelID)
	}
	if u.Recruiting != nil {
		add("recruiting", boolInt(*u.Recruiting))
	}
	if u.MaxMembers != nil {
		add("max_members", *u.MaxMembers)
	}
	if u.Questions != nil {
		qs := *u.Questions
		if len(qs) > MaxQuestions {
			qs = qs[:MaxQuestions]
		}
		for i := range qs {
			qs[i] = clip(qs[i], 100)
		}
		b, _ := json.Marshal(qs)
		add("questions", string(b))
	}
	if len(sets) == 0 {
		return c, nil
	}
	args = append(args, id)
	if _, err := s.db.ExecContext(ctx, `UPDATE clans SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
		return c, err
	}
	s.invalidateClan(id)
	return s.Clan(ctx, id)
}

// DeleteClan deletes a clan and returns the members it had (for role cleanup).
func (s *Store) DeleteClan(ctx context.Context, id int64) ([]MemberWithRank, error) {
	c, err := s.Clan(ctx, id)
	if err != nil {
		return nil, err
	}
	members, err := s.ClanMembers(ctx, id)
	if err != nil {
		return nil, err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM members WHERE clan_id = ?`,
			`DELETE FROM ranks WHERE clan_id = ?`,
			`DELETE FROM applications WHERE clan_id = ?`,
			`DELETE FROM invites WHERE clan_id = ?`,
			`DELETE FROM clans WHERE id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return err
			}
		}
		// Keep each user's personal history but take it out of the clan boards.
		rows, err := tx.QueryContext(ctx, `SELECT user_id, day, messages, voice_minutes, points FROM activity WHERE guild_id = ? AND clan_id = ?`, c.GuildID, id)
		if err != nil {
			return err
		}
		var history []Delta
		for rows.Next() {
			d := Delta{GuildID: c.GuildID}
			if err := rows.Scan(&d.UserID, &d.Day, &d.Messages, &d.Voice, &d.Points); err != nil {
				rows.Close()
				return err
			}
			history = append(history, d)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, d := range history {
			if _, err := tx.ExecContext(ctx, s.upsertActivity(), d.GuildID, d.UserID, d.Day, 0, d.Messages, d.Voice, d.Points); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM activity WHERE guild_id = ? AND clan_id = ?`, c.GuildID, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE adjustments SET clan_id = 0 WHERE guild_id = ? AND clan_id = ? AND user_id <> 0`, c.GuildID, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM adjustments WHERE guild_id = ? AND clan_id = ? AND user_id = 0`, c.GuildID, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	delete(s.clanCache, id)
	for k, v := range s.clanOf {
		if v == id {
			delete(s.clanOf, k)
		}
	}
	s.mu.Unlock()
	return members, nil
}

// ClearRoleReferences removes a deleted Discord role from clans and ranks.
func (s *Store) ClearRoleReferences(ctx context.Context, guildID, roleID snowflake.ID) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE clans SET role_id = 0 WHERE guild_id = ? AND role_id = ?`, guildID, roleID); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE ranks SET role_id = 0 WHERE role_id = ? AND clan_id IN (SELECT id FROM clans WHERE guild_id = ?)`, roleID, guildID); err != nil {
		return err
	}
	s.mu.Lock()
	for id, c := range s.clanCache {
		if c.GuildID == guildID {
			delete(s.clanCache, id)
		}
	}
	s.mu.Unlock()
	return nil
}

func (s *Store) invalidateClan(id int64) {
	s.mu.Lock()
	delete(s.clanCache, id)
	s.mu.Unlock()
}

// LogEntry is a clan history record.
type LogEntry struct {
	ID        int64
	ClanID    int64
	ActorID   snowflake.ID
	TargetID  snowflake.ID
	Action    string
	Details   string
	CreatedAt time.Time
}

// AddLog appends a clan history record.
func (s *Store) AddLog(ctx context.Context, guildID snowflake.ID, clanID int64, actor, target snowflake.ID, action, details string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO clan_log (guild_id, clan_id, actor_id, target_id, action, details, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, guildID, clanID, actor, target, clip(action, 32), clip(details, 1000), now())
	return err
}

// ClanLogs returns the most recent history records of a clan.
func (s *Store) ClanLogs(ctx context.Context, clanID int64, limit int) ([]LogEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, clan_id, actor_id, target_id, action, details, created_at
		FROM clan_log WHERE clan_id = ? ORDER BY id DESC LIMIT ?`, clanID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LogEntry
	for rows.Next() {
		var e LogEntry
		var created int64
		if err := rows.Scan(&e.ID, &e.ClanID, &e.ActorID, &e.TargetID, &e.Action, &e.Details, &created); err != nil {
			return nil, err
		}
		e.CreatedAt = time.Unix(created, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}
