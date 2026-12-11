# 配備

`main` に push すると、GitHub Actions がテストしてからサーバーへ配備します。導入と設定は [setup.md](setup.md) にあります。

`main` への push（または Actions の workflow_dispatch）で、テストのあと静的バイナリと `prompts/`・`setup/`・`migrations/` を tar.gz にしてサーバーへ送る。`migrations/` は同梱するだけです。適用しません。

受け取りはユーザー `lunaria-deploy` だけです。`authorized_keys` の強制コマンドは `sudo -n /usr/local/sbin/lunaria-deploy` で、引数は取れません。root のスクリプトが tar を検査し、`/opt/lunaria` を入れ替えて（直前の版は `/opt/lunaria.prev`）ユニットを再起動します。約15秒後に `active` でなければ前の版へ戻します。他のボットのユーザー、sudoers、パスは変えません。

プロンプトはバイナリに埋め込んであります。`LUNARIA_PROMPTS_DIR` が空ならそれを使います。ファイルで差し替えるときは `/opt/lunaria/prompts` を指定します。

ユニットは `User=lunaria`、`WorkingDirectory=/opt/lunaria`、`ExecStart=/opt/lunaria/lunaria`、`MemoryMax=128M`、`EnvironmentFile=/etc/lunaria/env` です。書き込めるのは `/var/lib/lunaria` だけです。

初期プロフィールは常駐しない。配備後の `/opt/lunaria/bootstrap-profiles` を、同じ `/etc/lunaria/env` で一度だけ実行する。既定は `--dry-run` で、モデルは呼ぶが記憶は書かない。`--apply` は新しい事実だけを足す。007 を適用する前に `--apply` しない。

```bash
sudo -u lunaria /opt/lunaria/bootstrap-profiles --dry-run
sudo -u lunaria /opt/lunaria/bootstrap-profiles --apply
sudo -u lunaria /opt/lunaria/bootstrap-profiles --export-only
```

`--export-only` はモデルもデータベースも使わない。抜粋した発言と、その直前の会話、返信先、解決したメンションを `/tmp/lunaria-bootstrap-export.txt`（権限 0600）へ書く。出力先は `--out`。

チャンネルを絞るときは `--channels id1,id2`。空なら、そのギルドで見えるテキストチャンネルだけ。DM は見ない。メンバーあたり既定 300 件、さかのぼり 90 日、20 件未満は飛ばす。モデル代の上限は `--cost-cap`（既定 0.10 ドル）。

Typst や resvg は、この段階では入れない。

## GitHub

リポジトリの Settings → Secrets and variables → Actions。Variables の `DEPLOY_ENABLED` が `true` になるまで、配備ジョブは走りません。宛先はログに出さないよう、すべて Secrets に入れます。

Variables:

| 名前 | 内容 |
| --- | --- |
| `DEPLOY_ENABLED` | `true` で配備する |

Secrets:

| 名前 | 内容 |
| --- | --- |
| `DEPLOY_HOST` | サーバーのホスト名か IP |
| `DEPLOY_PORT` | SSH のポート。無ければ 22 |
| `DEPLOY_USER` | 無ければ `lunaria-deploy` |
| `DEPLOY_SSH_KEY` | このリポジトリ専用の ed25519 秘密鍵（全文） |
| `DEPLOY_KNOWN_HOSTS` | `ssh-keyscan` の出力。ホスト鍵と照合してから入れる |

## サーバー（初回）

秘密鍵は自分のマシンで作り、サーバーには置きません。

```bash
ssh-keygen -t ed25519 -f "$HOME/.ssh/lunaria_deploy" -C "lunaria-deploy" -N ""
```

公開鍵（`lunaria_deploy.pub`）だけをサーバーへ渡し、リポジトリを clone して導入します。

```bash
git clone https://github.com/MiragePiyo/lunaria.git
cd lunaria
sudo bash setup/install.sh /path/to/lunaria_deploy.pub
```

`/etc/lunaria/env` が既にあれば中身は変えず、所有者を `root:lunaria`、モードを `640` にします。無いときだけ `.env.example` から値を空にした雛形を作ります。`DISCORD_TOKEN` と `OPENCODE_API_KEY` を書いてから配備します。

known_hosts は、鍵を作ったマシンで取ります。

```bash
ssh-keyscan -p 22 <ホスト>
```

出た行を、そのホストの既知の鍵と照合して `DEPLOY_KNOWN_HOSTS` に入れます。秘密鍵の全文を `DEPLOY_SSH_KEY` に入れます。リポジトリには置きません。

初回の配備は `main` への push か、Actions の「CI / Deploy」の workflow_dispatch です。`/opt/lunaria/lunaria` が届くまでサービスは起動しません。
