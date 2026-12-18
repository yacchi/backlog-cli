# Backlog CLI

[Backlog](https://backlog.com/) をターミナルと AI エージェントから操作するための CLI です。
組織に展開するための **Remote MCP サーバー**と **OAuth 中継サーバー**も含みます。

- **エンジニア**は `backlog` コマンドで、gh と同じ感覚で課題・PR・Wiki・ドキュメントを扱えます。
- **非エンジニア**も、claude.ai や Claude Desktop に URL を 1 つ追加してログインするだけで、会話から Backlog を操作できます。
- **運用者**は 1 回のデプロイで、利用者に Client Secret や API キーを配らずに、組織全体へ OAuth で展開できます。

## 特長

- **URL を追加するだけの Remote MCP コネクタ**: 利用者に必要なのはブラウザでのログインだけです。トークンは暗号化してクライアント側に持たせるので、サーバーに DB は要りません。
- **Client Secret を配らない OAuth**: Secret は中継サーバーだけが持ちます。署名付きの設定バンドルで、CLI は組織が認めた中継サーバーにしか接続しません。
- **組織としての制御**: MCP から実行できるコマンドをテナントごとに allow / deny で絞れます。書き込みを止める read-only モードと監査ログもあります。
- **AI が安全に書き換えられる編集**: 本文の検索置換・追記と、三方マージによる衝突検出（[パッチ編集](#パッチ編集課題wikiドキュメント共通)）があります。全文を生成し直さずに直せて、同時編集で変更が消えることも防ぎます。
- **Backlog 記法から Markdown への移行**: プロジェクト全体の課題・Wiki を GFM に一括変換し、ロールバックもできます。
- **単体バイナリ**: Go 製で Node.js などのランタイムは不要です。Homebrew と GitHub Actions に対応しています。

## 他のツールとの違い

Backlog には Nulab のリポジトリで公開されている CLI [bee](https://github.com/nulab/bee) と
[Backlog MCP Server](https://github.com/nulab/backlog-mcp-server) があります（いずれも有志開発で、公式サポートの対象外）。
2026 年 12 月時点の比較です。

| | Backlog CLI（本リポジトリ） | bee | Backlog MCP Server |
|---|---|---|---|
| 形態 | CLI + Remote MCP + OAuth 中継 | CLI | MCP サーバー |
| 動作環境 | 単体バイナリ | Node.js 20.18+ | Node.js / Docker |
| OAuth | 中継サーバーが Secret を保持し、利用者は不要 | 利用者が Client ID / Secret を環境変数で持つ | 自前でホストする。1 組織のみ、トークンはメモリ保持 |
| claude.ai から使う | URL を追加してログインするだけ | — | 自前で HTTP サーバーを公開する |
| コマンドの制限 | テナントごとの allow / deny、read-only | — | toolset 単位で有効化 |
| 監査ログ | あり | — | — |
| 本文の部分編集・衝突検出 | あり | 全文置換 | 全文置換 |
| Backlog 記法 → Markdown 変換 | あり | — | — |
| リポジトリとの紐付け | `.backlog.yaml` | 環境変数 | — |

**選び方の目安**: 個人が API キーでターミナルから使うだけなら、bee でも十分です。
組織のメンバー（非エンジニアを含む）に OAuth で展開したい、AI エージェントに安全に書き込ませたい、という場合は本リポジトリが向いています。

## 構成

```
                         ┌────────────────────────── 中継サーバー（組織で 1 つデプロイ）──┐
 claude.ai / Desktop ───►│  Remote MCP サーバー ──► backlog CLI ──┐                     │
 Claude Code             │                                        ├──► Backlog API      │
                         │  OAuth 中継（Client Secret を保持）     │                     │
 backlog CLI ───────────►│  配布ポータル（署名付き設定バンドル）    │                     │
                         └────────────────────────────────────────┴─────────────────────┘
```

API キーで使う場合、CLI は中継サーバーなしで Backlog API に直接アクセスします。

## はじめかた

### claude.ai / Claude Desktop から使う

組織の運用者から MCP の URL（例: `https://relay.example.com/mcp`）を受け取り、コネクタとして追加します。

- **claude.ai / Claude Desktop**: 設定 → コネクタ → カスタムコネクタを追加 → URL を入力
- **Claude Code**: `claude mcp add --transport http backlog https://relay.example.com/mcp`

初回の利用時にブラウザが開くので、Backlog にログインすれば完了です。あとは「自分の担当課題を一覧にして」のように会話で依頼できます。

運用者向けのデプロイ手順は [運用者ガイド](docs/guides/operator-guide.md) を参照してください。

### CLI をインストールする

```bash
# Homebrew
brew install yacchi/tap/backlog-cli

# Go
go install github.com/yacchi/backlog-cli/cmd/backlog@latest
```

ビルド済みバイナリは [Releases](https://github.com/yacchi/backlog-cli/releases) からも取得できます。

### ログインする

```bash
backlog auth login
```

対話形式でドメイン（backlog.jp / backlog.com）、スペース名、認証方式を選びます。

| 方式 | 向いている場面 | 準備 |
|---|---|---|
| **OAuth 2.0** | 組織で展開している場合 | 運用者が配布する設定バンドルを取り込む（下記） |
| **API Key** | 個人で手軽に使う場合、CI | Backlog の個人設定で API Key を発行する（`https://YOUR_SPACE.backlog.jp/EditApiSettings.action`） |

組織の配布ポータルから設定バンドルをダウンロードした場合は、先に取り込みます。

```bash
backlog config import myspace.backlog.jp.backlog-cli.zip
backlog auth login
```

> ⚠️ 中継サーバーはアクセストークンを扱えます。自分でホストしたもの、所属組織が運営するもの、
> 十分に信頼できる第三者のものだけを使ってください。設定バンドルを使うと、CLI はバンドルに含まれる中継サーバーしか信頼しなくなります。

#### 認証情報の保存先

API Key や OAuth のトークンは **OS Keyring** に保存できます。既定の `auto` では、keyring が使える環境なら keyring に、
使えなければ `$XDG_CONFIG_HOME/backlog/credentials.yaml`（未設定時は `~/.config/backlog/credentials.yaml`）に保存します。

```bash
# keyring を優先して使う
backlog config set profile.default.auth.credential_backend keyring

# 常にファイルへ保存する
backlog config set profile.default.auth.credential_backend file
```

`keyring` の場合、`credentials.yaml` にはスペース名やドメインなどのメタデータだけが保存されます。

### リポジトリとプロジェクトを紐付ける（任意）

リポジトリのルートで実行すると `.backlog.yaml` が作られ、そのディレクトリでの既定プロジェクトになります。

```bash
backlog project init
```

```yaml
project:
  name: PROJECT_KEY
```

このファイルをコミットすれば、チームで設定を共有できます。

### 基本的な操作

```bash
backlog issue list --mine                 # 自分の担当課題
backlog issue view PROJ-123 --related     # 課題と関連課題
backlog issue create                      # 課題を作成（対話）
backlog issue comment PROJ-123            # コメントを追加
backlog issue comment list PROJ-123 -L 30 # コメント一覧（既定20件、0で全件）
backlog issue close PROJ-123              # クローズ
backlog issue list --involved @me -p all  # 担当・作成した課題をプロジェクト横断で
backlog activity list --since 2026-12-01  # 自分のアクティビティ
backlog status                            # 自分の状況のサマリー
```

## AI エージェントから使う

### Claude Code プラグイン

[yacchi/claude-plugins](https://github.com/yacchi/claude-plugins) Marketplace から、CLI の使い方を教えるスキルを入れられます。

```bash
/plugin marketplace add yacchi/claude-plugins
/plugin install backlog-cli
```

- `backlog` スキル: 課題・プロジェクト・Wiki・PR・ドキュメントなどの操作。課題キー（`PROJECT-123`）を検出すると自動で起動します
- ブランチ名やコミットメッセージから課題キーを検出します
- プロジェクトの設定に合わせて、Backlog 記法と Markdown を使い分けます

### Remote MCP サーバー

ローカルに CLI がない環境（claude.ai、非エンジニアの PC）向けです。[claude.ai / Claude Desktop から使う](#claudeai--claude-desktop-から使う) を参照してください。
MCP のツールは内部で `backlog` CLI を実行するので、CLI でできることはそのまま MCP からも使えます。

### 重複作成を防ぐ（作成結果・dry-run・冪等作成）

エージェントが作成結果を読み落として `create` を再実行し、同じ課題を二重に作る事故を防ぐ仕組みがあります。
詳細は [docs/design/agent-safety.md](docs/design/agent-safety.md) を参照してください。

- MCP モード（`BACKLOG_MCP_MODE=1`、MCP サーバーからの実行）では、作成系コマンドが結果を 1 行の JSON で返します（例: `{"issueKey":"QQA-3397","id":123,"url":"https://example.backlog.jp/view/QQA-3397","created":true}`）。`created:false` は既存の課題を返したことを示します。`-o json` / `--json` / `--format`（MCP モードでは `--jq` も）を指定すると従来どおりオブジェクト全体を出力します。MCP モード以外の出力は変わりません
- `--dry-run` は名前解決の GET だけを行い、送信するはずのリクエストを JSON で表示します（データは変更しません）。作成系コマンド（`issue` / `issue-type` / `category` / `milestone` / `wiki` / `document` / `pr` の `create`）と `issue edit` / `issue close` / `issue reopen` / `issue delete` / `issue comment`（追加・編集・削除）で使えます。読み取り専用の MCP ツール `backlog_query` からも実行できます
- `issue create --idempotency-key <キー>` は、同じキーを持つ課題がプロジェクトにあれば作成せずにその課題を返します（キーは説明文の末尾に不可視のマーカーとして残ります）。`--dedupe-by title` は同じタイトルの未完了課題があれば作成しません
- MCP モードでは、`--dedupe-by` も `--idempotency-key` も指定しないとき、同じタイトル・種別・担当者・親の未完了課題を自分が 10 分以内に作成していれば、作成せずに `created:false` で返します。`--dedupe-by none` で無効にできます
- 作成した課題キーを取り出すときは `--json issueKey --jq .issueKey` を使います（`--jq` だけでは MCP モード以外はテキスト出力のままです）

```bash
key=$(backlog issue create -p PROJ --title "ログイン不具合" --type バグ \
    --idempotency-key login-bug-20261218 --json issueKey --jq .issueKey)
echo "$key"   # PROJ-123
```

## GitHub Actions

ビルド済みバイナリをダウンロードするセットアップアクションです（Linux / macOS / Windows、`amd64` / `arm64`）。Go のセットアップは不要です。

```yaml
- uses: yacchi/backlog-cli@v0
  with:
    api-key: ${{ secrets.BACKLOG_API_KEY }}
    space: your-space
    domain: backlog.jp            # backlog.jp または backlog.com
    access-mode: read-only        # 任意: 書き込み系コマンドを無効化
- run: backlog issue list --json   # env 指定不要
- run: backlog issue view ABC-1
```

`with:` に渡した認証情報は以降のステップの環境変数になります。`api-key` はログでマスクされます。
複数ジョブで共有したい場合は、ジョブやワークフローの `env:` に `BACKLOG_API_KEY` / `BACKLOG_SPACE` / `BACKLOG_DOMAIN` / `BACKLOG_ACCESS_MODE` を設定しても同じです。

**inputs**

| 名前 | デフォルト | 説明 |
|---|---|---|
| `version` | `latest` | インストールするバージョン。`0.28.0` / `v0.28.0` / `latest` を受け付ける |
| `github-token` | `${{ github.token }}` | リリース情報の取得・アセットのダウンロードに使うトークン |
| `verify-checksum` | `true` | `checksums.txt` でダウンロードしたアーカイブを検証するか |
| `api-key` | （空） | Backlog API キー。`BACKLOG_API_KEY` として export（マスク付き） |
| `space` | （空） | Backlog スペース名。`BACKLOG_SPACE` として export |
| `domain` | （空） | Backlog ドメイン。`BACKLOG_DOMAIN` として export |
| `access-mode` | （空） | `read-only` で書き込み系を無効化。`BACKLOG_ACCESS_MODE` として export |

**outputs**: `version`（インストールしたバージョン）、`path`（`backlog` 実行ファイルの絶対パス）。

#### バージョンの指定

| 方式 | 例 | 特徴 |
|---|---|---|
| 浮動メジャータグ | `@v0` | v0 系列の最新に追従する。手軽だが**可変**（リリースごとに force-push で貼り替わる） |
| バージョンタグ | `@v0.28.0` | 特定リリースに固定。**推奨** |
| コミット SHA | `@<40桁のSHA>` | タグ改ざんの影響を受けない最も厳格な固定。`git rev-parse v0.28.0^{commit}` で取得できる |

`uses: ...@REF` は「アクションのバージョン」、`with.version` は「インストールする CLI のバージョン」で、別物です。
完全な再現性が必要なら両方を固定してください。

## コマンド一覧

| グループ | 主なサブコマンド |
|---|---|
| `auth` | `login` / `logout` / `status` / `me`（`whoami` でも可） |
| `issue` | `list` / `view` / `create` / `edit` / `close` / `reopen` / `delete` / `comment`（`comment list` で一覧） / `related` / `attachment` / `status` |
| `pr` | `list` / `view` / `create` / `edit` / `comment` / `merge` / `close` / `attachment` |
| `wiki` | `list` / `view` / `create` / `edit` / `delete` / `attachment` |
| `document` | `list` / `tree` / `view` / `create` / `edit` / `delete` / `comment` / `tag` / `attachment` |
| `project` | `list` / `view` / `edit` / `init` / `current` |
| `issue-type` / `category` / `milestone` | 一覧・作成・編集・削除 |
| `status` / `priority` / `resolution` / `custom-field` | 一覧 |
| `user` / `team` | 一覧・詳細 |
| `notification` | `list` / `read` |
| `watching` | `list` / `add` / `remove` |
| `star` | `add` / `remove` / `list` / `count` |
| `activity` | `list`（ユーザーのアクティビティ） |
| `repo` | `list` / `view`（Git リポジトリ） |
| `file` | `list` / `download`（共有ファイル） |
| `space` | `attachment upload` |
| `rate-limit` | API のレート制限状況 |
| `api` | 任意の Backlog API を認証付きで呼ぶ |
| `markdown` | Backlog 記法から GFM への移行 |
| `ai` | 課題要約プロンプトの最適化 |
| `config` / `profile` | 設定・プロファイル・設定バンドル |
| `completion` / `version` | シェル補完・バージョン |

各コマンドの詳細は `backlog <command> --help` で確認できます。以下は補足が必要なものです。

### 認証 (`auth`)

```bash
backlog auth login --reuse   # 前回と同じ設定（認証方式・スペース・ドメイン）で再ログイン
backlog auth login --web     # すべての入力をブラウザで行う
```

OAuth 認証完了後のブラウザタブを自動で閉じたい場合は、Tampermonkey 等のユーザースクリプトマネージャーを入れた上で
[Backlog CLI Auto Close](https://github.com/yacchi/backlog-cli/raw/master/scripts/backlog-cli-auto-close.user.js) をインストールしてください。

### 課題 (`issue`)

`issue create --parent` は課題を親課題の子として作成します。親・子・孫の 3 階層まで分解できます。
`issue edit --parent` で親を変更し、`--remove-parent` で解除します。

```bash
backlog issue related PROJ-123                 # 関連課題を表示
backlog issue related add PROJ-123 PROJ-456    # 関連課題を追加
backlog issue related remove PROJ-123 PROJ-456 # 関連課題を削除

# コメントの編集
backlog issue comment PROJ-123 --edit 12345 --body "Updated comment"
backlog issue comment PROJ-123 --edit-last --editor   # 自分の最後のコメントをエディタで編集

# 送信せずに解決済みのリクエストを確認 / 再実行しても二重に作らない
backlog issue create -p PROJ --title "ログイン不具合" --type バグ --dry-run
backlog issue create -p PROJ --title "ログイン不具合" --type バグ --idempotency-key login-bug-20261218
```

### ドキュメント (`document`)

ドキュメント ID は文字列です（例: `01HXXXXXXXXXXXXXXXXXXXXXXX`）。

```bash
backlog document edit 01HXXXXXXXXXXXXXXXXXXXXXXX --title "新しいタイトル" --emoji "📘"
backlog document edit 01HXXXXXXXXXXXXXXXXXXXXXXX --content-file README.md
backlog document attachment upload 01HXXXXXXXXXXXXXXXXXXXXXXX design.png spec.pdf -o json
```

API が欠落なく変換できない Markdown は拒否され、ドキュメントは変更されません。エラーには API が返した理由が表示されます。

### プロジェクト (`project`)

```bash
backlog project edit PROJ --subtasking-enabled --grandchild-issue-enabled
```

孫課題には `--subtasking-enabled` も必要です。プロジェクト管理者権限が必要です。

### パッチ編集（課題・Wiki・ドキュメント共通）

`issue edit`・`wiki edit`・`document edit` は共通のフラグで、本文（課題の説明文 / Wiki のコンテンツ / ドキュメントの本文）を部分的に更新できます。
全文を生成・送信する必要がなく、同時編集による変更の消失も検出します。

#### 検索置換（`--patch`）

JSON で検索・置換のペアを指定します。単体のオブジェクトと配列を受け付けます。

```bash
backlog wiki edit 12345 --patch '{"find":"旧テキスト","replace":"新テキスト"}'
backlog issue edit PROJ-123 --patch '{"find":"Status: Draft","replace":"Status: Done"}'

# 複数箇所を一度に置換
backlog wiki edit 12345 --patch '[{"find":"v1.0","replace":"v1.1"},{"find":"Draft","replace":"Released"}]'

# ファイルや stdin から読み込む
echo '[{"find":"A","replace":"B"}]' | backlog wiki edit 12345 --patch-file -
```

対象のテキストが見つからない場合はエラーになるので、古い内容を前提にしていたことにすぐ気付けます。

#### 追記・挿入（`--append` / `--prepend`）

```bash
backlog wiki edit 12345 --append "## 新しいセクション"
backlog issue edit PROJ-123 --prepend "> 2024-07-10 更新"
```

#### 安全な全文置換（`--safe`）

`--content` / `--body` と併用すると、書き込み前に衝突を検出します。衝突があれば三方マージで自動解決を試み、
解決できなければコンフリクトを報告します（`document edit` は `--content` / `--content-file` と併用）。

```bash
backlog wiki edit 12345 --content "新しい内容" --safe
backlog issue edit PROJ-123 --body "新しい本文" --safe
```

`--safe` を付けなければ、従来どおり後勝ちで上書きします。

### Markdown 移行 (`markdown`)

プロジェクト内の課題・Wiki・課題種別テンプレートを、Backlog 記法から GFM に一括変換します。
作業ディレクトリは Git リポジトリとして扱われ、取得・変換・適用の差分がコミットとして記録されます。

```bash
backlog markdown migrate init DEV            # 作業ディレクトリを初期化
backlog markdown migrate list --diff         # 変更点をプレビュー
backlog markdown migrate apply               # 変換を適用（対話）
backlog markdown migrate apply --auto        # 確認なしで適用
backlog markdown migrate apply --dry-run --auto  # 差分の表示だけ
backlog markdown migrate rollback            # ロールバック
backlog markdown migrate snapshot --append   # 新規作成分を追加で取り込む
backlog markdown logs                        # 変換ログ
```

| ルール ID | 変換内容 |
|---|---|
| `heading_asterisk` | `*見出し` → `# 見出し` |
| `quote_block` | `{quote}` → `>` |
| `code_block` | `{code}` → ` ``` ` |
| `emphasis_bold` | `''bold''` → `**bold**` |
| `emphasis_italic` | `'''italic'''` → `*italic*` |
| `strikethrough` | `%%strike%%` → `~~strike~~` |
| `backlog_link` | `[[label>url]]` → `[label](url)` |
| `toc` | `#contents` → `[toc]` |
| `line_break` | `&br;` → `<br>` |
| `list_plus` | `+ list` → `1. list` |
| `list_dash_space` | `-list` / `--nested` → インデント・空行補正 |
| `table_separator` | `\|h` などのテーブル補正 |
| `image_macro` | `#image(...)` → `![image](...)` |

誤変換のリスクがあるルールは、既定で `apply` 時にスキップされます。設定の `display.markdown_unsafe_rules` から削除すると適用されます。

```yaml
display:
  markdown_unsafe_rules:
    - heading_asterisk
    - list_plus
    - list_dash_space
    - table_separator
    - emphasis_bold
    - emphasis_italic
    - strikethrough
```

変換仕様の詳細は [Backlog 記法 → GFM 変換仕様](docs/design/backlog-gfm-conversion.md) を参照してください。

### 設定 (`config`)

| コマンド | 説明 |
|---|---|
| `config get <KEY>` / `config set <KEY> <VALUE>` | 設定値の取得・変更 |
| `config list` | すべての設定を表示 |
| `config path` | 設定ファイルのパスを表示 |
| `config import <ZIP>` | 設定バンドルを取り込む |
| `config bundle create` | 設定バンドルを作成（運用者向け） |
| `config hash [PASSPHRASE]` | ポータル用パスフレーズの bcrypt ハッシュを生成（運用者向け） |

## グローバルオプション

| オプション | 説明 |
|---|---|
| `--profile` | 使用するプロファイル |
| `--space` | スペースのホスト名からプロファイルを選ぶ（例: `myspace.backlog.jp`） |
| `-p, --project` | プロジェクトキー |
| `-o, --output` | 出力形式（`table` / `json`） |
| `--json [fields]` | JSON で出力。`--json issueKey,summary` のようにフィールドを指定でき、省略すると全フィールド |
| `--jq` | jq 式で JSON 出力を絞り込む |
| `-f, --format` | Go テンプレートで出力を整形 |
| `-y, --yes` | 確認プロンプトを省略 |
| `--no-color` | カラー出力を無効化 |
| `--debug` | デバッグログを有効化 |

```bash
backlog issue list --json issueKey,summary
backlog issue list --json --jq '.[] | select(.priority.name == "高") | .issueKey'
backlog issue view PROJ-123 --format '{{.status.name}}'
```

フィールドは `--json=issueKey,summary` とも書けます。`--json` の後ろに小文字の英数字の位置引数（例: `repo view --json backend`）を書くとフィールド指定と解釈されるので、位置引数は `--json` より前に書いてください。
`--format` のテンプレートには JSON 出力と同じキー名（`issueKey`、`status.name` など）を使います。

## 設定

設定は次の優先順位で読み込まれます。

1. コマンドライン引数
2. 環境変数
3. `.backlog.yaml`（カレントディレクトリ）
4. `$XDG_CONFIG_HOME/backlog/config.yaml`（未設定時は `~/.config/backlog/config.yaml`）

| 環境変数 | 説明 |
|---|---|
| `BACKLOG_SPACE` | スペース名 |
| `BACKLOG_DOMAIN` | ドメイン（`backlog.jp` / `backlog.com`） |
| `BACKLOG_PROJECT` | 既定のプロジェクトキー |
| `BACKLOG_API_KEY` | API キー（ログインせずに使う場合、CI など） |
| `BACKLOG_ACCESS_MODE` | `read-only` で書き込み系コマンドを無効化 |
| `BACKLOG_ASSUME_YES` | 確認プロンプトを省略 |

詳細は [設定の設計書](docs/design/config.md) を参照してください。

## シェル補完

```bash
backlog completion bash >/etc/bash_completion.d/backlog          # Bash
backlog completion zsh >"${fpath[1]}/_backlog"                   # Zsh
backlog completion fish >~/.config/fish/completions/backlog.fish # Fish
```

## 組織への展開（運用者向け）

中継サーバー（OAuth 中継・Remote MCP・配布ポータル）のデプロイ、MCP のアクセス制御、設定バンドルの配布、監査ログは
[運用者ガイド](docs/guides/operator-guide.md) にまとめています。AWS には CDK の雛形（[`packages/relay-aws-deploy`](packages/relay-aws-deploy/README.md)）があり、
公開済みのコンテナイメージを使うので Go や Docker は不要です。

## ドキュメント

- [運用者ガイド](docs/guides/operator-guide.md)
- [設計書一覧](docs/design/README.md)（OAuth 中継、Remote MCP、設定バンドル、パッチ編集、記法変換など）

## ライセンス

Apache License 2.0

## 関連リンク

- [Backlog](https://backlog.com/)
- [Backlog API ドキュメント](https://developer.nulab.com/ja/docs/backlog/)
