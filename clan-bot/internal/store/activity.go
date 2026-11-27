package store

import (
	"context"
	"database/sql"
	"sort"

	"github.com/disgoorg/snowflake/v2"
)

// Period is a leaderboard / stats window.
type Period string

const (
	PeriodDay   Period = "day"
	PeriodWeek  Period = "week"
	PeriodMonth Period = "month"
	PeriodAll   Period = "all"
)

// Periods is the ordered list of supported periods.
var Periods = []Period{PeriodDay, PeriodWeek, PeriodMonth, PeriodAll}

// ParsePeriod parses a period, defaulting to week.
func ParsePeriod(s string) Period {
	switch Period(s) {
	case PeriodDay, PeriodWeek, PeriodMonth, PeriodAll:
		return Period(s)
	}
	return PeriodWeek
}

// Label is the Arabic label of the period.
func (p Period) Label() string {
	switch p {
	case PeriodDay:
		return "اليوم"
	case PeriodWeek:
		return "آخر 7 أيام"
	case PeriodMonth:
		return "آخر 30 يوم"
	default:
		return "كل الأوقات"
	}
}

// SinceDay returns the first day (inclusive) of the period.
func (s *Store) SinceDay(p Period) int64 {
	today := s.Today()
	switch p {
	case PeriodDay:
		return today
	case PeriodWeek:
		return today - 6
	case PeriodMonth:
		return today - 29
	default:
		return 0
	}
}

// Delta is a buffered activity increment.
type Delta struct {
	GuildID  snowflake.ID
	UserID   snowflake.ID
	ClanID   int64
	Day      int64
	Messages int
	Voice    int
	Points   int
}

// ApplyDeltas writes buffered activity in a single transaction.
func (s *Store) ApplyDeltas(ctx context.Context, deltas []Delta) error {
	if len(deltas) == 0 {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, s.upsertActivity())
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, d := range deltas {
			if _, err := stmt.ExecContext(ctx, d.GuildID, d.UserID, d.Day, d.ClanID, d.Messages, d.Voice, d.Points); err != nil {
				return err
			}
		}
		return nil
	})
}

// Stats is an activity summary.
type Stats struct {
	Messages int
	Voice    int // minutes
	Points   int
}

// UserStats returns a user's activity since sinceDay across all clans (including bonus points).
func (s *Store) UserStats(ctx context.Context, guildID, userID snowflake.ID, sinceDay int64) (Stats, error) {
	var st Stats
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(messages), 0), COALESCE(SUM(voice_minutes), 0), COALESCE(SUM(points), 0)
		FROM activity WHERE guild_id = ? AND user_id = ? AND day >= ?`, guildID, userID, sinceDay).Scan(&st.Messages, &st.Voice, &st.Points)
	if err != nil {
		return st, err
	}
	var bonus int
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount), 0) FROM adjustments WHERE guild_id = ? AND user_id = ? AND day >= ?`,
		guildID, userID, sinceDay).Scan(&bonus)
	st.Points += bonus
	return st, err
}

// UserClanPoints returns the points a user earned while in a clan (used for auto promotion).
func (s *Store) UserClanPoints(ctx context.Context, guildID, userID snowflake.ID, clanID int64) (int, error) {
	var pts, bonus int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(points), 0) FROM activity WHERE guild_id = ? AND user_id = ? AND clan_id = ?`,
		guildID, userID, clanID).Scan(&pts); err != nil {
		return 0, err
	}
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount), 0) FROM adjustments WHERE guild_id = ? AND user_id = ? AND clan_id = ?`,
		guildID, userID, clanID).Scan(&bonus)
	return pts + bonus, err
}

