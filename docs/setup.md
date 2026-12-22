# 導入と設定

ルナリアを動かすまでの手順と、設定できる値の一覧です。本番への配備は [deploy.md](deploy.md)、動きの詳細は [behavior.md](behavior.md) にあります。

## 必要なもの

- Go 1.22 以上（本番バイナリは `CGO_ENABLED=0`）
- Discord アプリケーション
- OpenCode Go の API キー
- 任意: Tavily の API キー、Supabase の service_role キー
- 常駐先の目安は 1 コア / 512MB。本体の RSS はおおよそ 30MB を想定し、systemd の `MemoryMax` は 128MB

メンバーへは、発言が DeepSeek のホスト先に渡ること（保持は契約上 0 日、月次で更新）、要約とメモを置く場合は Supabase に残ることを伝えてから動かす。

## Discord アプリケーション

1. [Discord Developer Portal](https://discord.com/developers/applications) でアプリケーションを作る。
2. Bot を追加し、トークンを `DISCORD_TOKEN` に入れる。
3. **Privileged Gateway Intents** で **Message Content Intent** をオンにする。これがないと本文が空になり、メンション以外の中身を読めない。
4. OAuth2 の URL Generator でスコープ `bot` を選び、権限は次だけで足りる。
   - View Channels
   - Send Messages
   - Send Messages in Threads
   - Read Message History
   - Add Reactions
   - Attach Files（後で添付を足すとき用）
5. サーバーに招待する。
6. 返してよいテキストチャンネルの ID を `LUNARIA_ALLOWED_CHANNELS` に書く。開発者モードでチャンネルを右クリックし、「IDをコピー」する。スレッドは、親チャンネルがリストにあれば対象になる。空のリストではどこにも返さない。

ボットはキックやチャンネル管理をしない。

## 環境変数

`.env.example` をコピーして埋める。リポジトリに本物の鍵は置かない。プロセスの環境変数が既にあるときは、`.env` の同じキーでは上書きしない。

| 変数 | 必須 | 説明 |
| --- | --- | --- |
| `DISCORD_TOKEN` | はい | Bot トークン |
| `OPENCODE_API_KEY` | はい | OpenCode Go、または接続先の OpenAI 互換 API のキー |
| `OPENCODE_BASE_URL` | いいえ | 既定 `https://opencode.ai/inference/go/openai/v1`。Mistral なら `https://api.mistral.ai/v1` か `https://api.mistral.ai/openai/v1` |
| `OPENCODE_MODEL` | いいえ | 返答とツールの既定 `deepseek-v4.1-flash`。Mistral の DeepSeek なら `deepseek-v4-1-flash-1017`。`/model` で上書きできる |
| `LUNARIA_ROUTER_MODEL` | いいえ | 振り分け・窓・割り込み。既定 `deepseek-v4.1-flash`。`hy4-flash-free` は OpenCode Go に無く、保存済みでも起動時に既定へ寄せる。`/model set` の「振り分け」 |
| `LUNARIA_EFFORT_ROUTER` | いいえ | その役割の強さ。既定 `none`。`hy4-flash-free` は `none` か `high` |
| `LUNARIA_ROUTER_FALLBACK_MODEL` | いいえ | 振り分け・窓・要約・割り込みが失敗したときの1回。既定 `deepseek-v4.1-flash` |
| `LUNARIA_ROUTER_FALLBACK_EFFORT` | いいえ | その再試行の強さ。既定 `low` |
| `GOOGLE_STUDIO_APIKEY` | いいえ | Google AI Studio の API キー。ログには出さない。空なら Decisions はオフ |
| `LUNARIA_DECISION_API_KEY` | いいえ | 古い名前。`GOOGLE_STUDIO_APIKEY` が空のときだけ読む。起動時に非推奨と一度だけ知らせ、値は出さない |
| `LUNARIA_DECISION_MODEL` | いいえ | 既定 `gemini-decision-2` |
| `LUNARIA_DECISION_MODE` | いいえ | `off` / `shadow` / `live`。未設定でキーがあれば `live`、無ければ `off` |
| `LUNARIA_DECISION_MIN_CONFIDENCE` | いいえ | 既定 `0.7`。noul が `1-この値` とこの値のあいだ、choice の confidence がこれ未満なら LLM に戻す。記憶の要否だけは 0.9 未満を真にしない |
| `LUNARIA_EFFORT_REPLY` | いいえ | 本文。既定 `medium` |
| `LUNARIA_EFFORT_TOOLS` | いいえ | ツールループ。既定 `medium` |
| `LUNARIA_EFFORT_MEMORY` | いいえ | 夜間バッチ。既定 `low`。モデルは返答と同じ |
| `OPENCODE_USAGE_URL` | いいえ | 既定 `https://opencode.ai/inference/go/v1/usage`。空にすると利用量の照会をしない。Mistral など OpenCode 以外では空にする |
| `OPENCODE_FALLBACK_MODEL` | いいえ | 429 や 5xx の再試行先。空なら同じモデルをもう一度 |
| `OPENCODE_FALLBACK_BASE_URL` | いいえ | 代替の OpenAI 互換 URL。空なら同じホスト |
| `OPENCODE_FALLBACK_API_KEY` | いいえ | 空なら `OPENCODE_API_KEY` |
| `TAVILY_API_KEY` | 検索を使うとき | 無いときは検索ツールだけ失敗する |
| `LUNARIA_SEARCH_PROVIDER` | いいえ | 既定 `tavily` |
| `SUPABASE_URL` | 記憶を使うとき | `https://<ref>.supabase.co` |
| `SUPABASE_SERVICE_ROLE_KEY` | 記憶を使うとき | Bot だけが持つ。ブラウザや公開設定に置かない |
| `LUNARIA_ALLOWED_CHANNELS` | はい（運用時） | チャンネル ID |
| `LUNARIA_HISTORY_LIMIT` | いいえ | 既定 100。10〜200 |
| `LUNARIA_SEARCH_HITS` | いいえ | 既定 100。サーバー内検索の件数。25〜200 |
| `LUNARIA_GAP_SOFT_MINUTES` | いいえ | 既定 30。以上で曖昧帯 |
| `LUNARIA_GAP_HARD_MINUTES` | いいえ | 既定 60。以上で硬く切る |
| `LUNARIA_MAX_REPLY_CHAIN` | いいえ | 既定 10。最大 10 |
| `LUNARIA_MAX_TOKENS` | いいえ | 既定 16000。出力の暴走止め。64〜32768。短さはプロンプトで保つ |
| `LUNARIA_LONG_TIMEOUT_SECONDS` | いいえ | 既定 180。HTML、画像、コード、道具、思考の待ち。30〜600 |
| `LUNARIA_IDLE_TIMEOUT_SECONDS` | いいえ | 既定 30。ストリームでトークンが途切れてよい時間。5〜120 |
| `CF_BR_ACCOUNT_ID` | 画像にするとき | Cloudflare Browser Rendering のアカウント ID。空なら HTML はファイルで渡す |
| `CF_BR_API_TOKEN` | 画像にするとき | 同 API のトークン。ログには出さない |
| `LUNARIA_USER_DAILY_CAP` | いいえ | 既定 50。日本時間の日付 |
| `LUNARIA_GLOBAL_DAILY_CAP` | いいえ | 既定 200 |
| `LUNARIA_MAX_TOOL_LOOPS` | いいえ | 既定 5。最大 5 |
| `LUNARIA_USAGE_CUTOFF_PERCENT` | いいえ | 既定 50。5時間枠がこれを超えたらツールと窓 LLM を止める |
| `LUNARIA_TIMEZONE` | いいえ | 既定 `Asia/Tokyo`。日次上限と夜間バッチの日付 |
| `LUNARIA_INTERJECT` | いいえ | 既定 `true`。名前と続きの窓 |
| `LUNARIA_ALIASES` | いいえ | 追加の呼び名。カンマ区切り。`ルナリア` と `lunaria` は常に入る |
| `LUNARIA_MORNING_PLACES` | いいえ | 朝の雨知らせを初めて置くときの地域。カンマ区切り（例: `東京,大阪`）。空なら置かない。置いたあとは予約の行が地域を持つ |
| `LUNARIA_CONTINUE_MINUTES` | いいえ | 返事のあとに続きを見る分数。既定 3。1〜30 |
| `LUNARIA_CHANNEL_CONTINUE_SECONDS` | いいえ | 同じチャンネルで、返事の直後に他のメンバーの続きを分類へ渡す秒数。既定 90。15〜180。発言者ごとの窓より長くはしない |
| `LUNARIA_INTERJECT_CAP_MINUTES` | いいえ | 回数上限の窓。既定 10 |
| `LUNARIA_INTERJECT_CHANNEL_CAP` | いいえ | その窓でのチャンネルあたりの判断回数。既定 12 |
| `LUNARIA_INTERJECT_USER_CAP` | いいえ | ユーザーあたり。既定 8 |
| `LUNARIA_MENTION_COOLDOWN_MINUTES` | いいえ | 名前だけの言及に返事したあとの休み。既定 15 |
| `LUNARIA_MEMORY_BATCH` | いいえ | 既定 `true`。夜間の要約とメモ |
| `LUNARIA_MEMORY_BATCH_AT` | いいえ | 既定 `04:00`。`LUNARIA_TIMEZONE` の時刻。直前の暦日をまとめる |
| `LUNARIA_MEMORY_NOTE_CAP` | いいえ | メンバーあたりのメモ件数。既定 8。1〜30 |
| `LUNARIA_PROMPTS_DIR` | いいえ | 空なら埋め込みの `prompts/soul.md` などを使う |
| `LUNARIA_EXAMPLE_MIN_SIM` | いいえ | 好まれた返事をプロンプトに入れる余弦類似度。既定 0.8。0より大きく1以下 |
| `LUNARIA_USER_AGENT` | いいえ | 既定 `lunaria-bot/1.0` |
| `LUNARIA_STATUS` | いいえ | カスタムステータス。未設定なら「呼ぶならルナリアって」。空文字なら出さない。`/status set` の保存があればそちらが優先 |
| `LUNARIA_ADMIN_ID` | 関係値やモデルやステータスを直すとき・オーナーを決めるとき | `/relation` と `/model` と `/status` を使える Discord ユーザー ID。この人がオーナーになり、予約の上限が緩く、常にプロンプトに要約が入る。空ならオーナーはいない |
| `LUNARIA_GUILD_ID` | いいえ | スラッシュコマンドを登録するサーバー。空ならグローバル |

OpenCode コンソールの **Extra Usage はオフ**にする。枠を超えた分を残高へ回すスイッチは、このボットからは付けない。

`OPENCODE_REASONING` はもう使わない。強さは役割ごとの `LUNARIA_EFFORT_*`。モデルが受けない値は、近い受けられる値へ寄せてログする。一覧 API が `reasoning_options` を返さないときは、`hy4-flash-free`（none/high）、`glm-5.3-flash`（low/high/max）、`deepseek-v4.1-flash`（none/low/medium/high/max）、`deepseek-v4-1-flash-1017`（none/low/high/max）の表を使い、それ以外はそのまま送る。`/model show` は寄せたあとの値を出す。振り分け役は窓の開始番号、調べものへの分岐、割り込みの判断で共有する。

Mistral を使うときは `OPENCODE_API_KEY` に Mistral のキー、`OPENCODE_BASE_URL` に `https://api.mistral.ai/v1` か `https://api.mistral.ai/openai/v1`、`OPENCODE_MODEL` と `LUNARIA_ROUTER_MODEL` に `deepseek-v4-1-flash-1017` を置く。`OPENCODE_USAGE_URL` は空にする。接続先が Mistral のときは `stream_options` を送らず、ツール往復の思考は `reasoning_content` ではなく thinking チャンクで返す。配列の `content` からは本文だけを取り、思考は Discord に出さない。`GET /models` が無いときは `/model list` がその旨を返し、HTTP 402 は利用上限として扱う。

管理者は `/model show` で役割ごとのモデルと強さ、`/model list` で `GET /models` の一覧（約10分キャッシュ、補完にも使う）、`/model set` で切り替える。保存前に短い試し呼び出しをし、失敗したら元のまま。Supabase があれば `companion_settings` に残す。無ければプロセスの中だけで、再起動で環境変数に戻る。`/status set` と `/status clear` も同じ表の `status` キーに残す。新しいマイグレーションは要らない。

各チャンネルには安定した `x-opencode-session`（チャンネル ID）を付ける。応答の `usage.prompt_tokens_details.cached_tokens` と `usage.opencode` はログに残す。

### 機能のスイッチ

| フラグ | 既定 | 状態 |
| --- | --- | --- |
| `LUNARIA_WINDOW_LLM` | `true` | 曖昧な窓だけ追加の LLM を呼ぶ。`false` でギャップ切断だけになる |
| `LUNARIA_ROUTER` / `LUNARIA_TOOLS` | `true` | 調べものの分岐とツール。`LUNARIA_TOOLS=false` でこのルータも止める。割り込み判定とは別 |
| `LUNARIA_INTERJECT` | `true` | 名前と続きの窓。`false` ならメンションと返信だけ |
| `LUNARIA_MEMORY_BATCH` | `true` | 夜間の要約とメモ整理。Supabase が無いときは警告して動かない |
| `LUNARIA_AUTO_APPLY_MEMORY` | `false` | 高信頼の自動適用。未実装。候補の自動承認はしない |

## データベース

既存の Supabase プロジェクトに `companion_` で始まる表だけを作る。

`migrations/001_companion.sql`、`002_relationships.sql`、`003_settings.sql`、`004_batch_runs.sql` をこの順で SQL Editor に貼って、人が実行する。ボットは起動時にこれらのファイルを流さない。002 は関係の帳面、003 は `companion_settings`、004 は夜間バッチの台帳 `companion_batch_runs`（kind、channel_id、member_id、on_date の一意）を足す。004 も手で適用する。未適用のままバッチを動かすと、その夜の書き込みは失敗してログに残る。005 は声かけ、006 は `supabase/migrations/lunaria_006_examples.sql`（`companion_examples` と `match_companion_examples`）。006 も人が適用する。未適用でも返事は続き、例の保存と検索だけ失敗してログに残る。007 は `migrations/007_bootstrap_source.sql` で、初期プロフィールの `source=bootstrap` を許す。未適用のまま `--apply` すると、その書き込みは失敗する。既存のメモは消さない。009 は `migrations/009_schedules.sql` の予約表。010 は `migrations/010_batch_kind_member_notes.sql` で、`companion_batch_runs.kind` に `member_notes` を足す。本番には `lunaria_010_batch_kind_member_notes` として適用済み。ボットは起動時に流さない。

作るもの:

- `companion_members`
- `companion_memory_entries`
- `companion_daily_summaries`
- `companion_memory_candidates`（承認待ち。MVP は書かない）
- `companion_usage_logs`
- `companion_search_memory`（PGroonga の RPC）

PGroonga を `extensions` スキーマに入れる行が先頭にある。拡張の作成に失敗したら、トランザクションごと止まる。

**触ってはいけない既存の表:** `profile`、`voice_sessions`、`pinned_messages`、`totp_services`、`chat_logs`。

RLS は有効にし、`anon` と `authenticated` からは権限を外す。ボットは service_role で PostgREST に HTTPS で届く。データベースへの直接の TCP 接続はしない。

記憶の候補表はマイグレーションに含まれます。ボットはそこへ書きません。

## ビルドとテスト

```bash
go test ./...
go vet ./...
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o lunaria ./cmd/lunaria
```

開発中は、カレントディレクトリの `.env` を読む。

```bash
cp .env.example .env
# 鍵とチャンネル ID を書く
./lunaria
```

ローカルで鍵を試すとき以外は、`.env` をコミットしない。
