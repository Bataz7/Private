package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/disgoorg/snowflake/v2"
)

// Perm is a clan permission granted by a rank.
type Perm int64

const (
	PermInvite       Perm = 1 << iota // add / invite members
	PermKick                          // kick lower ranked members
	PermApplications                  // accept / reject applications
	PermPromote                       // promote / demote lower ranked members
	PermManageRanks                   // create / edit / delete ranks
	PermSettings                      // edit clan profile & settings
)

// AllPerms is every clan permission.
const AllPerms = PermInvite | PermKick | PermApplications | PermPromote | PermManageRanks | PermSettings

// PermInfo describes a permission for the UI.
type PermInfo struct {
	Perm  Perm
	Key   string
	Name  string
	Emoji string
}

// PermList is the ordered list of permissions shown in the UI.
var PermList = []PermInfo{
	{PermInvite, "invite", "إضافة أعضاء", "➕"},
	{PermKick, "kick", "طرد الأعضاء", "🚪"},
	{PermApplications, "apps", "مراجعة التقديمات", "📨"},
	{PermPromote, "promote", "ترقية وتنزيل الأعضاء", "⏫"},
	{PermManageRanks, "ranks", "إدارة الرتب", "🏷️"},
	{PermSettings, "settings", "تعديل إعدادات الكلان", "⚙️"},
}

// Has reports whether p contains all of q.
func (p Perm) Has(q Perm) bool { return p&q == q }

// Limits for ranks.
const (
	LeaderLevel = 100
	MaxRanks    = 15
)

// Rank is a step on a clan's ladder. Higher Level = more senior.
type Rank struct {
	ID        int64
	ClanID    int64
	Name      string
	Emoji     string
	Level     int
	RoleID    snowflake.ID
	Perms     Perm
	MinPoints int // auto promotion threshold (points earned in the clan); 0 = manual only
	IsLeader  bool
}

// Label returns "emoji name".
func (r Rank) Label() string {
	if r.Emoji == "" {
		return r.Name
	}
	return r.Emoji + " " + r.Name
}

// EffectivePerms returns all permissions for leaders.
func (r Rank) EffectivePerms() Perm {
	if r.IsLeader {
		return AllPerms
	}
	return r.Perms
}

// DefaultRanks is the ladder every new clan starts with.
var DefaultRanks = []Rank{
	{Name: "القائد", Emoji: "👑", Level: LeaderLevel, Perms: AllPerms, IsLeader: true},
	{Name: "النائب", Emoji: "⚔️", Level: 80, Perms: PermInvite | PermKick | PermApplications | PermPromote},
	{Name: "مشرف", Emoji: "🛡️", Level: 50, Perms: PermInvite | PermApplications},
	{Name: "عضو مميز", Emoji: "🎖️", Level: 20, MinPoints: 500},
	{Name: "عضو", Emoji: "🔰", Level: 10},
}

const rankColumns = `id, clan_id, name, emoji, level, role_id, perms, min_points, is_leader`

func scanRank(r scanner) (Rank, error) {
	var rk Rank
	var perms int64
	var leader int
	err := r.Scan(&rk.ID, &rk.ClanID, &rk.Name, &rk.Emoji, &rk.Level, &rk.RoleID, &perms, &rk.MinPoints, &leader)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return rk, ErrNotFound
		}
		return rk, err
	}
	rk.Perms = Perm(perms)
	rk.IsLeader = leader == 1
	return rk, nil
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func queryRanks(ctx context.Context, q querier, clanID int64) ([]Rank, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+rankColumns+` FROM ranks WHERE clan_id = ? ORDER BY level DESC`, clanID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rank
	for rows.Next() {
		rk, err := scanRank(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rk)
	}
	return out, rows.Err()
}

// Ranks returns the clan ranks ordered from most to least senior.
func (s *Store) Ranks(ctx context.Context, clanID int64) ([]Rank, error) {
	return queryRanks(ctx, s.db, clanID)
}

// Rank returns a rank by id.
func (s *Store) Rank(ctx context.Context, id int64) (Rank, error) {
	return scanRank(s.db.QueryRowContext(ctx, `SELECT `+rankColumns+` FROM ranks WHERE id = ?`, id))
}

// RankByName finds a rank of a clan by name (case-insensitive).
func (s *Store) RankByName(ctx context.Context, clanID int64, name string) (Rank, error) {
	return scanRank(s.db.QueryRowContext(ctx, `SELECT `+rankColumns+` FROM ranks WHERE clan_id = ? AND name = ?`,
		clanID, strings.TrimSpace(name)))
}

func lowestRank(ctx context.Context, q querier, clanID int64) (Rank, error) {
	return scanRank(q.QueryRowContext(ctx, `SELECT `+rankColumns+` FROM ranks WHERE clan_id = ? AND is_leader = 0 ORDER BY level ASC LIMIT 1`, clanID))
}

func leaderRank(ctx context.Context, q querier, clanID int64) (Rank, error) {
	return scanRank(q.QueryRowContext(ctx, `SELECT `+rankColumns+` FROM ranks WHERE clan_id = ? AND is_leader = 1 LIMIT 1`, clanID))
}

