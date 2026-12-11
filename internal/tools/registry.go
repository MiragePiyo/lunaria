package tools

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/schedule"
	"github.com/MiragePiyo/lunaria/internal/text"
	"github.com/MiragePiyo/lunaria/prompts"
)

// Memory is the subset of Supabase the tools read.
type Memory interface {
	Search(ctx context.Context, query string, limit int) (string, error)
	MemberNote(ctx context.Context, memberID, name string) (string, error)
}

// ReminderBook は再起動後も残る声かけ。
type ReminderBook interface {
	Add(ctx context.Context, discordID, channelID, guildID, body string, fireAt time.Time) error
	Pending(ctx context.Context, discordID string) (int, error)
}

// Registry is the tool set. Fast path tools run without the reply model.
type Registry struct {
	Search    Search
	Memory    Memory
	Skills    []prompts.Skill
	Weather   *Weather
	Remind    ReminderBook
	Sched     ScheduleBook
	Messages  MessageSearch
	Channels  func(guildID string) []ChannelName
	Members   MemberLookup
	RemindCap int
	// SearchCap は guild_search が1回に取る件数。0 なら 100。200 まで。
	SearchCap   int
	History     func(ctx context.Context, channelID, query string, limit int) (string, error)
	HistoryScan func(ctx context.Context, channelID, query string, limit int) (string, error)
	HomeLoad    func(ctx context.Context, userID string) (string, bool, error)
	HomeSave    func(ctx context.Context, userID, place string) error
	Summarize   func(ctx context.Context, recent string) (string, bool)
	Now         func() time.Time
	Loc         *time.Location
	// Places は登録時に地名を予報区へ決める。
	Places *schedule.Catalog
	// Compile は自然文を仕様の下書きにする。無いときは規則で読む。
	Compile func(ctx context.Context, text string) (schedule.Intent, error)

	holdMu sync.Mutex
	hold   map[string]schedule.Draft
}

// Definitions returns the tools the model may call.
func (r *Registry) Definitions() []llm.ToolDef {
	if r == nil {
		return nil
	}
	obj := func(props map[string]any, required []string) map[string]any {
		return map[string]any{
			"type":                 "object",
			"properties":           props,
			"required":             required,
			"additionalProperties": false,
		}
	}
	return []llm.ToolDef{
		{
			Name:        "web_search",
			Description: "公開ウェブを検索する。クエリは短く具体的に。既定は日本で、ニュースは日本語。別の国を頼まれたときだけ country にその国を書く。",
			Parameters: obj(map[string]any{
				"query":   map[string]any{"type": "string"},
				"country": map[string]any{"type": "string"},
			}, []string{"query"}),
		},
		{
			Name:        "fetch_page",
			Description: "http(s) の公開ページを取得し、本文の抜粋を返す。",
			Parameters: obj(map[string]any{
				"url": map[string]any{"type": "string"},
			}, []string{"url"}),
		},
		{
			Name:        "search_history",
			Description: "共有メモリ、個人メモ、日次要約を検索する。生の会話ログは対象外。",
			Parameters: obj(map[string]any{
				"query": map[string]any{"type": "string"},
			}, []string{"query"}),
		},
		{
			Name:        "read_member_note",
			Description: "メンバーの個人メモを読む。member_id か name のどちらかを渡す。",
			Parameters: obj(map[string]any{
				"member_id": map[string]any{"type": "string"},
				"name":      map[string]any{"type": "string"},
			}, nil),
		},
		{
			Name:        "load_skill",
			Description: "技能の本文を読む。name は索引にあるもの。雑談では呼ばない。",
			Parameters:  obj(map[string]any{"name": map[string]any{"type": "string"}}, []string{"name"}),
		},
		{
			Name:        "calc",
			Description: "式か add 302 300 形式の計算。組み込み関数は使えない。",
			Parameters: obj(map[string]any{
				"expr": map[string]any{"type": "string"},
				"op":   map[string]any{"type": "string"},
				"a":    map[string]any{"type": "number"},
				"b":    map[string]any{"type": "number"},
			}, nil),
		},
		{
			Name:        "weather",
			Description: "天気予報。既定は日本、時刻は日本時間。place が空なら登録地、無ければ東京。別の国を指定されたらその地点。",
			Parameters:  obj(map[string]any{"place": map[string]any{"type": "string"}}, nil),
		},
		{
			Name:        "remind",
			Description: "秒・分後・時間後の短い声かけを保存する。時刻は日本時間。text は利用者の原文。",
			Parameters:  obj(map[string]any{"text": map[string]any{"type": "string"}}, []string{"text"}),
		},
		{
			Name:        "schedule",
			Description: "時刻を指定した呼び出しやリマインドを予約する。保存する時刻は日本時間。別の地域の時刻を言われたら日本時間に直して確認する。add は確認文を返すだけで保存しない。同意されたら action=confirm。一覧、変更、取り消しも含む。text は利用者の原文。action は add, confirm, discard, list, cancel, edit。",
			Parameters: obj(map[string]any{
				"text":   map[string]any{"type": "string"},
				"action": map[string]any{"type": "string"},
				"id":     map[string]any{"type": "string"},
			}, []string{"text"}),
		},
		{
			Name:        "guild_search",
			Description: "今いるサーバーの過去の発言を検索する。このチャンネルの履歴はまずこれを使う。author はユーザーID、メンション、<@id>、@名前、表示名。channel を空にすると今のチャンネル。サーバー全体と言うときだけ channel は all。content は語句。after と before は日本時間。has は link, embed, file, video, image, sound, sticker。sort は newest, oldest, relevance。count は件数で、既定100、最大200。語句が無く面白いものを選ぶときは sample を true。結果の件数と本文だけを使い、書いていないことは足さない。",
			Parameters: obj(map[string]any{
				"text":                 map[string]any{"type": "string"},
				"author":               map[string]any{"type": "string"},
				"channel":              map[string]any{"type": "string"},
				"content":              map[string]any{"type": "string"},
				"after":                map[string]any{"type": "string"},
				"before":               map[string]any{"type": "string"},
				"has":                  map[string]any{"type": "string"},
				"sort":                 map[string]any{"type": "string"},
				"count":                map[string]any{"type": "string"},
				"sample":               map[string]any{"type": "string"},
				"attachment_extension": map[string]any{"type": "string"},
				"attachment_filename":  map[string]any{"type": "string"},
			}, nil),
		},
		{
			Name:        "summary",
			Description: "直前の会話を3行にまとめる。",
			Parameters:  obj(map[string]any{}, nil),
		},
		{
			Name:        "pick",
			Description: "候補から一つ選ぶ。",
			Parameters: obj(map[string]any{
				"items": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			}, []string{"items"}),
		},
		{
			Name:        "channel_history",
			Description: "検索が使えないときの控え。今いるチャンネルの直近100件から、指定した人の発言だけ返す。",
			Parameters:  obj(map[string]any{"user": map[string]any{"type": "string"}}, []string{"user"}),
		},
	}
}

