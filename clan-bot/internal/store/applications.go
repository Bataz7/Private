package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

// Application statuses.
const (
	StatusPending   = "pending"
	StatusAccepted  = "accepted"
	StatusRejected  = "rejected"
	StatusCancelled = "cancelled"
	StatusExpired   = "expired"
)

// Answer is one question/answer pair of an application.
type Answer struct {
	Question string `json:"q"`
	Answer   string `json:"a"`
}

// Application is a request to join a clan.
type Application struct {
	ID         int64
	GuildID    snowflake.ID
	ClanID     int64
	UserID     snowflake.ID
	Answers    []Answer
	Status     string
	ReviewerID snowflake.ID
	Reason     string
	ChannelID  snowflake.ID
	MessageID  snowflake.ID
	CreatedAt  time.Time
	ReviewedAt time.Time
}

const appColumns = `id, guild_id, clan_id, user_id, answers, status, reviewer_id, reason, channel_id, message_id, created_at, reviewed_at`

func scanApp(r scanner) (Application, error) {
	var a Application
	var answers string
	var created, reviewed int64
	err := r.Scan(&a.ID, &a.GuildID, &a.ClanID, &a.UserID, &answers, &a.Status, &a.ReviewerID, &a.Reason,
		&a.ChannelID, &a.MessageID, &created, &reviewed)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return a, ErrNotFound
		}
		return a, err
	}
	_ = json.Unmarshal([]byte(answers), &a.Answers)
	a.CreatedAt = time.Unix(created, 0)
	if reviewed > 0 {
		a.ReviewedAt = time.Unix(reviewed, 0)
	}
	return a, nil
}

// CreateApplication stores a new pending application. A user may only have one pending
// application per clan.
func (s *Store) CreateApplication(ctx context.Context, a Application) (Application, error) {
	b, _ := json.Marshal(a.Answers)
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM applications WHERE guild_id = ? AND user_id = ? AND clan_id = ? AND status = 'pending'`,
			a.GuildID, a.UserID, a.ClanID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrPendingExists
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM members WHERE guild_id = ? AND user_id = ?`, a.GuildID, a.UserID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrAlreadyInClan
		}
		created := now()
		res, err := tx.ExecContext(ctx, `INSERT INTO applications (guild_id, clan_id, user_id, answers, status, created_at) VALUES (?, ?, ?, ?, 'pending', ?)`,
			a.GuildID, a.ClanID, a.UserID, string(b), created)
		if err != nil {
			return err
		}
		a.ID, _ = res.LastInsertId()
		a.Status = StatusPending
		a.CreatedAt = time.Unix(created, 0)
		return nil
	})
	return a, err
}

// Application returns an application by id.
func (s *Store) Application(ctx context.Context, id int64) (Application, error) {
	return scanApp(s.db.QueryRowContext(ctx, `SELECT `+appColumns+` FROM applications WHERE id = ?`, id))
}

// SetApplicationMessage records where the review message of an application lives.
func (s *Store) SetApplicationMessage(ctx context.Context, id int64, channelID, messageID snowflake.ID) error {
	_, err := s.db.ExecContext(ctx, `UPDATE applications SET channel_id = ?, message_id = ? WHERE id = ?`, channelID, messageID, id)
	return err
}

// LastRejection returns when the user's last rejected application to this clan was reviewed.
func (s *Store) LastRejection(ctx context.Context, guildID, userID snowflake.ID, clanID int64) (time.Time, error) {
	var t sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(reviewed_at) FROM applications WHERE guild_id = ? AND user_id = ? AND clan_id = ? AND status = 'rejected'`,
		guildID, userID, clanID).Scan(&t)
	if err != nil || !t.Valid || t.Int64 == 0 {
		return time.Time{}, err
	}
	return time.Unix(t.Int64, 0), nil
}

// PendingApplications lists the pending applications of a clan (oldest first).
func (s *Store) PendingApplications(ctx context.Context, clanID int64) ([]Application, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+appColumns+` FROM applications WHERE clan_id = ? AND status = 'pending' ORDER BY id`, clanID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Application
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// RejectApplication marks a pending application as rejected (or cancelled by the applicant).
func (s *Store) RejectApplication(ctx context.Context, id int64, reviewer snowflake.ID, reason string, status string) (Application, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE applications SET status = ?, reviewer_id = ?, reason = ?, reviewed_at = ? WHERE id = ? AND status = 'pending'`,
		status, reviewer, clip(reason, 500), now(), id)
	if err != nil {
		return Application{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		a, err := s.Application(ctx, id)
		if err != nil {
			return a, err
		}
		return a, ErrAlreadyHandled
	}
	return s.Application(ctx, id)
}

