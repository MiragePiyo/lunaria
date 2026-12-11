#!/usr/bin/env bash
# GitHub Actions から届いた版を入れる（サーバーの root で動く）。
# lunaria-deploy の authorized_keys の command= からだけ呼ばれる。引数は取らない。
# 標準入力: tar.gz（lunaria（x86_64 の実行ファイル）・prompts/・setup/・migrations/）
# migrations/ は参照用。ここでは適用しない。
set -euo pipefail

OPT_DIR=/opt/lunaria
PREV_DIR=/opt/lunaria.prev
WORK=/var/lib/lunaria-deploy
MAX_BYTES=$((50 * 1024 * 1024))

install -d -o root -g root -m 755 "$WORK"
STAGE="$(mktemp -d "$WORK/stage.XXXXXX")"
trap 'rm -rf "$STAGE" "$STAGE.tgz"' EXIT

head -c "$((MAX_BYTES + 1))" > "$STAGE.tgz"
if [ "$(stat -c %s "$STAGE.tgz")" -gt "$MAX_BYTES" ]; then
  echo "✗ 届いた版が大きすぎる（上限 ${MAX_BYTES} バイト）" >&2
  exit 1
fi

# 一覧は変数に取ってから調べる。grep -q でパイプを途中で閉じると tar が SIGPIPE で落ち、
# pipefail のせいで検査が素通りするため
NAMES="$(tar -tzf "$STAGE.tgz")"
if grep -Eq '(^/|(^|/)\.\.(/|$))' <<<"$NAMES"; then
  echo "✗ 展開先が外に出る項目がある" >&2
  exit 1
fi

VERBOSE="$(tar -tvzf "$STAGE.tgz")"
if grep -Eq '^[hlbc]' <<<"$VERBOSE"; then
  echo "✗ シンボリックリンク・ハードリンク・デバイス項目は拒否する" >&2
  exit 1
fi

tar -xzf "$STAGE.tgz" -C "$STAGE" --no-same-owner --no-same-permissions

for d in prompts setup; do
  [ -d "$STAGE/$d" ] || { echo "✗ $d/ が無い" >&2; exit 1; }
done
[ -f "$STAGE/lunaria" ] || { echo "✗ lunaria が無い" >&2; exit 1; }
# ELF の先頭 4 バイト (7f 45 4c 46) で、実行ファイルかどうかを見る
MAGIC="$(head -c 4 "$STAGE/lunaria" | od -An -tx1 | tr -d ' \n')"
if [ "$MAGIC" != "7f454c46" ]; then
  echo "✗ lunaria が ELF の実行ファイルではない" >&2
  exit 1
fi
# --no-same-permissions で実行ビットが落ちるため、ここで付け直す
chmod 755 "$STAGE/lunaria"
if [ -f "$STAGE/bootstrap-profiles" ]; then
  chmod 755 "$STAGE/bootstrap-profiles"
fi

echo "▸ 入れ替え"
rm -rf "$PREV_DIR"
if [ -d "$OPT_DIR" ]; then cp -a "$OPT_DIR" "$PREV_DIR"; fi
rsync -a --delete "$STAGE/" "$OPT_DIR/"
chown -R root:root "$OPT_DIR"
chmod -R a=rX "$OPT_DIR"

install -o root -g root -m 644 "$OPT_DIR/setup/lunaria.service" /etc/systemd/system/lunaria.service
systemctl daemon-reload
systemctl restart lunaria.service
sleep 15
if systemctl is-active -q lunaria.service; then
  echo "✓ 入れ替えて起動した（戻すときは $PREV_DIR を $OPT_DIR へ）"
  exit 0
fi

echo "✗ 起動しない。前の版へ戻す" >&2
if [ -d "$PREV_DIR" ]; then
  rsync -a --delete "$PREV_DIR/" "$OPT_DIR/"
  chown -R root:root "$OPT_DIR"
  chmod -R a=rX "$OPT_DIR"
fi
systemctl restart lunaria.service
exit 1
