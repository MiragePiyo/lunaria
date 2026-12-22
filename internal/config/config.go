// Package config loads Lunaria's process configuration from the environment.
package config

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the process configuration. Secrets come from the environment.
type Config struct {
	DiscordToken string
	Allowed      map[string]struct{}

	OpenCodeBaseURL      string
	OpenCodeAPIKey       string
	Model                string
	RouterModel          string
	RouterFallbackModel  string
	RouterFallbackEffort string
	FallbackBaseURL      string
	FallbackAPIKey       string
	FallbackModel        string
	EffortRouter         string
	EffortReply          string
	EffortTools          string
	EffortMemory         string
	LegacyReasoning      string
	UsageURL             string
	UserAgent            string
	MaxTokens            int
	LongTimeout          time.Duration
	IdleTimeout          time.Duration
	UsageCutoffPercent   int

	TavilyAPIKey   string
	SearchProvider string

	// CFBRAccountID と CFBRAPIToken は Browser Rendering のスクリーンショット用。空なら画像化しない。
	CFBRAccountID string
	CFBRAPIToken  string

	SupabaseURL            string
	SupabaseServiceRoleKey string

	HistoryLimit    int
	SearchHits      int
	GapSoft         time.Duration
	GapHard         time.Duration
	MaxReplyChain   int
	MaxToolLoops    int
	TurnBudgetUSD   float64
	ThinkBudgetUSD  float64
	ThinkMaxTokens  int
	ExampleMinSim   float64
	ToolDailyUSD    float64
	PriceInPerM     float64
	PriceOutPerM    float64
	RemindCap       int
	ScheduleChannel string
	UserDailyCap    int
	GlobalDailyCap  int
	Timezone        string

	WindowLLM       bool
	Router          bool
	Tools           bool
	Interject       bool
	MemoryBatch     bool
	AutoApplyMemory bool
	PromptsDir      string
	AdminID         string
	GuildID         string
	Status          string

	Aliases               []string
	MorningPlaces         []string
	ContinueWindow        time.Duration
	ChannelContinueWindow time.Duration
	InterjectCapWindow    time.Duration
	InterjectChannelCap   int
	InterjectUserCap      int
	MentionCooldown       time.Duration
	MemoryBatchHour       int
	MemoryBatchMinute     int
	MemoryNoteCap         int

	DecisionAPIKey        string
	DecisionModel         string
	DecisionMode          string
	DecisionMinConfidence float64
	// DecisionKeyDeprecated is set when only LUNARIA_DECISION_API_KEY was present.
	DecisionKeyDeprecated bool
}

