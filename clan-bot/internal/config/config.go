// Package config loads the bot configuration from the environment (and an optional .env file).
package config

import (
	"bufio"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/disgoorg/snowflake/v2"
)

// Config is the runtime configuration.
type Config struct {
	Token        string
	GuildIDs     []snowflake.ID // guilds to sync commands to instantly (empty = global)
	SyncCommands bool
	// MessageContent requests the privileged Message Content intent (minimum length anti-spam rule).
	MessageContent bool
	// DatabaseURL is the MySQL connection URL (mysql://user:password@host:3306/dbname).
	DatabaseURL string
	Timezone    string
	LogLevel    slog.Level
}

// Load reads .env (if present, without overriding real env vars) and the environment.
func Load() (Config, error) {
	loadDotEnv(".env")
	cfg := Config{
		Token:          strings.TrimSpace(os.Getenv("DISCORD_TOKEN")),
		SyncCommands:   getBool("SYNC_COMMANDS", true),
		MessageContent: getBool("MESSAGE_CONTENT_INTENT", true),
		DatabaseURL:    strings.TrimSpace(os.Getenv("DATABASE_URL")),
		Timezone:       getString("TIMEZONE", "Asia/Riyadh"),
		LogLevel:       slog.LevelInfo,
	}
	cfg.Token = strings.TrimPrefix(cfg.Token, "Bot ")
	if cfg.Token == "" {
		return cfg, errors.New("DISCORD_TOKEN is not set (copy .env.example to .env and fill it)")
	}
	if cfg.DatabaseURL == "" {
		return cfg, errors.New("DATABASE_URL is not set — put your MySQL connection there, e.g. mysql://user:password@host:3306/clanbot")
	}
	for _, part := range strings.Split(os.Getenv("GUILD_IDS"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := snowflake.Parse(part)
		if err != nil {
			return cfg, fmt.Errorf("GUILD_IDS: invalid id %q", part)
		}
		cfg.GuildIDs = append(cfg.GuildIDs, id)
	}
	switch strings.ToLower(os.Getenv("LOG_LEVEL")) {
	case "debug":
		cfg.LogLevel = slog.LevelDebug
	case "warn":
		cfg.LogLevel = slog.LevelWarn
	case "error":
		cfg.LogLevel = slog.LevelError
	}
	return cfg, nil
}

func getString(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func getBool(key string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return def
}

// loadDotEnv sets KEY=VALUE pairs from a file for keys not already in the environment.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		if _, exists := os.LookupEnv(k); !exists {
			_ = os.Setenv(k, v)
		}
	}
}
