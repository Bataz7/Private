package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

// Member is a clan membership.
type Member struct {
	GuildID  snowflake.ID
	UserID   snowflake.ID
	ClanID   int64
	RankID   int64
	JoinedAt time.Time
}

// MemberWithRank is a membership joined with its rank.
type MemberWithRank struct {
	Member
	Rank Rank
}

func (s *Store) setClanOf(guildID, userID snowflake.ID, clanID int64) {
	s.mu.Lock()
	s.clanOf[memberKey{guildID, userID}] = clanID
	s.mu.Unlock()
}

// ClanIDOf returns the clan id of a user, or 0. Cached; used on every tracked message.
func (s *Store) ClanIDOf(ctx context.Context, guildID, userID snowflake.ID) (int64, error) {
	k := memberKey{guildID, userID}
	s.mu.RLock()
	id, ok := s.clanOf[k]
	s.mu.RUnlock()
	if ok {
		return id, nil
	}
	err := s.db.QueryRowContext(ctx, `SELECT clan_id FROM members WHERE guild_id = ? AND user_id = ?`, guildID, userID).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	s.setClanOf(guildID, userID, id)
	return id, nil
}

const memberRankSelect = `SELECT m.guild_id, m.user_id, m.clan_id, m.rank_id, m.joined_at,
	r.id, r.clan_id, r.name, r.emoji, r.level, r.role_id, r.perms, r.min_points, r.is_leader
	FROM members m JOIN ranks r ON r.id = m.rank_id`

func scanMemberRank(r scanner) (MemberWithRank, error) {
	var m MemberWithRank
	var joined, perms int64
	var leader int
	err := r.Scan(&m.GuildID, &m.UserID, &m.ClanID, &m.RankID, &joined,
		&m.Rank.ID, &m.Rank.ClanID, &m.Rank.Name, &m.Rank.Emoji, &m.Rank.Level, &m.Rank.RoleID, &perms, &m.Rank.MinPoints, &leader)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return m, ErrNotFound
		}
		return m, err
	}
	m.JoinedAt = time.Unix(joined, 0)
	m.Rank.Perms = Perm(perms)
	m.Rank.IsLeader = leader == 1
	return m, nil
}

// Member returns the membership of a user.
func (s *Store) Member(ctx context.Context, guildID, userID snowflake.ID) (MemberWithRank, error) {
	return scanMemberRank(s.db.QueryRowContext(ctx, memberRankSelect+` WHERE m.guild_id = ? AND m.user_id = ?`, guildID, userID))
}

