# ルナリア

> **Lunaria** is a companion chat bot for a small (~10 people) Japanese Discord community, written in Go as a single static binary. It replies to mentions, replies and requests by name, keeps a short follow-up window after it speaks, and uses a cheap router model to decide when to join in. It can search the web, check the weather, set reminders and recurring schedules, and search past messages in the server. Long-term memory (nightly summaries and per-member notes) lives in Supabase. Raw chat logs are never stored.

10人ほどの Discord コミュニティ向けの、チャット向きの同伴ボットです。Go の単一バイナリで動きます。LLM は [OpenCode Go](https://opencode.ai/docs/console/go/) の OpenAI 互換 API を使い、既定のモデルは `deepseek-v4.1-flash` です。

会話の生ログは保存しません。返す直前に Discord から取り、使い終わったら捨てます。

## できること

- **返事:** メンション・返信・名前への依頼（「ルナリア、自己紹介して」）に返す。返事した相手には数分だけ続きの窓が開き、メンションが無くても続きなら返す。名前だけの言及には、振り分けモデルが返すべきと判断したときだけ返す
- **調べもの:** Web 検索、ページの本文の取得、天気（気象庁・Open-Meteo）、計算、サーバー内の過去の発言の検索
- **予約:** 「明日の朝8時にリマインドして」「毎朝7時に雨なら知らせて」などを、一回きりや繰り返しの予約として覚える。再起動しても鳴る
- **記憶:** 夜間に、チャンネルの要約と、話したメンバーのメモを書く。好まれた返事を例として残し、似た場面で参考にする
- **関係値:** メンバーごとに親密度・信頼・呆れ・嫌悪を持ち、話し方を変える。数値はチャットに出さない
- **費用の上限:** ユーザーごと・全体の日次上限と、利用枠が減ったら道具を止める仕組みがある

詳しい動きは [docs/behavior.md](docs/behavior.md) にあります。

## 動かす

必要なもの: Go 1.22 以上、Discord の Bot トークン（Message Content Intent をオン）、OpenCode Go の API キー。任意で Tavily（検索）と Supabase（記憶）。

```bash
cp .env.example .env   # DISCORD_TOKEN・OPENCODE_API_KEY・LUNARIA_ALLOWED_CHANNELS を書く
go test ./...
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o lunaria ./cmd/lunaria
./lunaria
```

| 文書 | 内容 |
| --- | --- |
| [docs/setup.md](docs/setup.md) | Discord アプリケーションの作り方、環境変数の一覧、データベース |
| [docs/behavior.md](docs/behavior.md) | 返事・関係値・予約・検索・プロンプト・失敗したときの見え方 |
| [docs/deploy.md](docs/deploy.md) | GitHub Actions からサーバーへの配備 |

まだ作っていない機能と不具合は [Issues](https://github.com/MiragePiyo/lunaria/issues) で管理しています。

## 構成

```text
cmd/lunaria/           起動
prompts/               人格・名前・運用規則・場面ごとのプロンプト
internal/window/       会話窓
internal/presence/     割り込みの事前フィルタと続きの窓
internal/decide/       返事するかどうかの判定（差し替え可能）
internal/prompt/       キャッシュ用の並び
internal/schema/       JSON の解釈
internal/llm/          OpenCode クライアントとエラー文
internal/pipeline/     返答の手順
internal/batch/        夜間の要約とメモ
internal/tools/        検索、取得、記憶の参照
internal/memory/       PostgREST
internal/schedule/     予約
internal/discordbot/   Gateway
migrations/            人が適用する SQL（配備に同梱するが、自動では適用しない）
setup/                 導入、受け取り、systemd ユニット
.github/workflows/     CI と配備
```

## ライセンス

[MIT](LICENSE)