// Load reads an optional .env file and then the environment.
// Existing variables win over the file.
func Load() (Config, error) {
	loadDotEnv(".env")
	c := Config{
		OpenCodeBaseURL:     getenv("OPENCODE_BASE_URL", "https://opencode.ai/inference/go/openai/v1"),
		Model:               getenv("OPENCODE_MODEL", "deepseek-v4.1-flash"),
		RouterModel:         getenv("LUNARIA_ROUTER_MODEL", "deepseek-v4.1-flash"),
		RouterFallbackModel: getenv("LUNARIA_ROUTER_FALLBACK_MODEL", "deepseek-v4.1-flash"),
		FallbackBaseURL:     os.Getenv("OPENCODE_FALLBACK_BASE_URL"),
		FallbackModel:       os.Getenv("OPENCODE_FALLBACK_MODEL"),
		UsageURL:            usageURLFromEnv(),
		UserAgent:           getenv("LUNARIA_USER_AGENT", "lunaria-bot/1.0"),
		MaxTokens:           getenvInt("LUNARIA_MAX_TOKENS", 16000),
		LongTimeout:         time.Duration(getenvInt("LUNARIA_LONG_TIMEOUT_SECONDS", 180)) * time.Second,
		IdleTimeout:         time.Duration(getenvInt("LUNARIA_IDLE_TIMEOUT_SECONDS", 30)) * time.Second,
		CFBRAccountID:       strings.TrimSpace(os.Getenv("CF_BR_ACCOUNT_ID")),
		CFBRAPIToken:        strings.TrimSpace(os.Getenv("CF_BR_API_TOKEN")),
		UsageCutoffPercent:  getenvInt("LUNARIA_USAGE_CUTOFF_PERCENT", 50),
		SearchProvider:      getenv("LUNARIA_SEARCH_PROVIDER", "tavily"),
		HistoryLimit:        getenvInt("LUNARIA_HISTORY_LIMIT", 100),
		SearchHits:          getenvInt("LUNARIA_SEARCH_HITS", 100),
		GapSoft:             time.Duration(getenvInt("LUNARIA_GAP_SOFT_MINUTES", 30)) * time.Minute,
		GapHard:             time.Duration(getenvInt("LUNARIA_GAP_HARD_MINUTES", 60)) * time.Minute,
		MaxReplyChain:       getenvInt("LUNARIA_MAX_REPLY_CHAIN", 10),
		MaxToolLoops:        getenvInt("LUNARIA_MAX_TOOL_LOOPS", 6),
		TurnBudgetUSD:       getenvFloat("LUNARIA_TURN_BUDGET_USD", 0.02),
		ThinkBudgetUSD:      getenvFloat("LUNARIA_THINK_BUDGET_USD", 0.01),
		ThinkMaxTokens:      getenvInt("LUNARIA_THINK_MAX_TOKENS", 16000),
		ExampleMinSim:       getenvFloat("LUNARIA_EXAMPLE_MIN_SIM", 0.8),
		ToolDailyUSD:        getenvFloat("LUNARIA_TOOL_DAILY_BUDGET_USD", 0.50),
		PriceInPerM:         getenvFloat("LUNARIA_PRICE_IN_PER_MTOK", 0.14),
		PriceOutPerM:        getenvFloat("LUNARIA_PRICE_OUT_PER_MTOK", 0.28),
		RemindCap:           getenvInt("LUNARIA_REMIND_CAP", 8),
		ScheduleChannel:     strings.TrimSpace(getenv("LUNARIA_SCHEDULE_CHANNEL", "")),
		UserDailyCap:        getenvInt("LUNARIA_USER_DAILY_CAP", 50),
		GlobalDailyCap:      getenvInt("LUNARIA_GLOBAL_DAILY_CAP", 200),
		Timezone:            getenv("LUNARIA_TIMEZONE", "Asia/Tokyo"),
		WindowLLM:           getenvBool("LUNARIA_WINDOW_LLM", true),
		Router:              getenvBool("LUNARIA_ROUTER", true),
		Tools:               getenvBool("LUNARIA_TOOLS", true),
		Interject:           getenvBool("LUNARIA_INTERJECT", true),
		MemoryBatch:         getenvBool("LUNARIA_MEMORY_BATCH", true),
		AutoApplyMemory:     getenvBool("LUNARIA_AUTO_APPLY_MEMORY", false),
		PromptsDir:          os.Getenv("LUNARIA_PROMPTS_DIR"),
		AdminID:             strings.TrimSpace(os.Getenv("LUNARIA_ADMIN_ID")),
		GuildID:             strings.TrimSpace(os.Getenv("LUNARIA_GUILD_ID")),
		Status:              loadStatus(),
	}
	c.DiscordToken = strings.TrimSpace(os.Getenv("DISCORD_TOKEN"))
	c.OpenCodeAPIKey = strings.TrimSpace(os.Getenv("OPENCODE_API_KEY"))
	c.FallbackAPIKey = strings.TrimSpace(os.Getenv("OPENCODE_FALLBACK_API_KEY"))
	if c.FallbackAPIKey == "" {
		c.FallbackAPIKey = c.OpenCodeAPIKey
	}
	if c.FallbackBaseURL == "" {
		c.FallbackBaseURL = c.OpenCodeBaseURL
	}
	c.TavilyAPIKey = strings.TrimSpace(os.Getenv("TAVILY_API_KEY"))
	c.SupabaseURL = strings.TrimRight(strings.TrimSpace(os.Getenv("SUPABASE_URL")), "/")
	c.SupabaseServiceRoleKey = strings.TrimSpace(os.Getenv("SUPABASE_SERVICE_ROLE_KEY"))
	c.Allowed = parseSet(os.Getenv("LUNARIA_ALLOWED_CHANNELS"))
	var err error
	c.EffortRouter, err = loadEffort("LUNARIA_EFFORT_ROUTER", "none")
	if err != nil {
		return Config{}, err
	}
	c.EffortReply, err = loadEffort("LUNARIA_EFFORT_REPLY", "medium")
	if err != nil {
		return Config{}, err
	}
	c.EffortTools, err = loadEffort("LUNARIA_EFFORT_TOOLS", "medium")
	if err != nil {
		return Config{}, err
	}
	c.EffortMemory, err = loadEffort("LUNARIA_EFFORT_MEMORY", "low")
	if err != nil {
		return Config{}, err
	}
	c.RouterFallbackEffort, err = loadEffort("LUNARIA_ROUTER_FALLBACK_EFFORT", "low")
	if err != nil {
		return Config{}, err
	}
	c.MemoryBatchHour, c.MemoryBatchMinute, err = parseClock("LUNARIA_MEMORY_BATCH_AT", "04:00")
	if err != nil {
		return Config{}, err
	}
	c.Aliases = splitList(os.Getenv("LUNARIA_ALIASES"))
	c.MorningPlaces = splitList(os.Getenv("LUNARIA_MORNING_PLACES"))
	c.ContinueWindow = time.Duration(clamp(getenvInt("LUNARIA_CONTINUE_MINUTES", 3), 1, 30)) * time.Minute
	c.ChannelContinueWindow = time.Duration(clamp(getenvInt("LUNARIA_CHANNEL_CONTINUE_SECONDS", 90), 15, 180)) * time.Second
	if c.ChannelContinueWindow > c.ContinueWindow {
		c.ChannelContinueWindow = c.ContinueWindow
	}
	c.InterjectCapWindow = time.Duration(clamp(getenvInt("LUNARIA_INTERJECT_CAP_MINUTES", 10), 1, 180)) * time.Minute
	c.InterjectChannelCap = clamp(getenvInt("LUNARIA_INTERJECT_CHANNEL_CAP", 12), 1, 100)
	c.InterjectUserCap = clamp(getenvInt("LUNARIA_INTERJECT_USER_CAP", 8), 1, 100)
	c.MentionCooldown = time.Duration(clamp(getenvInt("LUNARIA_MENTION_COOLDOWN_MINUTES", 15), 1, 180)) * time.Minute
	c.MemoryNoteCap = clamp(getenvInt("LUNARIA_MEMORY_NOTE_CAP", 8), 1, 30)
	c.LegacyReasoning = strings.TrimSpace(os.Getenv("OPENCODE_REASONING"))
	c.DecisionAPIKey, c.DecisionKeyDeprecated = loadDecisionKey()
	c.DecisionModel = getenv("LUNARIA_DECISION_MODEL", "gemini-decision-2")
	c.DecisionMode, err = loadDecisionMode(c.DecisionAPIKey)
	if err != nil {
		return Config{}, err
	}
	c.DecisionMinConfidence, err = loadDecisionMin()
	if err != nil {
		return Config{}, err
	}

	if c.DiscordToken == "" {
		return Config{}, fmt.Errorf("DISCORD_TOKEN is required")
	}
	if c.OpenCodeAPIKey == "" {
		return Config{}, fmt.Errorf("OPENCODE_API_KEY is required")
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return Config{}, fmt.Errorf("LUNARIA_TIMEZONE: %w", err)
	}
	if c.GapHard < c.GapSoft {
		return Config{}, fmt.Errorf("LUNARIA_GAP_HARD_MINUTES must be >= LUNARIA_GAP_SOFT_MINUTES")
	}
	c.HistoryLimit = clamp(c.HistoryLimit, 10, 200)
	c.SearchHits = clamp(c.SearchHits, 25, 200)
	c.MaxReplyChain = clamp(c.MaxReplyChain, 1, 10)
	c.MaxToolLoops = clamp(c.MaxToolLoops, 1, 6)
	c.RemindCap = clamp(c.RemindCap, 1, 50)
	if c.TurnBudgetUSD < 0 {
		c.TurnBudgetUSD = 0.02
	}
	if c.ThinkBudgetUSD < 0 {
		c.ThinkBudgetUSD = 0.01
	}
	c.ThinkMaxTokens = clamp(c.ThinkMaxTokens, 1024, 32768)
	if c.ExampleMinSim <= 0 || c.ExampleMinSim > 1 {
		c.ExampleMinSim = 0.8
	}
	if c.ToolDailyUSD < 0 {
		c.ToolDailyUSD = 0.50
	}
	c.MaxTokens = clamp(c.MaxTokens, 64, 32768)
	c.LongTimeout = time.Duration(clamp(int(c.LongTimeout/time.Second), 30, 600)) * time.Second
	c.IdleTimeout = time.Duration(clamp(int(c.IdleTimeout/time.Second), 5, 120)) * time.Second
	c.UsageCutoffPercent = clamp(c.UsageCutoffPercent, 1, 100)
	c.UserDailyCap = clamp(c.UserDailyCap, 1, 10000)
	c.GlobalDailyCap = clamp(c.GlobalDailyCap, 1, 100000)
	if !c.Tools {
		c.Router = false
	}
	c.UsageURL = usageURLForHost(c.OpenCodeBaseURL, c.UsageURL)
	return c, nil
}

