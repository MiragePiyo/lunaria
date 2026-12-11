// Command bootstrap-profiles reads recent guild chat and adds member notes.
// Dry-run is the default. It still calls the model. --apply is what writes.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/bootstrap"
	"github.com/MiragePiyo/lunaria/internal/config"
	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/memory"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))
	envPath := envArg(os.Args[1:])
	config.LoadEnvFile(envPath)

	fs := flag.NewFlagSet("bootstrap-profiles", flag.ExitOnError)
	dry := fs.Bool("dry-run", true, "モデルは呼ぶが、記憶は書かない")
	apply := fs.Bool("apply", false, "新しい事実だけを書き込む")
	channels := fs.String("channels", os.Getenv("LUNARIA_BOOTSTRAP_CHANNELS"), "対象チャンネル。空ならギルドのテキストチャンネル")
	perMember := fs.Int("per-member", getenvDefault("LUNARIA_BOOTSTRAP_PER_MEMBER", bootstrap.DefaultPerMember), "メンバーあたりの発言数")
	lookback := fs.Int("lookback-days", getenvDefault("LUNARIA_BOOTSTRAP_LOOKBACK_DAYS", 90), "さかのぼる日数")
	minMsgs := fs.Int("min-messages", bootstrap.DefaultMinMsgs, "これ未満のメンバーは飛ばす")
	minWeeks := fs.Int("min-weeks", getenvDefault("LUNARIA_BOOTSTRAP_MIN_WEEKS", bootstrap.DefaultMinWeeks), "これ未満の週にしか根拠がない事実は捨てる")
	costCap := fs.Float64("cost-cap", getenvFloatDefault("LUNARIA_BOOTSTRAP_COST_USD", bootstrap.DefaultCostCap), "この実行のモデル代の上限ドル")
	exportOnly := fs.Bool("export-only", false, "モデルもデータベースも使わず、文脈つきの抜粋を書く")
	outPath := fs.String("out", "/tmp/lunaria-bootstrap-export.txt", "export-only の出力先")
	guild := fs.String("guild", os.Getenv("LUNARIA_GUILD_ID"), "対象ギルド")
	_ = fs.String("env", envPath, "環境ファイル。既定は /etc/lunaria/env")
	fs.Parse(os.Args[1:])

	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	if strings.TrimSpace(*guild) == "" {
		*guild = cfg.GuildID
	}
	if strings.TrimSpace(*guild) == "" {
		slog.Error("LUNARIA_GUILD_ID が空です")
		os.Exit(1)
	}
	if cfg.DiscordToken == "" {
		slog.Error("DISCORD_TOKEN が要ります")
		os.Exit(1)
	}
	if !*exportOnly && cfg.OpenCodeAPIKey == "" {
		slog.Error("OPENCODE_API_KEY が要ります")
		os.Exit(1)
	}
	if !*exportOnly && (cfg.SupabaseURL == "" || cfg.SupabaseServiceRoleKey == "") {
		slog.Error("SUPABASE_URL と SUPABASE_SERVICE_ROLE_KEY が要ります")
		os.Exit(1)
	}
	token := strings.TrimPrefix(strings.TrimSpace(cfg.DiscordToken), "Bot ")
	session, err := discordgo.New("Bot " + token)
	if err != nil {
		slog.Error("discord", "err", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	if *exportOnly {
		body, err := bootstrap.Export(ctx, bootstrap.Options{
			GuildID:   *guild,
			Channels:  splitChannels(*channels),
			PerMember: *perMember,
			Lookback:  time.Duration(*lookback) * 24 * time.Hour,
			MinMsgs:   *minMsgs,
			Now:       time.Now(),
			Out:       os.Stdout,
			History:   bootstrap.Discord{Session: session},
		})
		if err != nil {
			slog.Error("bootstrap export", "err", err)
			os.Exit(1)
		}
		if err := bootstrap.WritePrivate(*outPath, body); err != nil {
			slog.Error("bootstrap export", "err", err)
			os.Exit(1)
		}
		fmt.Printf("wrote %s\n", *outPath)
		return
	}
	client := &llm.Client{
		BaseURL:   cfg.OpenCodeBaseURL,
		APIKey:    cfg.OpenCodeAPIKey,
		Model:     "deepseek-v4.1-flash",
		Reasoning: "none",
		UserAgent: cfg.UserAgent,
	}
	store := &memory.Store{BaseURL: cfg.SupabaseURL, Key: cfg.SupabaseServiceRoleKey}
	rep, err := bootstrap.Run(ctx, bootstrap.Options{
		GuildID:    *guild,
		Channels:   splitChannels(*channels),
		PerMember:  *perMember,
		Lookback:   time.Duration(*lookback) * 24 * time.Hour,
		MinMsgs:    *minMsgs,
		CostCap:    *costCap,
		InPerM:     cfg.PriceInPerM,
		OutPerM:    cfg.PriceOutPerM,
		Apply:      *apply || !*dry,
		PagePause:  time.Second,
		ModelPause: time.Second,
		Sleep:      time.Sleep,
		Out:        os.Stdout,
		History:    bootstrap.Discord{Session: session},
		Model:      bootstrap.ModelSummarizer{Client: client, Session: bootstrap.NewSessionID(), MinWeeks: *minWeeks},
		Notes:      noteStore{store},
	})
	if err != nil {
		slog.Error("bootstrap", "err", err, "cost", rep.CostUSD, "added", rep.Added)
		os.Exit(1)
	}
}

type noteStore struct{ s *memory.Store }

func (n noteStore) Existing(ctx context.Context, memberID string) ([]string, error) {
	return n.s.Notes(ctx, memberID)
}

func (n noteStore) UpsertMember(ctx context.Context, discordID, displayName string) error {
	return n.s.UpsertMember(ctx, discordID, displayName)
}

func (n noteStore) Insert(ctx context.Context, memberID string, bodies []string) error {
	return n.s.AddBootstrapNotes(ctx, memberID, bodies)
}

func envArg(args []string) string {
	for i, a := range args {
		if a == "--env" && i+1 < len(args) {
			return args[i+1]
		}
		if strings.HasPrefix(a, "--env=") {
			return strings.TrimPrefix(a, "--env=")
		}
	}
	return "/etc/lunaria/env"
}

func splitChannels(raw string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\n' || r == '\t'
	}) {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func getenvDefault(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	var n int
	if _, err := fmt.Sscan(v, &n); err != nil || n <= 0 {
		return def
	}
	return n
}

func getenvFloatDefault(key string, def float64) float64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	var n float64
	if _, err := fmt.Sscan(v, &n); err != nil || n <= 0 {
		return def
	}
	return n
}