// LastActiveDay returns the last day a user had any activity (0 = never).
func (s *Store) LastActiveDay(ctx context.Context, guildID, userID snowflake.ID) (int64, error) {
	var d sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(day) FROM activity WHERE guild_id = ? AND user_id = ?`, guildID, userID).Scan(&d)
	return d.Int64, err
}

// MemberStat is a clan member's activity.
type MemberStat struct {
	Stats
	LastDay int64
}

// ClanMemberStats returns activity (earned in this clan) since sinceDay for every current member.
func (s *Store) ClanMemberStats(ctx context.Context, clanID int64, sinceDay int64) (map[snowflake.ID]MemberStat, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.user_id,
		COALESCE(SUM(CASE WHEN a.day >= ? THEN a.messages END), 0),
		COALESCE(SUM(CASE WHEN a.day >= ? THEN a.voice_minutes END), 0),
		COALESCE(SUM(CASE WHEN a.day >= ? THEN a.points END), 0),
		COALESCE(MAX(a.day), 0)
		FROM members m LEFT JOIN activity a ON a.guild_id = m.guild_id AND a.user_id = m.user_id AND a.clan_id = m.clan_id
		WHERE m.clan_id = ? GROUP BY m.user_id`, sinceDay, sinceDay, sinceDay, clanID)
	if err != nil {
		return nil, err
	}
	out := make(map[snowflake.ID]MemberStat)
	for rows.Next() {
		var id snowflake.ID
		var st MemberStat
		if err := rows.Scan(&id, &st.Messages, &st.Voice, &st.Points, &st.LastDay); err != nil {
			rows.Close()
			return nil, err
		}
		out[id] = st
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// bonus points given to members while in this clan
	brows, err := s.db.QueryContext(ctx, `SELECT user_id, SUM(amount) FROM adjustments WHERE clan_id = ? AND user_id <> 0 AND day >= ? GROUP BY user_id`, clanID, sinceDay)
	if err != nil {
		return nil, err
	}
	defer brows.Close()
	for brows.Next() {
		var id snowflake.ID
		var amount int
		if err := brows.Scan(&id, &amount); err != nil {
			return nil, err
		}
		if st, ok := out[id]; ok {
			st.Points += amount
			out[id] = st
		}
	}
	return out, brows.Err()
}

// ClanScore is a clan leaderboard entry.
type ClanScore struct {
	Clan    Clan
	Stats   Stats
	Members int
}

// ClanLeaderboard ranks every clan of a guild by points since sinceDay.
func (s *Store) ClanLeaderboard(ctx context.Context, guildID snowflake.ID, sinceDay int64) ([]ClanScore, error) {
	clans, err := s.Clans(ctx, guildID)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*ClanScore, len(clans))
	out := make([]ClanScore, len(clans))
	for i, c := range clans {
		out[i].Clan = c
		byID[c.ID] = &out[i]
	}

	rows, err := s.db.QueryContext(ctx, `SELECT clan_id, SUM(messages), SUM(voice_minutes), SUM(points) FROM activity
		WHERE guild_id = ? AND clan_id <> 0 AND day >= ? GROUP BY clan_id`, guildID, sinceDay)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var st Stats
		if err := rows.Scan(&id, &st.Messages, &st.Voice, &st.Points); err != nil {
			rows.Close()
			return nil, err
		}
		if cs, ok := byID[id]; ok {
			cs.Stats = st
		}
	}
	rows.Close()

	if err := s.scanInto(ctx, `SELECT clan_id, SUM(amount) FROM adjustments WHERE guild_id = ? AND clan_id <> 0 AND day >= ? GROUP BY clan_id`,
		[]any{guildID, sinceDay}, func(id int64, v int) {
			if cs, ok := byID[id]; ok {
				cs.Stats.Points += v
			}
		}); err != nil {
		return nil, err
	}
	if err := s.scanInto(ctx, `SELECT clan_id, COUNT(*) FROM members WHERE guild_id = ? GROUP BY clan_id`,
		[]any{guildID}, func(id int64, v int) {
			if cs, ok := byID[id]; ok {
				cs.Members = v
			}
		}); err != nil {
		return nil, err
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Stats.Points != out[j].Stats.Points {
			return out[i].Stats.Points > out[j].Stats.Points
		}
		return out[i].Clan.CreatedAt.Before(out[j].Clan.CreatedAt)
	})
	return out, nil
}

func (s *Store) scanInto(ctx context.Context, q string, args []any, fn func(id int64, v int)) error {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var v int
		if err := rows.Scan(&id, &v); err != nil {
			return err
		}
		fn(id, v)
	}
	return rows.Err()
}

// UserScore is a member leaderboard entry.
type UserScore struct {
	UserID snowflake.ID
	ClanID int64
	Stats  Stats
}

