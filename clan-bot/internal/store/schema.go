package store

import (
	"context"
	"fmt"
)

// migrations are applied in order; PRAGMA user_version tracks the last applied index.
// Never edit an existing migration — append a new one.
var migrations = []string{
	// 1: initial schema
	`
CREATE TABLE settings (
	guild_id            INTEGER PRIMARY KEY,
	manager_role_id     INTEGER NOT NULL DEFAULT 0,
	log_channel_id      INTEGER NOT NULL DEFAULT 0,
	apps_channel_id     INTEGER NOT NULL DEFAULT 0,
	lb_channel_id       INTEGER NOT NULL DEFAULT 0,
	lb_message_id       INTEGER NOT NULL DEFAULT 0,
	msg_points          INTEGER NOT NULL DEFAULT 1,
	msg_cooldown        INTEGER NOT NULL DEFAULT 15,
	msg_min_length      INTEGER NOT NULL DEFAULT 3,
	voice_points        INTEGER NOT NULL DEFAULT 1,
	voice_min_users     INTEGER NOT NULL DEFAULT 2,
	default_max_members INTEGER NOT NULL DEFAULT 30,
	direct_add          INTEGER NOT NULL DEFAULT 0,
	reapply_hours       INTEGER NOT NULL DEFAULT 24,
	ignored_channels    TEXT    NOT NULL DEFAULT ''
);

CREATE TABLE clans (
	id              INTEGER PRIMARY KEY AUTOINCREMENT,
	guild_id        INTEGER NOT NULL,
	name            TEXT    NOT NULL COLLATE NOCASE,
	tag             TEXT    NOT NULL COLLATE NOCASE,
	description     TEXT    NOT NULL DEFAULT '',
	color           INTEGER NOT NULL DEFAULT 0,
	icon_url        TEXT    NOT NULL DEFAULT '',
	banner_url      TEXT    NOT NULL DEFAULT '',
	leader_id       INTEGER NOT NULL DEFAULT 0,
	role_id         INTEGER NOT NULL DEFAULT 0,
	apps_channel_id INTEGER NOT NULL DEFAULT 0,
	recruiting      INTEGER NOT NULL DEFAULT 1,
	max_members     INTEGER NOT NULL DEFAULT 30,
	questions       TEXT    NOT NULL DEFAULT '[]',
	created_by      INTEGER NOT NULL DEFAULT 0,
	created_at      INTEGER NOT NULL,
	UNIQUE (guild_id, name),
	UNIQUE (guild_id, tag)
);

CREATE TABLE ranks (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	clan_id    INTEGER NOT NULL REFERENCES clans(id) ON DELETE CASCADE,
	name       TEXT    NOT NULL,
	emoji      TEXT    NOT NULL DEFAULT '',
	level      INTEGER NOT NULL,
	role_id    INTEGER NOT NULL DEFAULT 0,
	perms      INTEGER NOT NULL DEFAULT 0,
	min_points INTEGER NOT NULL DEFAULT 0,
	is_leader  INTEGER NOT NULL DEFAULT 0,
	UNIQUE (clan_id, level)
);

CREATE TABLE members (
	guild_id  INTEGER NOT NULL,
	user_id   INTEGER NOT NULL,
	clan_id   INTEGER NOT NULL REFERENCES clans(id) ON DELETE CASCADE,
	rank_id   INTEGER NOT NULL REFERENCES ranks(id),
	joined_at INTEGER NOT NULL,
	PRIMARY KEY (guild_id, user_id)
);
CREATE INDEX members_clan ON members (clan_id);

CREATE TABLE applications (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	guild_id    INTEGER NOT NULL,
	clan_id     INTEGER NOT NULL REFERENCES clans(id) ON DELETE CASCADE,
	user_id     INTEGER NOT NULL,
	answers     TEXT    NOT NULL DEFAULT '[]',
	status      TEXT    NOT NULL DEFAULT 'pending',
	reviewer_id INTEGER NOT NULL DEFAULT 0,
	reason      TEXT    NOT NULL DEFAULT '',
	channel_id  INTEGER NOT NULL DEFAULT 0,
	message_id  INTEGER NOT NULL DEFAULT 0,
	created_at  INTEGER NOT NULL,
	reviewed_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX applications_clan ON applications (clan_id, status);
CREATE INDEX applications_user ON applications (guild_id, user_id, status);

CREATE TABLE invites (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	guild_id   INTEGER NOT NULL,
	clan_id    INTEGER NOT NULL REFERENCES clans(id) ON DELETE CASCADE,
	user_id    INTEGER NOT NULL,
	inviter_id INTEGER NOT NULL,
	status     TEXT    NOT NULL DEFAULT 'pending',
	created_at INTEGER NOT NULL
);
CREATE INDEX invites_user ON invites (guild_id, user_id, status);

CREATE TABLE activity (
	guild_id      INTEGER NOT NULL,
	user_id       INTEGER NOT NULL,
	day           INTEGER NOT NULL,
	clan_id       INTEGER NOT NULL DEFAULT 0,
	messages      INTEGER NOT NULL DEFAULT 0,
	voice_minutes INTEGER NOT NULL DEFAULT 0,
	points        INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (guild_id, user_id, day, clan_id)
);
CREATE INDEX activity_clan ON activity (guild_id, clan_id, day);
CREATE INDEX activity_day ON activity (guild_id, day);

CREATE TABLE adjustments (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	guild_id   INTEGER NOT NULL,
	clan_id    INTEGER NOT NULL DEFAULT 0,
	user_id    INTEGER NOT NULL DEFAULT 0,
	amount     INTEGER NOT NULL,
	reason     TEXT    NOT NULL DEFAULT '',
	by_id      INTEGER NOT NULL DEFAULT 0,
	day        INTEGER NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX adjustments_clan ON adjustments (guild_id, clan_id, day);
CREATE INDEX adjustments_user ON adjustments (guild_id, user_id, day);

CREATE TABLE clan_log (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	guild_id   INTEGER NOT NULL,
	clan_id    INTEGER NOT NULL,
	actor_id   INTEGER NOT NULL DEFAULT 0,
	target_id  INTEGER NOT NULL DEFAULT 0,
	action     TEXT    NOT NULL,
	details    TEXT    NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
CREATE INDEX clan_log_clan ON clan_log (clan_id, id);
`,
}

func (s *Store) migrate(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