const defaultUsageURL = "https://opencode.ai/inference/go/v1/usage"

// usageURLFromEnv keeps an explicit empty OPENCODE_USAGE_URL empty so the
// usage lookup can be turned off. An unset variable still uses the OpenCode
// Go default.
func usageURLFromEnv() string {
	v, ok := os.LookupEnv("OPENCODE_USAGE_URL")
	if !ok {
		return defaultUsageURL
	}
	return strings.TrimSpace(v)
}

func usageURLForHost(baseURL, usageURL string) string {
	usageURL = strings.TrimSpace(usageURL)
	if usageURL == "" {
		return ""
	}
	if mistralHost(baseURL) && openCodeUsageHost(usageURL) {
		return ""
	}
	return usageURL
}

func mistralHost(baseURL string) bool {
	return hostHasSuffix(baseURL, "mistral.ai")
}

func openCodeUsageHost(usageURL string) bool {
	return hostHasSuffix(usageURL, "opencode.ai")
}

func hostHasSuffix(raw, suffix string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	host := raw
	if i := strings.Index(raw, "://"); i >= 0 {
		host = raw[i+3:]
	}
	if i := strings.IndexAny(host, "/:"); i >= 0 {
		host = host[:i]
	}
	host = strings.ToLower(host)
	suffix = strings.ToLower(suffix)
	return host == suffix || strings.HasSuffix(host, "."+suffix)
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func loadEffort(key, def string) (string, error) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return def, nil
	}
	v = strings.TrimSpace(strings.ToLower(v))
	switch v {
	case "", "none", "low", "medium", "high", "max":
		return v, nil
	default:
		return "", fmt.Errorf("%s must be none, low, medium, high, max, or empty", key)
	}
}