// ClanMembers returns the members of a clan from most to least senior.
func (s *Store) ClanMembers(ctx context.Context, clanID int64) ([]MemberWithRank, error) {
	rows, err := s.db.QueryContext(ctx, memberRankSelect+` WHERE m.clan_id = ? ORDER BY r.level DESC, m.joined_at ASC`, clanID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemberWithRank
	for rows.Next() {
		m, err := scanMemberRank(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MemberCount returns the number of members in a clan.
func (s *Store) MemberCount(ctx context.Context, clanID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM members WHERE clan_id = ?`, clanID).Scan(&n)
	return n, err
}

// addMemberTx inserts a membership with the entry rank, enforcing one clan per user and the member limit.
func (s *Store) addMemberTx(ctx context.Context, tx *sql.Tx, guildID snowflake.ID, clanID int64, userID snowflake.ID) (MemberWithRank, error) {
	// Lock the clan row first so two concurrent joins cannot both take the last free slot. The reads
	// below are locking reads too, so on MySQL they see the latest committed rows, not an old snapshot.
	var max int
	if err := tx.QueryRowContext(ctx, `SELECT max_members FROM clans WHERE id = ?`+s.forUpdate(), clanID).Scan(&max); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return MemberWithRank{}, ErrNotFound
		}
		return MemberWithRank{}, err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM members WHERE guild_id = ? AND user_id = ?`+s.forUpdate(), guildID, userID).Scan(&n); err != nil {
		return MemberWithRank{}, err
	}
	if n > 0 {
		return MemberWithRank{}, ErrAlreadyInClan
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM members WHERE clan_id = ?`+s.forUpdate(), clanID).Scan(&count); err != nil {
		return MemberWithRank{}, err
	}
	if max > 0 && count >= max {
		return MemberWithRank{}, ErrClanFull
	}
	rk, err := lowestRank(ctx, tx, clanID)
	if err != nil {
		return MemberWithRank{}, err
	}
	joined := now()
	if _, err := tx.ExecContext(ctx, `INSERT INTO members (guild_id, user_id, clan_id, rank_id, joined_at) VALUES (?, ?, ?, ?, ?)`,
		guildID, userID, clanID, rk.ID, joined); err != nil {
		return MemberWithRank{}, err
	}
	if err := cancelPendingFor(ctx, tx, guildID, userID); err != nil {
		return MemberWithRank{}, err
	}
	return MemberWithRank{
		Member: Member{GuildID: guildID, UserID: userID, ClanID: clanID, RankID: rk.ID, JoinedAt: time.Unix(joined, 0)},
		Rank:   rk,
	}, nil
}

// cancelPendingFor cancels open applications and invites of a user who just joined a clan.
func cancelPendingFor(ctx context.Context, tx *sql.Tx, guildID, userID snowflake.ID) error {
	if _, err := tx.ExecContext(ctx, `UPDATE applications SET status = 'cancelled', reviewed_at = ? WHERE guild_id = ? AND user_id = ? AND status = 'pending'`,
		now(), guildID, userID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE invites SET status = 'cancelled' WHERE guild_id = ? AND user_id = ? AND status = 'pending'`, guildID, userID)
	return err
}

// AddMember adds a user to a clan with the entry rank.
func (s *Store) AddMember(ctx context.Context, guildID snowflake.ID, clanID int64, userID snowflake.ID) (MemberWithRank, error) {
	var m MemberWithRank
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		m, err = s.addMemberTx(ctx, tx, guildID, clanID, userID)
		return err
	})
	if err != nil {
		return m, err
	}
	s.setClanOf(guildID, userID, clanID)
	return m, nil
}

// RemoveMember removes a user from their clan. The caller must make sure the user is not the leader
// (or call ReplaceLeader afterwards).
func (s *Store) RemoveMember(ctx context.Context, guildID, userID snowflake.ID) (MemberWithRank, error) {
	m, err := s.Member(ctx, guildID, userID)
	if err != nil {
		return m, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM members WHERE guild_id = ? AND user_id = ?`, guildID, userID); err != nil {
		return m, err
	}
	s.setClanOf(guildID, userID, 0)
	return m, nil
}

// SetMemberRank changes the rank of a member. The leader rank cannot be given this way.
func (s *Store) SetMemberRank(ctx context.Context, guildID, userID snowflake.ID, rankID int64) (old MemberWithRank, newRank Rank, err error) {
	old, err = s.Member(ctx, guildID, userID)
	if err != nil {
		return
	}
	newRank, err = s.Rank(ctx, rankID)
	if err != nil {
		return
	}
	if newRank.ClanID != old.ClanID {
		err = ErrInvalidArgument
		return
	}
	if newRank.IsLeader || old.Rank.IsLeader {
		err = ErrLeaderRank
		return
	}
	_, err = s.db.ExecContext(ctx, `UPDATE members SET rank_id = ? WHERE guild_id = ? AND user_id = ? AND rank_id = ?`,
		rankID, guildID, userID, old.RankID)
	return
}

// AdjacentRank returns the next rank above (up=true) or below the given level, excluding the leader rank.
func (s *Store) AdjacentRank(ctx context.Context, clanID int64, level int, up bool) (Rank, error) {
	q := `SELECT ` + rankColumns + ` FROM ranks WHERE clan_id = ? AND is_leader = 0 AND level < ? ORDER BY level DESC LIMIT 1`
	if up {
		q = `SELECT ` + rankColumns + ` FROM ranks WHERE clan_id = ? AND is_leader = 0 AND level > ? ORDER BY level ASC LIMIT 1`
	}
	return scanRank(s.db.QueryRowContext(ctx, q, clanID, level))
}

// LeadershipChange describes the result of a leader change.
type LeadershipChange struct {
	OldLeader     snowflake.ID
	OldLeaderRank Rank // rank the old leader received (zero if they left)
	NewLeader     snowflake.ID
	PrevRank      Rank // rank the new leader had before
	LeaderRank    Rank
}

// TransferLeadership makes newLeader (who must be a member) the leader. The old leader, if still a
// member, gets the most senior non-leader rank.
func (s *Store) TransferLeadership(ctx context.Context, clanID int64, newLeader snowflake.ID) (LeadershipChange, error) {
	var ch LeadershipChange
	c, err := s.Clan(ctx, clanID)
	if err != nil {
		return ch, err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		lr, err := leaderRank(ctx, tx, clanID)
		if err != nil {
			return err
		}
		ch.LeaderRank = lr
		target, err := scanMemberRank(tx.QueryRowContext(ctx, memberRankSelect+` WHERE m.guild_id = ? AND m.user_id = ?`, c.GuildID, newLeader))
		if err != nil {
			return err
		}
		if target.ClanID != clanID {
			return ErrNotFound
		}
		if target.Rank.IsLeader {
			return ErrAlreadyHandled
		}
		ch.PrevRank = target.Rank
		ch.NewLeader = newLeader
		ch.OldLeader = c.LeaderID

		if c.LeaderID != 0 {
			second, err := scanRank(tx.QueryRowContext(ctx, `SELECT `+rankColumns+` FROM ranks WHERE clan_id = ? AND is_leader = 0 ORDER BY level DESC LIMIT 1`, clanID))
			if err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, `UPDATE members SET rank_id = ? WHERE clan_id = ? AND user_id = ?`, second.ID, clanID, c.LeaderID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				ch.OldLeaderRank = second
			}
		}
		// Any stray holders of the leader rank (should not exist) are demoted too.
		if _, err := tx.ExecContext(ctx, `UPDATE members SET rank_id = (SELECT id FROM ranks WHERE clan_id = ? AND is_leader = 0 ORDER BY level DESC LIMIT 1)
			WHERE clan_id = ? AND rank_id = ? AND user_id <> ?`, clanID, clanID, lr.ID, newLeader); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE members SET rank_id = ? WHERE clan_id = ? AND user_id = ?`, lr.ID, clanID, newLeader); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE clans SET leader_id = ? WHERE id = ?`, newLeader, clanID)
		return err
	})
	if err != nil {
		return ch, err
	}
	s.invalidateClan(clanID)
	return ch, nil
}

// SuccessorCandidate returns the most senior (then longest serving) non-leader member of a clan.
func (s *Store) SuccessorCandidate(ctx context.Context, clanID int64) (MemberWithRank, error) {
	return scanMemberRank(s.db.QueryRowContext(ctx, memberRankSelect+` WHERE m.clan_id = ? AND r.is_leader = 0
		ORDER BY r.level DESC, m.joined_at ASC LIMIT 1`, clanID))
}

// ClearLeader marks a clan as leaderless (when the leader left and nobody is left to succeed).
func (s *Store) ClearLeader(ctx context.Context, clanID int64) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE clans SET leader_id = 0 WHERE id = ?`, clanID); err != nil {
		return err
	}
	s.invalidateClan(clanID)
	return nil
}

// ClansWithoutLeader lists clans whose leader left.
func (s *Store) ClansWithoutLeader(ctx context.Context, guildID snowflake.ID) ([]Clan, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+clanColumns+` FROM clans WHERE guild_id = ? AND leader_id = 0`, guildID)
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