// LowestRank returns the entry rank new members receive.
func (s *Store) LowestRank(ctx context.Context, clanID int64) (Rank, error) {
	return lowestRank(ctx, s.db, clanID)
}

// LeaderRank returns the leader rank of the clan.
func (s *Store) LeaderRank(ctx context.Context, clanID int64) (Rank, error) {
	return leaderRank(ctx, s.db, clanID)
}

// CreateRank adds a rank to a clan.
func (s *Store) CreateRank(ctx context.Context, rk Rank) (Rank, error) {
	rk.Name = strings.TrimSpace(rk.Name)
	if rk.Name == "" || rk.Level < 1 || rk.Level >= LeaderLevel || rk.MinPoints < 0 {
		return rk, ErrInvalidArgument
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var n, taken int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(level = ?), 0) FROM ranks WHERE clan_id = ?`, rk.Level, rk.ClanID).Scan(&n, &taken); err != nil {
			return err
		}
		if n >= MaxRanks {
			return ErrTooManyRanks
		}
		if taken > 0 {
			return ErrRankLevelTaken
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO ranks (clan_id, name, emoji, level, role_id, perms, min_points, is_leader)
			VALUES (?, ?, ?, ?, ?, ?, ?, 0)`, rk.ClanID, clip(rk.Name, 64), clip(rk.Emoji, 64), rk.Level, rk.RoleID, int64(rk.Perms), rk.MinPoints)
		if err != nil {
			return err
		}
		rk.ID, err = res.LastInsertId()
		return err
	})
	return rk, err
}

// UpdateRank saves a rank. The leader rank always keeps level 100 and all permissions.
func (s *Store) UpdateRank(ctx context.Context, rk Rank) (Rank, error) {
	old, err := s.Rank(ctx, rk.ID)
	if err != nil {
		return rk, err
	}
	rk.Name = strings.TrimSpace(rk.Name)
	if rk.Name == "" || rk.MinPoints < 0 {
		return rk, ErrInvalidArgument
	}
	rk.ClanID = old.ClanID
	rk.IsLeader = old.IsLeader
	if old.IsLeader {
		rk.Level = LeaderLevel
		rk.Perms = AllPerms
		rk.MinPoints = 0
	} else if rk.Level < 1 || rk.Level >= LeaderLevel {
		return rk, ErrInvalidArgument
	}
	if rk.Level != old.Level {
		var taken int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ranks WHERE clan_id = ? AND level = ? AND id <> ?`, rk.ClanID, rk.Level, rk.ID).Scan(&taken); err != nil {
			return rk, err
		}
		if taken > 0 {
			return rk, ErrRankLevelTaken
		}
	}
	_, err = s.db.ExecContext(ctx, `UPDATE ranks SET name = ?, emoji = ?, level = ?, role_id = ?, perms = ?, min_points = ? WHERE id = ?`,
		clip(rk.Name, 64), clip(rk.Emoji, 64), rk.Level, rk.RoleID, int64(rk.Perms), rk.MinPoints, rk.ID)
	return rk, err
}

// DeleteRank removes a non-leader rank. Its members are moved to the closest lower rank
// (or the closest higher non-leader rank). It returns the affected users and their new rank.
func (s *Store) DeleteRank(ctx context.Context, rankID int64) (moved []snowflake.ID, fallback Rank, err error) {
	rk, err := s.Rank(ctx, rankID)
	if err != nil {
		return nil, fallback, err
	}
	if rk.IsLeader {
		return nil, fallback, ErrLeaderRank
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		fallback, err = scanRank(tx.QueryRowContext(ctx, `SELECT `+rankColumns+` FROM ranks WHERE clan_id = ? AND is_leader = 0 AND id <> ?
			ORDER BY CASE WHEN level < ? THEN 0 ELSE 1 END, ABS(level - ?) LIMIT 1`, rk.ClanID, rk.ID, rk.Level, rk.Level))
		if errors.Is(err, ErrNotFound) {
			return ErrLastRank
		}
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT user_id FROM members WHERE rank_id = ?`, rk.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id snowflake.ID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			moved = append(moved, id)
		}
		rows.Close()
		if _, err := tx.ExecContext(ctx, `UPDATE members SET rank_id = ? WHERE rank_id = ?`, fallback.ID, rk.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM ranks WHERE id = ?`, rk.ID)
		return err
	})
	return moved, fallback, err
}

// RankStat aggregates the activity of a rank's current members.
type RankStat struct {
	Members int
	Points  int
}

// RankStats returns members count and points earned in the clan since sinceDay, per rank.
func (s *Store) RankStats(ctx context.Context, clanID int64, sinceDay int64) (map[int64]RankStat, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.rank_id, COUNT(DISTINCT m.user_id), COALESCE(SUM(a.points), 0)
		FROM members m LEFT JOIN activity a ON a.guild_id = m.guild_id AND a.user_id = m.user_id AND a.clan_id = m.clan_id AND a.day >= ?
		WHERE m.clan_id = ? GROUP BY m.rank_id`, sinceDay, clanID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]RankStat)
	for rows.Next() {
		var id int64
		var st RankStat
		if err := rows.Scan(&id, &st.Members, &st.Points); err != nil {
			return nil, err
		}
		out[id] = st
	}
	return out, rows.Err()
}