// Run executes one tool and always returns text the model can read.
func (r *Registry) Run(ctx context.Context, name, args string) (out string) {
	var err error
	defer func() { logTool(name, args, err) }()
	if r == nil {
		err = errString("ツールは無効です。")
		return err.Error()
	}
	if len(args) > 8192 {
		err = errString("引数が長すぎます。")
		return err.Error()
	}
	obj := stringArgs(args)
	if obj == nil {
		err = errString("引数のJSONを読めませんでした。")
		return err.Error()
	}
	switch name {
	case "web_search":
		out, err = r.Search.WebSearch(ctx, obj["query"], obj["country"])
	case "fetch_page":
		out, err = FetchPage(ctx, obj["url"])
	case "search_history":
		if r.Memory == nil {
			err = errString("記憶庫は未接続です。")
			return err.Error()
		}
		out, err = r.Memory.Search(ctx, obj["query"], 8)
	case "read_member_note":
		if r.Memory == nil {
			err = errString("記憶庫は未接続です。")
			return err.Error()
		}
		out, err = r.Memory.MemberNote(ctx, obj["member_id"], obj["name"])
	case "load_skill":
		return r.skillBody(obj["name"])
	case "calc":
		n, ok := Eval(obj["expr"])
		if !ok {
			n, ok = Eval(strings.TrimSpace(obj["op"] + " " + obj["a"] + " " + obj["b"]))
		}
		if !ok {
			err = errString("計算できませんでした。")
			return err.Error()
		}
		return n
	case "weather":
		out, err = r.weatherLine(ctx, obj["place"])
		if errors.Is(err, errUnknownPlace) {
			return unknownPlaceReply
		}
		if err != nil {
			return "予報を取れませんでした。"
		}
		return out
	case "remind":
		out, err = r.remindLine(ctx, obj["text"])
		if err != nil {
			return "その時間は覚えられませんでした。"
		}
		return out
	case "schedule":
		raw, mErr := json.Marshal(obj)
		if mErr != nil {
			err = mErr
			return "その予約は受け取れないよ"
		}
		out, err = r.scheduleLine(ctx, raw)
		if err != nil {
			return "その予約は受け取れないよ"
		}
		return out
	case "guild_search":
		raw, mErr := json.Marshal(obj)
		if mErr != nil {
			err = mErr
			return "今は検索できないよ"
		}
		out, err = r.searchLine(ctx, raw)
		if err != nil {
			return "今は検索できないよ"
		}
		return out
	case "summary":
		line, ok := r.summaryLine(ctx)
		if !ok {
			err = errString("まとめられませんでした。")
			return err.Error()
		}
		return line
	case "pick":
		choice, ok := Pick(strings.Split(obj["items"], ","))
		if !ok {
			err = errString("候補が足りません。")
			return err.Error()
		}
		return choice
	case "channel_history":
		return r.historyLine(ctx, obj["user"])
	default:
		err = errString("その道具はまだ使えません。")
		return err.Error()
	}
	if err != nil {
		return "取得できませんでした: " + shortErr(err)
	}
	if strings.TrimSpace(out) == "" {
		return "該当なし"
	}
	return out
}

type errString string

func (e errString) Error() string { return string(e) }

func logTool(name, args string, err error) {
	msg := ""
	if err != nil {
		msg = shortErr(err)
	}
	slog.Info("tool", "name", name, "args", maskToolArgs(args), "err", msg)
}

func maskToolArgs(args string) string {
	args = strings.TrimSpace(text.RedactSecrets(args))
	args = strings.ReplaceAll(args, "\n", " ")
	if utf8.RuneCountInString(args) > 180 {
		args = string([]rune(args)[:180]) + "…"
	}
	return args
}

func stringArgs(raw string) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil
	}
	for k, v := range obj {
		v = bytesTrim(v)
		if len(v) == 0 || string(v) == "null" {
			continue
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			out[k] = s
			continue
		}
		var n json.Number
		if json.Unmarshal(v, &n) == nil {
			out[k] = n.String()
			continue
		}
		var list []string
		if json.Unmarshal(v, &list) == nil {
			out[k] = strings.Join(list, ",")
		}
	}
	return out
}

func bytesTrim(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func shortErr(err error) string {
	msg := err.Error()
	msg = strings.ReplaceAll(msg, "\n", " ")
	if len([]rune(msg)) > 160 {
		msg = string([]rune(msg)[:160])
	}
	return msg
}