// MemberLeaderboard ranks users by points since sinceDay. With clanID > 0 only the clan's current
// members (and only points earned in that clan) are ranked; otherwise every tracked user is.
func (s *Store) MemberLeaderboard(ctx context.Context, guildID snowflake.ID, clanID int64, sinceDay int64, limit int) ([]UserScore, error) {
	var rows *sql.Rows
	var err error
	if clanID > 0 {
		rows, err = s.db.QueryContext(ctx, `SELECT m.user_id, m.clan_id, COALESCE(x.msgs, 0), COALESCE(x.voice, 0),
				COALESCE(x.pts, 0) + COALESCE(j.amt, 0) AS total
			FROM members m
			LEFT JOIN (SELECT user_id, SUM(messages) AS msgs, SUM(voice_minutes) AS voice, SUM(points) AS pts
				FROM activity WHERE guild_id = ? AND clan_id = ? AND day >= ? GROUP BY user_id) x ON x.user_id = m.user_id
			LEFT JOIN (SELECT user_id, SUM(amount) AS amt
				FROM adjustments WHERE guild_id = ? AND clan_id = ? AND user_id <> 0 AND day >= ? GROUP BY user_id) j ON j.user_id = m.user_id
			WHERE m.clan_id = ? ORDER BY total DESC, m.joined_at ASC LIMIT ?`,
			guildID, clanID, sinceDay, guildID, clanID, sinceDay, clanID, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `SELECT x.user_id, COALESCE(m.clan_id, 0), x.msgs, x.voice,
				x.pts + COALESCE(j.amt, 0) AS total
			FROM (SELECT user_id, SUM(messages) AS msgs, SUM(voice_minutes) AS voice, SUM(points) AS pts
				FROM activity WHERE guild_id = ? AND day >= ? GROUP BY user_id) x
			LEFT JOIN (SELECT user_id, SUM(amount) AS amt
				FROM adjustments WHERE guild_id = ? AND user_id <> 0 AND day >= ? GROUP BY user_id) j ON j.user_id = x.user_id
			LEFT JOIN members m ON m.guild_id = ? AND m.user_id = x.user_id
			ORDER BY total DESC, x.user_id ASC LIMIT ?`,
			guildID, sinceDay, guildID, sinceDay, guildID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserScore
	for rows.Next() {
		var u UserScore
		if err := rows.Scan(&u.UserID, &u.ClanID, &u.Stats.Messages, &u.Stats.Voice, &u.Stats.Points); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UserRankInGuild returns the 1-based position of a user in the server-wide member board.
func (s *Store) UserRankInGuild(ctx context.Context, guildID, userID snowflake.ID, sinceDay int64) (int, error) {
	var pos int
	var mine int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(points), 0) FROM activity WHERE guild_id = ? AND user_id = ? AND day >= ?`,
		guildID, userID, sinceDay).Scan(&mine); err != nil {
		return 0, err
	}
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) + 1 FROM (
			SELECT user_id FROM activity WHERE guild_id = ? AND day >= ? GROUP BY user_id HAVING SUM(points) > ?
		) t`, guildID, sinceDay, mine).Scan(&pos)
	return pos, err
}

// ClanStats returns the activity of a clan since sinceDay (including clan and member bonuses).
func (s *Store) ClanStats(ctx context.Context, guildID snowflake.ID, clanID int64, sinceDay int64) (Stats, error) {
	var st Stats
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(messages), 0), COALESCE(SUM(voice_minutes), 0), COALESCE(SUM(points), 0)
		FROM activity WHERE guild_id = ? AND clan_id = ? AND day >= ?`, guildID, clanID, sinceDay).Scan(&st.Messages, &st.Voice, &st.Points)
	if err != nil {
		return st, err
	}
	var bonus int
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount), 0) FROM adjustments WHERE guild_id = ? AND clan_id = ? AND day >= ?`,
		guildID, clanID, sinceDay).Scan(&bonus)
	st.Points += bonus
	return st, err
}

// DailyPoints returns the clan points for each of the last n days (oldest first).
func (s *Store) DailyPoints(ctx context.Context, guildID snowflake.ID, clanID int64, n int) ([]int, error) {
	today := s.Today()
	from := today - int64(n) + 1
	out := make([]int, n)
	rows, err := s.db.QueryContext(ctx, `SELECT day, SUM(points) FROM activity WHERE guild_id = ? AND clan_id = ? AND day >= ? GROUP BY day`,
		guildID, clanID, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var day int64
		var pts int
		if err := rows.Scan(&day, &pts); err != nil {
			return nil, err
		}
		if i := day - from; i >= 0 && i < int64(n) {
			out[i] = pts
		}
	}
	return out, rows.Err()
}

// Adjustment is a manual points change by a server manager.
type Adjustment struct {
	GuildID snowflake.ID
	ClanID  int64        // clan the points count for (0 = none)
	UserID  snowflake.ID // 0 for clan-level adjustments
	Amount  int
	Reason  string
	ByID    snowflake.ID
}

// AddAdjustment records a manual points change for today.
func (s *Store) AddAdjustment(ctx context.Context, a Adjustment) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO adjustments (guild_id, clan_id, user_id, amount, reason, by_id, day, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, a.GuildID, a.ClanID, a.UserID, a.Amount, clip(a.Reason, 500), a.ByID, s.Today(), now())
	return err
}