// AcceptApplication atomically accepts a pending application and adds the applicant to the clan.
// If the applicant cannot join (already in a clan, clan full) the application stays pending.
func (s *Store) AcceptApplication(ctx context.Context, id int64, reviewer snowflake.ID) (Application, MemberWithRank, error) {
	var m MemberWithRank
	a, err := s.Application(ctx, id)
	if err != nil {
		return a, m, err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE applications SET status = 'accepted', reviewer_id = ?, reviewed_at = ? WHERE id = ? AND status = 'pending'`,
			reviewer, now(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrAlreadyHandled
		}
		m, err = s.addMemberTx(ctx, tx, a.GuildID, a.ClanID, a.UserID)
		return err
	})
	if err != nil {
		if errors.Is(err, ErrAlreadyHandled) {
			a, _ = s.Application(ctx, id)
		}
		return a, m, err
	}
	s.setClanOf(a.GuildID, a.UserID, a.ClanID)
	a, err = s.Application(ctx, id)
	return a, m, err
}

// Invite is a clan invitation sent by a clan officer to a user.
type Invite struct {
	ID        int64
	GuildID   snowflake.ID
	ClanID    int64
	UserID    snowflake.ID
	InviterID snowflake.ID
	Status    string
	CreatedAt time.Time
}

// InviteTTL is how long an invitation stays valid.
const InviteTTL = 24 * time.Hour

// CreateInvite stores a pending invitation (one pending invite per user per clan).
func (s *Store) CreateInvite(ctx context.Context, guildID snowflake.ID, clanID int64, userID, inviterID snowflake.ID) (Invite, error) {
	inv := Invite{GuildID: guildID, ClanID: clanID, UserID: userID, InviterID: inviterID, Status: StatusPending}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE invites SET status = 'expired' WHERE guild_id = ? AND user_id = ? AND clan_id = ? AND status = 'pending'`,
			guildID, userID, clanID); err != nil {
			return err
		}
		created := now()
		res, err := tx.ExecContext(ctx, `INSERT INTO invites (guild_id, clan_id, user_id, inviter_id, status, created_at) VALUES (?, ?, ?, ?, 'pending', ?)`,
			guildID, clanID, userID, inviterID, created)
		if err != nil {
			return err
		}
		inv.ID, _ = res.LastInsertId()
		inv.CreatedAt = time.Unix(created, 0)
		return nil
	})
	return inv, err
}

// Invite returns an invitation by id.
func (s *Store) Invite(ctx context.Context, id int64) (Invite, error) {
	var inv Invite
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT id, guild_id, clan_id, user_id, inviter_id, status, created_at FROM invites WHERE id = ?`, id).
		Scan(&inv.ID, &inv.GuildID, &inv.ClanID, &inv.UserID, &inv.InviterID, &inv.Status, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return inv, ErrNotFound
	}
	inv.CreatedAt = time.Unix(created, 0)
	return inv, err
}

// DeclineInvite marks a pending invitation as declined.
func (s *Store) DeclineInvite(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE invites SET status = 'rejected' WHERE id = ? AND status = 'pending'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAlreadyHandled
	}
	return nil
}

// AcceptInvite atomically accepts a pending, non expired invitation and adds the user to the clan.
func (s *Store) AcceptInvite(ctx context.Context, id int64) (Invite, MemberWithRank, error) {
	var m MemberWithRank
	inv, err := s.Invite(ctx, id)
	if err != nil {
		return inv, m, err
	}
	if inv.Status == StatusPending && time.Since(inv.CreatedAt) > InviteTTL {
		_, _ = s.db.ExecContext(ctx, `UPDATE invites SET status = 'expired' WHERE id = ? AND status = 'pending'`, id)
		inv.Status = StatusExpired
	}
	if inv.Status != StatusPending {
		return inv, m, ErrAlreadyHandled
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE invites SET status = 'accepted' WHERE id = ? AND status = 'pending'`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrAlreadyHandled
		}
		m, err = s.addMemberTx(ctx, tx, inv.GuildID, inv.ClanID, inv.UserID)
		return err
	})
	if err != nil {
		return inv, m, err
	}
	s.setClanOf(inv.GuildID, inv.UserID, inv.ClanID)
	inv.Status = StatusAccepted
	return inv, m, nil
}

// UserPendingApplications lists the pending applications of a user.
func (s *Store) UserPendingApplications(ctx context.Context, guildID, userID snowflake.ID) ([]Application, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+appColumns+` FROM applications WHERE guild_id = ? AND user_id = ? AND status = 'pending' ORDER BY id`, guildID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Application
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
