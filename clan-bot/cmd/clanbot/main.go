// Command clanbot runs the Discord clan bot.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // embed timezone data so TIMEZONE works on minimal images

	"github.com/disgoorg/disgo"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/rest"

	clanbot "clanbot/internal/bot"
	"clanbot/internal/config"
	"clanbot/internal/store"
	"clanbot/internal/tracker"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", slog.Any("err", err))
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)
	logger.Info("starting clan bot", slog.String("disgo", disgo.Version))

	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DatabaseURL, loc)
	if err != nil {
		return err
	}
	defer st.Close()
	if st.Dialect() == store.SQLite {
		logger.Warn("using SQLite: data is stored in a file on this machine's disk — use a mysql:// DATABASE_URL in production")
	} else {
		logger.Info("connected to MySQL")
	}

	tr := tracker.New(st, logger)
	tr.CheckLength = cfg.MessageContent
	intents := []gateway.Intents{
		gateway.IntentGuilds,
		gateway.IntentGuildMembers,     // privileged: member leave events + member cache
		gateway.IntentGuildMessages,    // message activity
		gateway.IntentGuildVoiceStates, // voice activity
	}
	if cfg.MessageContent {
		intents = append(intents, gateway.IntentMessageContent) // privileged: minimum message length rule
	}
	b := clanbot.New(st, tr, logger)
	router := b.Router()

	client, err := disgo.New(cfg.Token,
		bot.WithLogger(logger),
		bot.WithGatewayConfigOpts(
			gateway.WithIntents(intents...),
			gateway.WithPresenceOpts(gateway.WithWatchingActivity("تفاعل الكلانات 🏆")),
		),
		bot.WithCacheConfigOpts(cache.WithCaches(
			cache.FlagGuilds, cache.FlagMembers, cache.FlagRoles, cache.FlagChannels, cache.FlagVoiceStates,
		)),
		bot.WithEventManagerConfigOpts(bot.WithAsyncEventsEnabled()),
		bot.WithRestConfigOpts(rest.WithDefaultAllowedMentions(discord.AllowedMentions{Parse: []discord.AllowedMentionType{}})),
		bot.WithEventListeners(router),
		bot.WithEventListeners(b.Listeners()...),
	)
	if err != nil {
		return err
	}
	b.Client = client

	if cfg.SyncCommands {
		if err := handler.SyncCommands(client, clanbot.Commands(), cfg.GuildIDs); err != nil {
			logger.Error("syncing commands failed", slog.Any("err", err))
		} else {
			logger.Info("slash commands synced", slog.Int("guilds", len(cfg.GuildIDs)))
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := client.OpenGateway(ctx); err != nil {
		switch msg := err.Error(); {
		case strings.Contains(msg, "4004"):
			logger.Error("the bot token is invalid — copy it again from the Developer Portal (Bot → Reset Token)")
		case strings.Contains(msg, "4014"):
			logger.Error("privileged intents are disabled — enable SERVER MEMBERS INTENT and MESSAGE CONTENT INTENT in the Developer Portal (Bot page), or set MESSAGE_CONTENT_INTENT=false")
		}
		return err
	}

	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); tr.Run(ctx, 30*time.Second) }()
	go func() { defer wg.Done(); b.RunVoice(ctx) }()
	go func() { defer wg.Done(); b.RunBoards(ctx, 5*time.Minute) }()

	logger.Info("clan bot is running — press Ctrl+C to stop")
	<-ctx.Done()
	logger.Info("shutting down, flushing activity…")
	wg.Wait()

	closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client.Close(closeCtx)
	return nil
}
