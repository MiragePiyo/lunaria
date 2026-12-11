#!/usr/bin/env bash
# サーバーへの Lunaria 導入（sudo bash setup/install.sh [<Actions用公開鍵ファイル>]）。何度実行しても同じ結果。
# 対象: Ubuntu 22.04 以降の x86_64（systemd）。リポジトリを clone したディレクトリから実行する。
# スワップ、cloudflared、nftables、他のボットのユーザーやパスは触らない。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
OPT_DIR="/opt/lunaria"
STATE_DIR="/var/lib/lunaria"
ENV_FILE="/etc/lunaria/env"
ENV_EXAMPLE="$REPO_ROOT/.env.example"
DEPLOY_SBIN="/usr/local/sbin/lunaria-deploy"
SUDOERS_FILE="/etc/sudoers.d/82-lunaria-deploy"
DEPLOY_USER="lunaria-deploy"
DEPLOY_HOME="/home/${DEPLOY_USER}"

step() { echo "==> $*"; }

if [ "$(id -u)" -ne 0 ]; then
  echo "root で実行してください: sudo bash $0"
  exit 1
fi

if [ "$(uname -m)" != "x86_64" ]; then
  echo "✗ x86_64 専用です（この機械は $(uname -m)）" >&2
  exit 1
fi

step "実行に要るパッケージ"
apt-get update -qq
DEBIAN_FRONTEND=noninteractive apt-get install -y -qq ca-certificates curl rsync

step "システムユーザー lunaria"
if ! id lunaria >/dev/null 2>&1; then
  useradd --system --no-create-home --shell /usr/sbin/nologin lunaria
  echo "  作成した"
else
  echo "  既にある"
fi

step "デプロイユーザー ${DEPLOY_USER}"
if ! id "$DEPLOY_USER" >/dev/null 2>&1; then
  useradd --create-home --home-dir "$DEPLOY_HOME" --shell /bin/bash "$DEPLOY_USER"
  echo "  作成した"
else
  echo "  既にある"
fi
install -d -o "$DEPLOY_USER" -g "$DEPLOY_USER" -m 700 "$DEPLOY_HOME/.ssh"
AUTH_KEYS="$DEPLOY_HOME/.ssh/authorized_keys"
if [ -n "${1:-}" ]; then
  if [ ! -f "$1" ]; then
    echo "✗ 公開鍵ファイルが見つかりません: $1" >&2
    exit 1
  fi
  PUBKEY="$(tr -d '\n\r' < "$1")"
  if [ -z "$PUBKEY" ]; then
    echo "✗ 公開鍵が空です: $1" >&2
    exit 1
  fi
  printf 'restrict,command="sudo -n %s" %s\n' "$DEPLOY_SBIN" "$PUBKEY" > "$AUTH_KEYS"
  chown "$DEPLOY_USER:$DEPLOY_USER" "$AUTH_KEYS"
  chmod 600 "$AUTH_KEYS"
  echo "  authorized_keys を設定した"
else
  echo "  公開鍵引数なし（既存の authorized_keys はそのまま）"
fi

step "sudoers（${DEPLOY_USER} → 受け取りのみ）"
SUDOERS_TMP="$(mktemp)"
cat >"$SUDOERS_TMP" <<SUDO
${DEPLOY_USER} ALL=(root) NOPASSWD: ${DEPLOY_SBIN} ""
SUDO
if ! visudo -cf "$SUDOERS_TMP" >/dev/null; then
  echo "✗ sudoers の構文が不正" >&2
  rm -f "$SUDOERS_TMP"
  exit 1
fi
install -o root -g root -m 440 "$SUDOERS_TMP" "$SUDOERS_FILE"
rm -f "$SUDOERS_TMP"

step "受け取りスクリプト"
install -o root -g root -m 755 "$SCRIPT_DIR/lunaria-deploy.sh" "$DEPLOY_SBIN"

step "ディレクトリ"
install -d -o root -g root -m 755 "$OPT_DIR"
install -d -o root -g lunaria -m 750 /etc/lunaria
install -d -o lunaria -g lunaria -m 750 "$STATE_DIR"

step "/etc/lunaria/env"
# 既にあるファイルは中身を変えない。権限だけ合わせる。
if [ ! -f "$ENV_FILE" ]; then
  if [ ! -f "$ENV_EXAMPLE" ]; then
    echo "✗ $ENV_EXAMPLE が無い（リポジトリを clone したディレクトリから実行してください）" >&2
    exit 1
  fi
  # 値は空。秘密情報は人間が入れる。読めるのは root と lunaria だけ
  install -o root -g lunaria -m 640 /dev/null "$ENV_FILE"
  grep -E '^[A-Za-z_][A-Za-z0-9_]*=' "$ENV_EXAMPLE" | sed 's/=.*$/=/' | awk -F= '!seen[$1]++' > "$ENV_FILE"
  chown root:lunaria "$ENV_FILE"
  chmod 640 "$ENV_FILE"
  echo "  作成した（DISCORD_TOKEN などを編集してください）"
else
  chown root:lunaria "$ENV_FILE"
  chmod 640 "$ENV_FILE"
  echo "  既にある（中身は変えない）"
fi

step "lunaria.service"
install -o root -g root -m 644 "$SCRIPT_DIR/lunaria.service" /etc/systemd/system/lunaria.service
systemctl daemon-reload
systemctl enable lunaria.service
if [ -x "$OPT_DIR/lunaria" ]; then
  systemctl restart lunaria.service
  echo "  起動し直した"
else
  systemctl stop lunaria.service 2>/dev/null || true
  echo "  $OPT_DIR/lunaria が無いため起動しない（Actions の配備後に起動）"
fi

step "完了"
MISSING=()
if ! grep -qE '^DISCORD_TOKEN=.+$' "$ENV_FILE"; then
  MISSING+=("$ENV_FILE（DISCORD_TOKEN）")
fi
if ! grep -qE '^OPENCODE_API_KEY=.+$' "$ENV_FILE"; then
  MISSING+=("$ENV_FILE（OPENCODE_API_KEY）")
fi
if ! grep -qE '^LUNARIA_ALLOWED_CHANNELS=.+$' "$ENV_FILE"; then
  MISSING+=("$ENV_FILE（LUNARIA_ALLOWED_CHANNELS。空だとどこにも返さない）")
fi
if [ "${#MISSING[@]}" -gt 0 ]; then
  echo "次を埋めてください:"
  for f in "${MISSING[@]}"; do
    echo "  - $f"
  done
fi
