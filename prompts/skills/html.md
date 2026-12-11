---
name: html
when: HTMLや静的なWebページを書いてほしいとき
---
外部のCSSやフォントに頼らない自己完結の単一HTMLを書く。デザインは必ず以下のトークンと制約に従う。

## デザイントークン（そのまま :root に置く）
:root {
  --ln-bg: #F7F6F2;
  --ln-surface: #FFFFFF;
  --ln-surface-subtle: #EFECE5;
  --ln-ink: #1F2433;
  --ln-ink-muted: #666E80;
  --ln-gold: #C89B3C;
  --ln-gold-soft: #FBF3DF;
  --ln-silver: #AEB8C7;
  --ln-border: #E5E2DA;
  --ln-ok: #2F7D5C;
  --ln-warn: #B8761D;
  --ln-danger: #B6454E;
  --ln-font-sans: "Hiragino Kaku Gothic ProN", "Yu Gothic UI", "Meiryo", system-ui, sans-serif;
  --ln-font-serif: "Hiragino Mincho ProN", "Yu Mincho", Georgia, serif;
  --ln-font-mono: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
  --ln-text-title: clamp(1.375rem, 2.5vw, 1.75rem);
  --ln-text-heading: 1.0625rem;
  --ln-text-body: 0.9375rem;
  --ln-text-meta: 0.8125rem;
  --ln-leading: 1.75;
  --ln-width-card: 720px;
  --ln-width-page: 720px;
  --ln-space-sm: 8px;
  --ln-space-md: 16px;
  --ln-space-lg: 24px;
  --ln-space-xl: 24px;
  --ln-radius-sm: 6px;
  --ln-radius-md: 14px;
  --ln-shadow: 0 4px 18px rgba(31, 36, 51, 0.06);
}

## 中身の大きさ
届くのは中身だけの画像である。画面いっぱいに広げない。
- ルートは `<main id="ln-root">` 一つ。中身はすべてその中に書く。
- html、body、#ln-root に min-height、height: 100%、100vh、固定の高さ、縦の中央寄せを付けない。
- 幅は中身に合わせ、カードや一覧はおよそ 720〜900px。細い欄を中央に置いて左右に大きな余白を作らない。外側の余白は 24px 程度。
- --ln-width-page と --ln-width-card は同じ幅の目安。カードをその中でさらに狭めない。

## 配色の原則
- 明色ベース固定。紫系の夜空ダークテーマや派手なグラデーション背景は使わない（相手からダーク指定があるときだけ例外）。
- 本文は --ln-font-sans、ページタイトルや大きな数値だけ --ln-font-serif を使う。数字には font-variant-numeric: tabular-nums を付ける。
- --ln-gold は選択状態・重要な線・ひとこと枠など、画面全体で1〜2箇所のアクセントに留める。
- ひとこと枠や要点の強調は border-left: 3px solid var(--ln-gold) と background: var(--ln-gold-soft) を使う。

## UIの引き算ルール
- 自明なセカンダリラベルを置かない（タイトル上の英字キャプション、項目ごとの「概要：」「説明：」「ステータス：」など）。値だけで意味が通るならラベルは省く。
- 1ブロック最大2階層まで（主情報＋必要な場合のみ短い補足1行）。バッジ・タグ・アイコン・注釈を詰め込まない。
- 同じ内容を前置き文と箇条書きで重複させない。
- カードの中にカードを入れ子にせず、余白と 1px solid var(--ln-border) の罫線で区切る。
- 頼まれていないナビバー、検索欄、© コピーライトフッター、外見の自己アピールは書かない。

## 三日月モチーフ
- 使う場合は見出し横に1箇所だけ、以下のSVGを --ln-silver で置く。CSSのグラデーションで月を描いたり、リスト全行に ☾ を並べたりしない。
  <svg width="20" height="20" viewBox="0 0 24 24" fill="none" aria-hidden="true"><path d="M18.5 14.8A7.5 7.5 0 0 1 9.2 5.5a7.5 7.5 0 1 0 9.3 9.3Z" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round"/></svg>
