package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/batch"
	"github.com/MiragePiyo/lunaria/internal/budget"
	"github.com/MiragePiyo/lunaria/internal/config"
	"github.com/MiragePiyo/lunaria/internal/decide"
	"github.com/MiragePiyo/lunaria/internal/decision"
	"github.com/MiragePiyo/lunaria/internal/discordbot"
	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/memory"
	"github.com/MiragePiyo/lunaria/internal/pipeline"
	"github.com/MiragePiyo/lunaria/internal/presence"
	"github.com/MiragePiyo/lunaria/internal/ratelimit"
	"github.com/MiragePiyo/lunaria/internal/remind"
	"github.com/MiragePiyo/lunaria/internal/render"
	"github.com/MiragePiyo/lunaria/internal/schedule"
	"github.com/MiragePiyo/lunaria/internal/tools"
	"github.com/MiragePiyo/lunaria/prompts"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		slog.Error("timezone", "err", err)
		os.Exit(1)
	}
	set, err := prompts.Load(cfg.PromptsDir)
	if err != nil {
		slog.Error("prompts", "err", err)
		os.Exit(1)
	}
	if cfg.AutoApplyMemory {
		// TODO(phase3): high-confidence candidate auto-apply. MVP never writes memory entries.
		slog.Warn("LUNARIA_AUTO_APPLY_MEMORY is set, but automatic apply is not implemented and stays off")
	}

	var store *memory.Store
	if cfg.SupabaseURL != "" && cfg.SupabaseServiceRoleKey != "" {
		store = &memory.Store{BaseURL: cfg.SupabaseURL, Key: cfg.SupabaseServiceRoleKey}
		store.ExampleMinSim = cfg.ExampleMinSim
	} else {
		slog.Warn("supabase is not configured; replies run without memory")
	}

	var runner *tools.Registry
	if cfg.Tools {
		runner = &tools.Registry{
			Search:    tools.Search{Provider: cfg.SearchProvider, APIKey: cfg.TavilyAPIKey},
			Memory:    store,
			Skills:    set.Skills,
			Weather:   &tools.Weather{},
			RemindCap: cfg.RemindCap,
			Loc:       loc,
		}
		if store != nil {
			runner.Remind = store
			runner.Sched = store
			runner.HomeLoad = store.LoadPlace
			runner.HomeSave = store.SavePlace
		}
	}

	client := &llm.Client{
		BaseURL:         cfg.OpenCodeBaseURL,
		APIKey:          cfg.OpenCodeAPIKey,
		Model:           cfg.Model,
		FallbackBaseURL: cfg.FallbackBaseURL,
		FallbackAPIKey:  cfg.FallbackAPIKey,
		FallbackModel:   cfg.FallbackModel,
		Reasoning:       cfg.EffortReply,
		UserAgent:       cfg.UserAgent,
		Idle:            cfg.IdleTimeout,
	}
	var settings llm.SettingStore
	if store != nil {
		settings = store
	}
	catalog := llm.NewCatalog(client, settings, cfg.Model, cfg.RouterModel, cfg.EffortRouter, cfg.EffortReply, cfg.EffortTools)
	if store != nil {
		lctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		if err := catalog.Load(lctx); err != nil {
			slog.Warn("model settings", "err", err)
		}
		cancel()
	}
	if cfg.LegacyReasoning != "" {
		slog.Warn("OPENCODE_REASONING は使わない。LUNARIA_EFFORT_* を見てください", "value", cfg.LegacyReasoning)
	}
	gate := &llm.UsageGate{URL: llm.UsageURLFor(cfg.OpenCodeBaseURL, cfg.UsageURL), APIKey: cfg.OpenCodeAPIKey, UserAgent: cfg.UserAgent}

	pipe := &pipeline.Pipeline{
		Opt: pipeline.Options{
			Prompts:      set,
			Loc:          loc,
			GapSoft:      cfg.GapSoft,
			GapHard:      cfg.GapHard,
			MaxTokens:    cfg.MaxTokens,
			LongTimeout:  cfg.LongTimeout,
			ThinkTokens:  cfg.ThinkMaxTokens,
			MaxToolLoops: cfg.MaxToolLoops,
			WindowLLM:    cfg.WindowLLM,
			Router:       cfg.Router,
			UsageCutoff:  cfg.UsageCutoffPercent,
		},
		LLM:                  client,
		Tools:                runner,
		RouterFallback:       cfg.RouterFallbackModel,
		RouterFallbackEffort: cfg.RouterFallbackEffort,
		Memory:               store,
		Examples:             store,
		Usage:                gate.Current,
		Limits:               &ratelimit.Limiter{UserCap: cfg.UserDailyCap, GlobalCap: cfg.GlobalDailyCap, Loc: loc},
		Models:               catalog,
		Shot:                 render.New(cfg.CFBRAccountID, cfg.CFBRAPIToken),
		Budget: &budget.Ledger{
			Turn:    cfg.TurnBudgetUSD,
			Think:   cfg.ThinkBudgetUSD,
			Daily:   cfg.ToolDailyUSD,
			InPerM:  cfg.PriceInPerM,
			OutPerM: cfg.PriceOutPerM,
			Loc:     loc,
		},
	}

	token := strings.TrimSpace(cfg.DiscordToken)
	token = strings.TrimPrefix(token, "Bot ")
	session, err := discordgo.New("Bot " + token)
	if err != nil {
		slog.Error("discord", "err", err)
		os.Exit(1)
	}
	session.Identify.Intents = discordbot.IdentifyIntents()
	session.AddHandler(func(_ *discordgo.Session, r *discordgo.Ready) {
		slog.Info("connected", "user", r.User.String(), "allowlist", len(cfg.Allowed))
	})
	bot := discordbot.New(session, pipe, store, cfg.Allowed, cfg.HistoryLimit, cfg.MaxReplyChain)
	bot.TurnLimit = cfg.LongTimeout + 2*time.Minute
	bot.AdminID = cfg.AdminID
	schedule.OwnerID = cfg.AdminID
	schedule.MorningPlaces = cfg.MorningPlaces
	bot.GuildID = cfg.GuildID
	bot.Loc = loc
	bot.Status = cfg.Status
	if store != nil {
		sctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		if saved, ok, err := store.LoadStatusText(sctx); err != nil {
			slog.Warn("status settings", "err", err)
		} else if ok {
			bot.Status = saved
		}
		cancel()
	}
	bot.Models = catalog
	bot.Decisions = &decision.Service{
		Client: &decision.Client{APIKey: cfg.DecisionAPIKey, Model: cfg.DecisionModel},
		Mode:   cfg.DecisionMode,
		Min:    cfg.DecisionMinConfidence,
	}
	if runner != nil {
		bot.Weather = runner
		runner.History = bot.UserHistory
		runner.SearchCap = cfg.SearchHits
		runner.HistoryScan = bot.ScanHistory
		runner.Members = bot
		runner.Messages = &discordbot.GuildSearch{
			Token: session.Token,
			Perm:  bot.MemberView,
			NSFW:  bot.ChannelNSFW,
			Cap:   cfg.SearchHits,
		}
		runner.Channels = bot.ChannelNames
	}
	pipe.Sink = bot
	if cfg.Interject {
		bot.Gate = presence.New(presence.Config{
			Allowed:         cfg.Allowed,
			Names:           cfg.Aliases,
			Window:          cfg.ContinueWindow,
			ChannelWindow:   cfg.ChannelContinueWindow,
			CapWindow:       cfg.InterjectCapWindow,
			ChannelCap:      cfg.InterjectChannelCap,
			UserCap:         cfg.InterjectUserCap,
			MentionCooldown: cfg.MentionCooldown,
		})
		bot.Decide = &decide.LLM{
			Client:         client,
			Model:          func() (string, string) { return catalog.Resolve("interject") },
			FallbackModel:  cfg.RouterFallbackModel,
			FallbackEffort: cfg.RouterFallbackEffort,
		}
		pipe.OnSpoke = func(channelID, authorID string) {
			bot.Gate.NoteReply(channelID, authorID)
		}
	}
	if len(cfg.Allowed) == 0 {
		slog.Warn("LUNARIA_ALLOWED_CHANNELS is empty; the bot will not reply anywhere")
	}

	if store != nil {
		bot.BindMorning(store, cfg.ScheduleChannel)
	}
	if err := session.Open(); err != nil {
		slog.Error("gateway", "err", err)
		os.Exit(1)
	}
	defer session.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if store != nil {
		go pruneLoop(ctx, store)
		go remind.Loop(ctx, store, func(channelID, text string) error {
			return bot.Send(ctx, channelID, "", text)
		}, 20*time.Second)
		cat := schedule.Builtin()
		cat.SetClient(&http.Client{Timeout: 8 * time.Second})
		if runner != nil && runner.Weather != nil {
			cat.Geo = func(ctx context.Context, name string) (float64, float64, bool) {
				p, ok := runner.Weather.Geocode(ctx, name)
				if !ok {
					return 0, 0, false
				}
				return p.Lat, p.Lon, p.Lat != 0 || p.Lon != 0
			}
			runner.Places = cat
			runner.Compile = func(ctx context.Context, text string) (schedule.Intent, error) {
				return schedule.CompileLLM(ctx, client, text)
			}
		}
		go schedule.Loop(ctx, schedule.Runner{
			Book:   memory.ScheduleRunner{Store: store},
			Report: &schedule.Report{Catalog: cat, HTTP: &http.Client{Timeout: 8 * time.Second}},
			Send: func(channelID, text string) error {
				err := bot.Send(ctx, channelID, "", text)
				if discordbot.MissingAccess(err) {
					slog.Warn("schedule post skipped", "channel", channelID)
					return nil
				}
				return err
			},
		}, time.Minute)
	}
	if cfg.MemoryBatch {
		if store == nil {
			slog.Warn("LUNARIA_MEMORY_BATCH is set, but Supabase is not configured")
		} else {
			runner := &batch.Runner{
				Source:  &discordbot.ChannelLog{Session: session, IDs: channelIDs(cfg.Allowed), Max: 400},
				Memory:  store,
				LLM:     client,
				Model:   func() string { model, _ := catalog.Resolve("reply"); return model },
				Effort:  cfg.EffortMemory,
				NoteCap: cfg.MemoryNoteCap,
				Loc:     loc,
			}
			go batch.Loop(ctx, loc, cfg.MemoryBatchHour, cfg.MemoryBatchMinute, func(ctx context.Context, day time.Time) {
				if err := runner.Run(ctx, day); err != nil {
					slog.Warn("memory batch", "err", err, "date", day.Format("2006-01-02"))
				}
			})
		}
	}
	if cfg.DecisionKeyDeprecated {
		slog.Warn("LUNARIA_DECISION_API_KEY is deprecated; set GOOGLE_STUDIO_APIKEY")
	}
	slog.Info("lunaria ready", "models", catalog.Describe(), "tools", cfg.Tools, "window_llm", cfg.WindowLLM, "interject", cfg.Interject, "memory_batch", cfg.MemoryBatch, "decision", cfg.DecisionMode, "decision_model", cfg.DecisionModel)
	<-ctx.Done()
	slog.Info("shutting down")
}

func channelIDs(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func pruneLoop(ctx context.Context, store *memory.Store) {
	prune := func() {
		cctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := store.PruneUsage(cctx, time.Now().Add(-90*24*time.Hour)); err != nil {
			slog.Warn("usage prune failed", "err", err)
		}
	}
	prune()
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			prune()
		}
	}
}