func loadStatus() string {
	v, ok := os.LookupEnv("LUNARIA_STATUS")
	if !ok {
		return "呼ぶならルナリアって"
	}
	return strings.TrimSpace(v)
}

func loadDecisionKey() (string, bool) {
	if key := strings.TrimSpace(os.Getenv("GOOGLE_STUDIO_APIKEY")); key != "" {
		return key, false
	}
	if key := strings.TrimSpace(os.Getenv("LUNARIA_DECISION_API_KEY")); key != "" {
		return key, true
	}
	return "", false
}

func loadDecisionMode(apiKey string) (string, error) {
	v, ok := os.LookupEnv("LUNARIA_DECISION_MODE")
	mode := strings.ToLower(strings.TrimSpace(v))
	if !ok || mode == "" {
		if strings.TrimSpace(apiKey) != "" {
			return "live", nil
		}
		return "off", nil
	}
	switch mode {
	case "off", "shadow", "live":
	default:
		return "", fmt.Errorf("LUNARIA_DECISION_MODE must be off, shadow, or live")
	}
	if mode != "off" && strings.TrimSpace(apiKey) == "" {
		return "", fmt.Errorf("GOOGLE_STUDIO_APIKEY is required when LUNARIA_DECISION_MODE is %s", mode)
	}
	return mode, nil
}

func loadDecisionMin() (float64, error) {
	v, ok := os.LookupEnv("LUNARIA_DECISION_MIN_CONFIDENCE")
	if !ok || strings.TrimSpace(v) == "" {
		return 0.7, nil
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || n <= 0.5 || n >= 0.99 {
		return 0, fmt.Errorf("LUNARIA_DECISION_MIN_CONFIDENCE must be greater than 0.5 and less than 0.99")
	}
	return n, nil
}

func getenv(key, def string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	return v
}

func getenvInt(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func getenvFloat(key string, def float64) float64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return def
	}
	return n
}

func getenvBool(key string, def bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return def
	}
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}

func parseClock(key, def string) (int, int, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		v = def
	}
	hour, min, ok := strings.Cut(v, ":")
	if !ok {
		return 0, 0, fmt.Errorf("%s must be HH:MM", key)
	}
	h, err1 := strconv.Atoi(hour)
	m, err2 := strconv.Atoi(min)
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, fmt.Errorf("%s must be HH:MM", key)
	}
	return h, m, nil
}

func splitList(raw string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\t'
	}) {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parseSet(raw string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\n' || r == '\t'
	}) {
		part = strings.TrimSpace(part)
		if part != "" {
			out[part] = struct{}{}
		}
	}
	return out
}

// LoadEnvFile sets variables that are not already in the environment.
func LoadEnvFile(path string) {
	loadDotEnv(path)
}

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
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		_ = os.Setenv(key, val)
	}
}
