package store

import (
	"context"
	"fmt"
	"strings"
)

// migration is one schema step, written for each dialect.
// Never edit an applied migration — append a new one.
type migration struct {
	mysql  []string
	sqlite []string
}

const mysqlTable = ` ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_520_ci`

var migrations = []migration{
	{ // 1: initial schema
		mysql: []string{
			`CREATE TABLE settings (
				guild_id            BIGINT       NOT NULL PRIMARY KEY,
				manager_role_id     BIGINT       NOT NULL DEFAULT 0,
				log_channel_id      BIGINT       NOT NULL DEFAULT 0,
				apps_channel_id     BIGINT       NOT NULL DEFAULT 0,
				lb_channel_id       BIGINT       NOT NULL DEFAULT 0,
				lb_message_id       BIGINT       NOT NULL DEFAULT 0,
				msg_points          INT          NOT NULL DEFAULT 1,
				msg_cooldown        INT          NOT NULL DEFAULT 15,
				msg_min_length      INT          NOT NULL DEFAULT 3,
				voice_points        INT          NOT NULL DEFAULT 1,
				voice_min_users     INT          NOT NULL DEFAULT 2,
				default_max_members INT          NOT NULL DEFAULT 30,
				direct_add          TINYINT      NOT NULL DEFAULT 0,
				reapply_hours       INT          NOT NULL DEFAULT 24,
				ignored_channels    VARCHAR(1000) NOT NULL DEFAULT ''
			)` + mysqlTable,
			`CREATE TABLE clans (
				id              BIGINT        NOT NULL AUTO_INCREMENT PRIMARY KEY,
				guild_id        BIGINT        NOT NULL,
				name            VARCHAR(64)   NOT NULL,
				tag             VARCHAR(16)   NOT NULL,
				description     VARCHAR(1000) NOT NULL DEFAULT '',
				color           INT           NOT NULL DEFAULT 0,
				icon_url        VARCHAR(600)  NOT NULL DEFAULT '',
				banner_url      VARCHAR(600)  NOT NULL DEFAULT '',
				leader_id       BIGINT        NOT NULL DEFAULT 0,
				role_id         BIGINT        NOT NULL DEFAULT 0,
				apps_channel_id BIGINT        NOT NULL DEFAULT 0,
				recruiting      TINYINT       NOT NULL DEFAULT 1,
				max_members     INT           NOT NULL DEFAULT 30,
				questions       VARCHAR(2000) NOT NULL DEFAULT '[]',
				created_by      BIGINT        NOT NULL DEFAULT 0,
				created_at      BIGINT        NOT NULL,
				UNIQUE KEY clans_name (guild_id, name),
				UNIQUE KEY clans_tag (guild_id, tag)
			)` + mysqlTable,
			`CREATE TABLE ranks (
				id         BIGINT      NOT NULL AUTO_INCREMENT PRIMARY KEY,
				clan_id    BIGINT      NOT NULL,
				name       VARCHAR(64) NOT NULL,
				emoji      VARCHAR(64) NOT NULL DEFAULT '',
				level      INT         NOT NULL,
				role_id    BIGINT      NOT NULL DEFAULT 0,
				perms      BIGINT      NOT NULL DEFAULT 0,
				min_points INT         NOT NULL DEFAULT 0,
				is_leader  TINYINT     NOT NULL DEFAULT 0,
				UNIQUE KEY ranks_level (clan_id, level),
				CONSTRAINT ranks_clan_fk FOREIGN KEY (clan_id) REFERENCES clans (id) ON DELETE CASCADE
			)` + mysqlTable,
			`CREATE TABLE members (
				guild_id  BIGINT NOT NULL,
				user_id   BIGINT NOT NULL,
				clan_id   BIGINT NOT NULL,
				rank_id   BIGINT NOT NULL,
				joined_at BIGINT NOT NULL,
				PRIMARY KEY (guild_id, user_id),
				KEY members_clan (clan_id),
				CONSTRAINT members_clan_fk FOREIGN KEY (clan_id) REFERENCES clans (id) ON DELETE CASCADE,
				CONSTRAINT members_rank_fk FOREIGN KEY (rank_id) REFERENCES ranks (id)
			)` + mysqlTable,
			`CREATE TABLE applications (
				id          BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY,
				guild_id    BIGINT       NOT NULL,
				clan_id     BIGINT       NOT NULL,
				user_id     BIGINT       NOT NULL,
				answers     TEXT         NOT NULL,
				status      VARCHAR(16)  NOT NULL DEFAULT 'pending',
				reviewer_id BIGINT       NOT NULL DEFAULT 0,
				reason      VARCHAR(500) NOT NULL DEFAULT '',
				channel_id  BIGINT       NOT NULL DEFAULT 0,
				message_id  BIGINT       NOT NULL DEFAULT 0,
				created_at  BIGINT       NOT NULL,
				reviewed_at BIGINT       NOT NULL DEFAULT 0,
				KEY applications_clan (clan_id, status),
				KEY applications_user (guild_id, user_id, status),
				CONSTRAINT applications_clan_fk FOREIGN KEY (clan_id) REFERENCES clans (id) ON DELETE CASCADE
			)` + mysqlTable,
			`CREATE TABLE invites (
				id         BIGINT      NOT NULL AUTO_INCREMENT PRIMARY KEY,
				guild_id   BIGINT      NOT NULL,
				clan_id    BIGINT      NOT NULL,
				user_id    BIGINT      NOT NULL,
				inviter_id BIGINT      NOT NULL,
				status     VARCHAR(16) NOT NULL DEFAULT 'pending',
				created_at BIGINT      NOT NULL,
				KEY invites_user (guild_id, user_id, status),
				CONSTRAINT invites_clan_fk FOREIGN KEY (clan_id) REFERENCES clans (id) ON DELETE CASCADE
			)` + mysqlTable,
			`CREATE TABLE activity (
				guild_id      BIGINT NOT NULL,
				user_id       BIGINT NOT NULL,
				day           BIGINT NOT NULL,
				clan_id       BIGINT NOT NULL DEFAULT 0,
				messages      INT    NOT NULL DEFAULT 0,
				voice_minutes INT    NOT NULL DEFAULT 0,
				points        INT    NOT NULL DEFAULT 0,
				PRIMARY KEY (guild_id, user_id, day, clan_id),
				KEY activity_clan (guild_id, clan_id, day),
				KEY activity_day (guild_id, day)
			)` + mysqlTable,
			`CREATE TABLE adjustments (
				id         BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY,
				guild_id   BIGINT       NOT NULL,
				clan_id    BIGINT       NOT NULL DEFAULT 0,
				user_id    BIGINT       NOT NULL DEFAULT 0,
				amount     INT          NOT NULL,
				reason     VARCHAR(500) NOT NULL DEFAULT '',
				by_id      BIGINT       NOT NULL DEFAULT 0,
				day        BIGINT       NOT NULL,
				created_at BIGINT       NOT NULL,
				KEY adjustments_clan (guild_id, clan_id, day),
				KEY adjustments_user (guild_id, user_id, day)
			)` + mysqlTable,
			`CREATE TABLE clan_log (
				id         BIGINT        NOT NULL AUTO_INCREMENT PRIMARY KEY,
				guild_id   BIGINT        NOT NULL,
				clan_id    BIGINT        NOT NULL,
				actor_id   BIGINT        NOT NULL DEFAULT 0,
				target_id  BIGINT        NOT NULL DEFAULT 0,
				action     VARCHAR(32)   NOT NULL,
				details    VARCHAR(1000) NOT NULL DEFAULT '',
				created_at BIGINT        NOT NULL,
				KEY clan_log_clan (clan_id, id)
			)` + mysqlTable,
		},
		sqlite: []string{
			`CREATE TABLE settings (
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
			)`,
			`CREATE TABLE clans (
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
			)`,
			`CREATE TABLE ranks (
				id         INTEGER PRIMARY KEY AUTOINCREMENT,
				clan_id    INTEGER NOT NULL,
				name       TEXT    NOT NULL COLLATE NOCASE,
				emoji      TEXT    NOT NULL DEFAULT '',
				level      INTEGER NOT NULL,
				role_id    INTEGER NOT NULL DEFAULT 0,
				perms      INTEGER NOT NULL DEFAULT 0,
				min_points INTEGER NOT NULL DEFAULT 0,
				is_leader  INTEGER NOT NULL DEFAULT 0,
				UNIQUE (clan_id, level),
				FOREIGN KEY (clan_id) REFERENCES clans (id) ON DELETE CASCADE
			)`,
			`CREATE TABLE members (
				guild_id  INTEGER NOT NULL,
				user_id   INTEGER NOT NULL,
				clan_id   INTEGER NOT NULL,
				rank_id   INTEGER NOT NULL,
				joined_at INTEGER NOT NULL,
				PRIMARY KEY (guild_id, user_id),
				FOREIGN KEY (clan_id) REFERENCES clans (id) ON DELETE CASCADE,
				FOREIGN KEY (rank_id) REFERENCES ranks (id)
			)`,
			`CREATE INDEX members_clan ON members (clan_id)`,
			`CREATE TABLE applications (
				id          INTEGER PRIMARY KEY AUTOINCREMENT,
				guild_id    INTEGER NOT NULL,
				clan_id     INTEGER NOT NULL,
				user_id     INTEGER NOT NULL,
				answers     TEXT    NOT NULL,
				status      TEXT    NOT NULL DEFAULT 'pending',
				reviewer_id INTEGER NOT NULL DEFAULT 0,
				reason      TEXT    NOT NULL DEFAULT '',
				channel_id  INTEGER NOT NULL DEFAULT 0,
				message_id  INTEGER NOT NULL DEFAULT 0,
				created_at  INTEGER NOT NULL,
				reviewed_at INTEGER NOT NULL DEFAULT 0,
				FOREIGN KEY (clan_id) REFERENCES clans (id) ON DELETE CASCADE
			)`,
			`CREATE INDEX applications_clan ON applications (clan_id, status)`,
			`CREATE INDEX applications_user ON applications (guild_id, user_id, status)`,
			`CREATE TABLE invites (
				id         INTEGER PRIMARY KEY AUTOINCREMENT,
				guild_id   INTEGER NOT NULL,
				clan_id    INTEGER NOT NULL,
				user_id    INTEGER NOT NULL,
				inviter_id INTEGER NOT NULL,
				status     TEXT    NOT NULL DEFAULT 'pending',
				created_at INTEGER NOT NULL,
				FOREIGN KEY (clan_id) REFERENCES clans (id) ON DELETE CASCADE
			)`,
			`CREATE INDEX invites_user ON invites (guild_id, user_id, status)`,
			`CREATE TABLE activity (
				guild_id      INTEGER NOT NULL,
				user_id       INTEGER NOT NULL,
				day           INTEGER NOT NULL,
				clan_id       INTEGER NOT NULL DEFAULT 0,
				messages      INTEGER NOT NULL DEFAULT 0,
				voice_minutes INTEGER NOT NULL DEFAULT 0,
				points        INTEGER NOT NULL DEFAULT 0,
				PRIMARY KEY (guild_id, user_id, day, clan_id)
			)`,
			`CREATE INDEX activity_clan ON activity (guild_id, clan_id, day)`,
			`CREATE INDEX activity_day ON activity (guild_id, day)`,
			`CREATE TABLE adjustments (
				id         INTEGER PRIMARY KEY AUTOINCREMENT,
				guild_id   INTEGER NOT NULL,
				clan_id    INTEGER NOT NULL DEFAULT 0,
				user_id    INTEGER NOT NULL DEFAULT 0,
				amount     INTEGER NOT NULL,
				reason     TEXT    NOT NULL DEFAULT '',
				by_id      INTEGER NOT NULL DEFAULT 0,
				day        INTEGER NOT NULL,
				created_at INTEGER NOT NULL
			)`,
			`CREATE INDEX adjustments_clan ON adjustments (guild_id, clan_id, day)`,
			`CREATE INDEX adjustments_user ON adjustments (guild_id, user_id, day)`,
			`CREATE TABLE clan_log (
				id         INTEGER PRIMARY KEY AUTOINCREMENT,
				guild_id   INTEGER NOT NULL,
				clan_id    INTEGER NOT NULL,
				actor_id   INTEGER NOT NULL DEFAULT 0,
				target_id  INTEGER NOT NULL DEFAULT 0,
				action     TEXT    NOT NULL,
				details    TEXT    NOT NULL DEFAULT '',
				created_at INTEGER NOT NULL
			)`,
			`CREATE INDEX clan_log_clan ON clan_log (clan_id, id)`,
		},
	},
}

func (s *Store) migrate(ctx context.Context) error {
	create := `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER NOT NULL PRIMARY KEY, applied_at BIGINT NOT NULL)`
	if s.dialect == MySQL {
		create += mysqlTable
	}
	if _, err := s.db.ExecContext(ctx, create); err != nil {
		return err
	}
	var version int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		stmts := migrations[i].mysql
		if s.dialect == SQLite {
			stmts = migrations[i].sqlite
		}
		// MySQL commits DDL implicitly, so each statement is applied on its own; a partially applied
		// migration is re-run safely because "already exists" errors are skipped.
		for _, stmt := range stmts {
			if _, err := s.db.ExecContext(ctx, stmt); err != nil && !alreadyExists(err) {
				return fmt.Errorf("migration %d: %w", i+1, err)
			}
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, i+1, now()); err != nil {
			return err
		}
	}
	return nil
}

func alreadyExists(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "already exists") || strings.Contains(msg, "duplicate key name")
}
