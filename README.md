# Backlog CLI

Backlog をターミナルから操作するためのコマンドラインツールです。

課題の管理、プルリクエスト、Wiki など、Backlog の主要機能をコマンドラインから利用できます。

## インストール

### Go でインストール

```bash
go install github.com/yacchi/backlog-cli/cmd/backlog@latest
```

### GitHub Actions でインストール

ワークフローからは、このリポジトリが提供するセットアップアクション（composite action）で `backlog` を
導入できます。ビルド済みバイナリをダウンロードするだけなので高速で、Go のセットアップは不要です。
対応: Linux / macOS / Windows、`amd64` / `arm64`。

認証情報を `with:` に渡すと setup ステップで環境変数へ設定され、以降のステップは `env:` 指定なしで
`backlog` を実行できます（設定を 1 か所に集約）。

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

`api-key` はログでマスクされます。複数ジョブで共有したい場合は、代わりにジョブ／ワークフローレベルの
`env:`（`BACKLOG_API_KEY` / `BACKLOG_SPACE` / `BACKLOG_DOMAIN` / `BACKLOG_ACCESS_MODE`）に設定しても
同じ効果が得られます。

**inputs**

| 名前              | デフォルト             | 説明                                                                 |
|-----------------|-------------------|--------------------------------------------------------------------|
| `version`       | `latest`          | インストールするバージョン。`0.28.0` / `v0.28.0` / `latest` を受け付ける。           |
| `github-token`  | `${{ github.token }}` | リリース情報の取得・アセットのダウンロードに使うトークン。                                     |
| `verify-checksum` | `true`            | `checksums.txt` によるダウンロードアーカイブの検証を行うか。                             |
| `api-key`       | （空）              | Backlog API キー。設定すると `BACKLOG_API_KEY` として後続ステップへ export（マスク付き）。 |
| `space`         | （空）              | Backlog スペース名。設定すると `BACKLOG_SPACE` として後続ステップへ export。            |
| `domain`        | （空）              | Backlog ドメイン。設定すると `BACKLOG_DOMAIN` として後続ステップへ export。            |
| `access-mode`   | （空）              | `read-only` で書き込み系を無効化。設定すると `BACKLOG_ACCESS_MODE` として export。   |

**outputs**: `version`（インストールしたバージョン）、`path`（`backlog` 実行ファイルの絶対パス）。

#### アクションのバージョン参照（`uses:` の `@` 指定）

CI での参照方法は 3 通りあります。用途に応じて選んでください。

| 方式             | 例                        | 特徴 / 向く用途                                                       |
|----------------|--------------------------|----------------------------------------------------------------|
| 浮動メジャータグ       | `@v0`                    | v0 系列の最新に自動追従（安定版リリースごとに更新）。手軽さ重視。**可変**。                  |
| バージョンタグ        | `@v0.28.0`               | 特定リリースに固定。タグは移動しないため再現性が高い。**推奨のデフォルト**。                 |
| コミット SHA        | `@<40桁のコミットSHA>`         | タグ改ざんの影響を受けない最も厳格な固定。サプライチェーン安全性重視（OpenSSF/Dependabot 推奨）。 |

```yaml
# 浮動メジャータグ（最新に追従・手軽）
- uses: yacchi/backlog-cli@v0

# バージョンタグ（再現性重視）
- uses: yacchi/backlog-cli@v0.28.0

# コミット SHA（最も厳格。コメントでバージョンを併記すると管理しやすい）
- uses: yacchi/backlog-cli@0000000000000000000000000000000000000000  # v0.28.0
```

> `@v0` はリリースのたびに force-push で貼り替わる**可変タグ**です。厳密な再現性やサプライチェーン
> 安全性が必要な場合はバージョンタグか SHA を使ってください。特定バージョンの SHA は
> `git rev-parse v0.28.0^{commit}` で取得できます。Dependabot（`package-ecosystem: github-actions`）を
> 使うと SHA ピン留めの更新も自動化できます。

**注意（2 つのバージョンは別物）**: `uses: ...@REF` は「アクション（`action.yml`）のバージョン」、
`with.version` は「インストールする CLI バイナリのバージョン」を指します。完全な再現性が必要な場合は
両方を固定してください。

```yaml
- uses: yacchi/backlog-cli@v0.28.0
  with:
    version: 0.28.0
```

### Claude Code プラグイン

[Claude Code](https://claude.com/claude-code) から Backlog を操作するためのプラグインも提供しています。
[yacchi/claude-plugins](https://github.com/yacchi/claude-plugins) Marketplace からインストールできます：

```bash
# Marketplace を追加（初回のみ）
/plugin marketplace add yacchi/claude-plugins

# プラグインをインストール
/plugin install backlog-cli
```

プラグインの詳細は [Claude Code プラグイン](#claude-code-プラグイン-1) セクションを参照してください。

## クイックスタート

### 1. 認証方式の選択

Backlog CLI は 2 つの認証方式をサポートしています：

| 方式            | 特徴                  | 設定                          |
|---------------|---------------------|-----------------------------|
| **API Key**   | シンプルで手軽。中継サーバー不要    | Backlog の個人設定から API Key を取得 |
| **OAuth 2.0** | セキュア。API Key の管理が不要 | 中継サーバーの設定が必要                |

### 2. ログイン

#### 方式 A: API Key 認証（推奨・簡単）

中継サーバーの設定なしで、すぐに利用を開始できます。

```bash
backlog auth login
```

対話形式でドメイン（backlog.jp / backlog.com）とスペース名を入力し、API Key を入力します。

API Key は Backlog の個人設定ページから取得できます：
`https://YOUR_SPACE.backlog.jp/EditApiSettings.action`

#### 方式 B: OAuth 2.0 認証

OAuth 2.0 を使用する場合は、事前に中継サーバーの設定が必要です。

```bash
# ログイン（ブラウザが開きます）
backlog auth login
```

初回はブラウザの設定画面で中継サーバーURLとスペース情報を登録します。
事前に設定しておきたい場合は `backlog config set profile.default.relay_server <URL>` を使用できます。

> ⚠️ **セキュリティに関する重要な注意**
>
> 中継サーバーは OAuth 認証フローを仲介し、アクセストークンとリフレッシュトークンにアクセスできます。
> **信頼できない中継サーバーを使用すると、あなたの Backlog アカウントへのアクセス権限が漏洩する危険があります。**
>
> 中継サーバーは必ず以下のいずれかを使用してください：
> - 自分自身でホストしたサーバー
> - 所属組織が運営するサーバー
> - 十分に信頼できる第三者が運営するサーバー
>
> 中継サーバーの構築用コードは本リポジトリの `deploy/` ディレクトリに含まれています（AWS Lambda 用の CDK テンプレート）。

#### 認証情報の保存先

Backlog CLI は API Key や OAuth のトークン保存に **OS Keyring** を利用できます。
デフォルトの `auto` では、keyring が利用できる環境なら keyring を使い、利用できない場合は
`$XDG_CONFIG_HOME/backlog/credentials.yaml` に保存します
（`XDG_CONFIG_HOME` 未設定時は `~/.config/backlog/credentials.yaml`）。

```bash
# keyring を優先して使う
backlog config set profile.default.auth.credential_backend keyring

# 常にファイルへ保存する
backlog config set profile.default.auth.credential_backend file
```

`keyring` を使う場合、秘密情報は OS Keyring に保存され、`credentials.yaml` にはスペース名やドメインなどの metadata のみが保存されます。

#### Relay Config Bundle（組織向け）

Relay Config Bundle は **中継サーバー側で作成・配布する前提** です。
利用者はバンドルをダウンロードして `backlog config import` するだけになります。

##### 1. 中継サーバーの環境変数を設定する

`docs/design/relay-config-bundle.md` の「サーバー側の設定と実装要件」に従って、
サーバー設定 (`server.tenants`) を用意します。

```yaml
server:
  tenants:
    SPACEID_BACKLOG_JP:
      allowed_domain: spaceid.backlog.jp
      jwks: '{"keys":[{"kty":"OKP","crv":"Ed25519","kid":"2025-01","x":"...","d":"..."}]}'
      active_keys: "2025-01"
      info_ttl: 600
      passphrase_hash: "$2a$12$..."
```

JWKS の作成が必要な場合は、以下の Go スニペットで Ed25519 の
「秘密JWK」「公開JWKS」「thumbprint」を生成できます。

```bash
cat <<'EOF' > /tmp/relay-keygen.go
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
)

type jwk struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	Kid string `json:"kid"`
	X   string `json:"x"`
	D   string `json:"d,omitempty"`
}

func main() {
	kid := os.Getenv("KID")
	if kid == "" {
		kid = "2025-01"
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	x := base64.RawURLEncoding.EncodeToString(pub)
	d := base64.RawURLEncoding.EncodeToString(priv.Seed())

	privJWK := jwk{Kty: "OKP", Crv: "Ed25519", Kid: kid, X: x, D: d}
	pubJWK := jwk{Kty: "OKP", Crv: "Ed25519", Kid: kid, X: x}

	canonical := fmt.Sprintf(`{"crv":"%s","kty":"%s","x":"%s"}`, pubJWK.Crv, pubJWK.Kty, pubJWK.X)
	sum := sha256.Sum256([]byte(canonical))
	thumbprint := base64.RawURLEncoding.EncodeToString(sum[:])

	privJSON, _ := json.MarshalIndent(privJWK, "", "  ")
	pubJSON, _ := json.MarshalIndent(map[string][]jwk{"keys": {pubJWK}}, "", "  ")

	fmt.Println("== Private JWK (keep secret) ==")
	fmt.Println(string(privJSON))
	fmt.Println("== Public JWKS ==")
	fmt.Println(string(pubJSON))
	fmt.Println("== Thumbprint ==")
	fmt.Println(thumbprint)
}
EOF

KID=2025-01 go run /tmp/relay-keygen.go
```

##### 2. パスフレーズハッシュの生成

ポータル機能を使用する場合は、パスフレーズのbcryptハッシュを生成して設定に追加します：

```bash
# 引数で指定
backlog config hash your-secret-passphrase

# 対話的入力（パスワードが隠される）
backlog config hash
```

生成されたハッシュを `passphrase_hash` に設定してください。

##### 3. バンドルをダウンロードする

**方法A: セルフサービスポータル（推奨）**

中継サーバーのポータルURLにアクセスし、管理者から提供されたパスフレーズを入力してダウンロードします：

```
https://relay.example.com/portal/spaceid.backlog.jp
```

**方法B: API経由**

```
GET /v1/relay/tenants/<spaceid.backlogdomain>/bundle
```

ダウンロードした ZIP を `backlog config import` で取り込みます。

```bash
backlog config import spaceid.backlog.jp.backlog-cli.zip
```

#### セルフサービスポータル

組織のメンバーが自分でバンドルをダウンロードできるポータル機能を提供しています。

##### 機能

- パスフレーズ認証によるアクセス制御
- テナント情報（スペース、ドメイン、リレーサーバー）の表示
- バンドルのダウンロードボタン

##### ポータルURL

```
https://<relay-server>/portal/<spaceid.backlogdomain>
```

例: `https://relay.example.com/portal/myspace.backlog.jp`

##### 管理者向け設定

1. テナント設定にパスフレーズハッシュを追加:

```yaml
server:
  tenants:
    MYSPACE_BACKLOG_JP:
      allowed_domain: myspace.backlog.jp
      jwks: '{"keys":[...]}'
      active_keys: "2025-01"
      passphrase_hash: "$2a$12$..."  # backlog config hash で生成
```

2. パスフレーズをメンバーに共有

3. メンバーはポータルURLにアクセスし、パスフレーズを入力してバンドルをダウンロード

### 3. プロジェクトの設定（オプション）

リポジトリのルートで以下を実行すると、そのディレクトリでのデフォルトプロジェクトを設定できます：

```bash
backlog project init
```

これにより `.backlog.yaml` ファイルが作成されます：

```yaml
project:
  name: PROJECT_KEY
```

このファイルをリポジトリにコミットすることで、チームメンバーと設定を共有できます。

### 4. 課題の操作

```bash
# 課題一覧を表示
backlog issue list

# 課題の詳細を表示
backlog issue view ISSUE-123

# 課題と関連課題をまとめて表示
backlog issue view ISSUE-123 --related

# 新しい課題を作成
backlog issue create

# 課題にコメントを追加
backlog issue comment ISSUE-123

# 課題をクローズ
backlog issue close ISSUE-123
```

## コマンド一覧

### 認証 (`auth`)

| コマンド          | 説明                                   |
|---------------|--------------------------------------|
| `auth login`  | Backlog にログイン（API Key または OAuth 2.0） |
| `auth logout` | ログアウト                                |
| `auth status` | 認証状態を表示                              |
| `auth me`     | ログイン中のユーザー情報を表示                      |

#### 再ログイン（`--reuse` オプション）

トークンの有効期限が切れた場合など、同じ設定で再ログインしたい場合は `--reuse` オプションを使用します：

```bash
backlog auth login --reuse
# または
backlog auth login -r
```

このオプションを使用すると、前回のログイン設定（認証方式、スペース、ドメイン）をそのまま再利用し、確認プロンプトをスキップします。

#### ブラウザ完結型認証（`--web` オプション）

自動化や、ターミナルでの入力が難しい環境では `--web` オプションを使用できます：

```bash
backlog auth login --web
```

このオプションを使用すると、すべての認証ステップ（ドメイン選択、スペース入力、認証方式選択など）がブラウザ上で行われます。

#### OAuth 認証完了ページの自動クローズ（オプション）

OAuth 認証完了後のブラウザタブを自動で閉じたい場合は、Tampermonkey
等のユーザースクリプトマネージャーをインストールした上で、以下のリンクからユーザースクリプトをインストールしてください：

[Backlog CLI Auto Close をインストール](https://github.com/yacchi/backlog-cli/raw/master/scripts/backlog-cli-auto-close.user.js)

### 課題 (`issue`)

| コマンド                  | 説明         |
|-----------------------|------------|
| `issue list`          | 課題一覧を表示    |
| `issue view <KEY>`    | 課題の詳細を表示   |
| `issue view <KEY> --related` | 課題と関連課題を表示 |
| `issue related <KEY>` | 関連課題を表示   |
| `issue related add <KEY> <RELATED>` | 関連課題を追加 |
| `issue related remove <KEY> <RELATED>` | 関連課題を削除 |
| `issue create`        | 新しい課題を作成   |
| `issue edit <KEY>`    | 課題を編集      |
| `issue close <KEY>`   | 課題をクローズ    |
| `issue comment <KEY>` | コメントを追加・編集 |

`issue create --parent` は課題を親課題の子として作成します。`--parent` を使って親・子・孫の
3 階層で課題を分解できます。`issue edit --parent` で親を変更し、`--remove-parent` で解除できます。

#### コメントの編集

既存のコメントを編集することもできます：

```bash
# コメントIDを指定して編集
backlog issue comment PROJ-123 --edit 12345 --body "Updated comment"
backlog issue comment PROJ-123 --edit 12345 --editor

# 自分の最後のコメントを編集
backlog issue comment PROJ-123 --edit-last --body "Updated comment"
backlog issue comment PROJ-123 --edit-last --editor
```

### プルリクエスト (`pr`)

| コマンド           | 説明            |
|----------------|---------------|
| `pr list`      | プルリクエスト一覧を表示  |
| `pr view <ID>` | プルリクエストの詳細を表示 |

### Wiki (`wiki`)

| コマンド                  | 説明                |
|-----------------------|-------------------|
| `wiki list`           | Wiki ページ一覧を表示     |
| `wiki view <ID>`      | Wiki ページの詳細を表示    |
| `wiki create`         | 新しい Wiki ページを作成   |
| `wiki edit <ID\|名前>`  | Wiki ページを編集       |
| `wiki delete <ID\|名前>` | Wiki ページを削除       |

### ドキュメント (`document`)

| コマンド                                        | 説明                                                         |
|---------------------------------------------|------------------------------------------------------------|
| `document list`                             | ドキュメント一覧を表示（`--sort score\|title\|created\|updated`） |
| `document tree`                             | ドキュメントツリーを表示                                               |
| `document view <ID>`                        | ドキュメントの詳細を表示                                               |
| `document create`                           | 新しいドキュメントを作成                                               |
| `document edit <ID>`                        | タイトル・絵文字・本文を更新                                             |
| `document delete <ID>`                      | ドキュメントを削除                                                  |
| `document comment list <ID>`                | コメント一覧を表示                                                  |
| `document tag add\|remove <ID>`             | タグを追加・削除                                                   |
| `document attachment upload <ID> <ファイル>...` | ドキュメントへファイルを直接添付                                           |
| `document attachment download <ID> <添付ID>`  | 添付ファイルをダウンロード                                              |

ドキュメント ID は文字列です（例: `01HXXXXXXXXXXXXXXXXXXXXXXX`）。

```bash
backlog document edit 01HXXXXXXXXXXXXXXXXXXXXXXX --title "新しいタイトル" --emoji "📘"
backlog document edit 01HXXXXXXXXXXXXXXXXXXXXXXX --content-file README.md
backlog document attachment upload 01HXXXXXXXXXXXXXXXXXXXXXXX design.png spec.pdf -o json
```

API が欠落なく変換できない Markdown は拒否され、ドキュメントは変更されないまま API の理由がエラーに表示されます。

### パッチ編集（課題・Wiki・ドキュメント共通）

`issue edit`・`wiki edit`・`document edit` は共通のパッチフラグで、テキスト本文（課題の説明文 / Wiki のコンテンツ / ドキュメントの本文）を部分的に更新できます。全文を生成・送信する必要がなく、同時編集による変更消失も自動検出します。

#### 検索置換（`--patch`）

JSON で検索・置換のペアを指定します。単体オブジェクトまたは配列を受け付けます。

```bash
# 単一の置換
backlog wiki edit 12345 --patch '{"find":"旧テキスト","replace":"新テキスト"}'
backlog issue edit PROJ-123 --patch '{"find":"Status: Draft","replace":"Status: Done"}'
backlog document edit 01HXXXXXXXXXXXXXXXXXXXXXXX --patch '{"find":"旧テキスト","replace":"新テキスト"}'

# 複数箇所を一度に置換
backlog wiki edit 12345 --patch '[{"find":"v1.0","replace":"v1.1"},{"find":"Draft","replace":"Released"}]'

# ファイルや stdin からパッチを読み込み
echo '[{"find":"A","replace":"B"}]' | backlog wiki edit 12345 --patch-file -
```

対象テキストが見つからない場合はエラーになるため、古い内容を参照していたことを即座に検出できます。

#### 追記・挿入（`--append` / `--prepend`）

既存の内容に触れず、末尾または先頭にテキストを追加します。

```bash
backlog wiki edit 12345 --append "## 新しいセクション"
backlog issue edit PROJ-123 --prepend "> 2024-07-10 更新"
backlog document edit 01HXXXXXXXXXXXXXXXXXXXXXXX --append "## 追記"
```

#### 安全な全文置換（`--safe`）

`--content`/`--body` と併用すると、書き込み前に衝突検出を行います（`document edit` は `--content`/`--content-file` と併用）。衝突があれば三方マージで自動解決を試み、解決できない場合はコンフリクトを報告します。

```bash
backlog wiki edit 12345 --content "新しい内容" --safe
backlog issue edit PROJ-123 --body "新しい本文" --safe
backlog document edit 01HXXXXXXXXXXXXXXXXXXXXXXX --content "新しい内容" --safe
```

#### フォールバック

パッチモードで解決できない場合は、`--safe` なしの従来モード（last-write-wins）がいつでも使えます。

```bash
backlog wiki edit 12345 --content "上書き"
backlog issue edit PROJ-123 --body "上書き"
backlog document edit 01HXXXXXXXXXXXXXXXXXXXXXXX --content "上書き"
```

### プロジェクト (`project`)

| コマンド                 | 説明                    |
|----------------------|-----------------------|
| `project list`       | プロジェクト一覧を表示           |
| `project view <KEY>` | プロジェクトの詳細を表示          |
| `project edit [KEY]` | プロジェクト設定を更新（指定したフラグのみ） |
| `project init`       | 現在のディレクトリにプロジェクト設定を作成 |
| `project current`    | 現在のプロジェクトキーを表示        |

```bash
backlog project edit PROJ --subtasking-enabled --grandchild-issue-enabled
```

孫課題には `--subtasking-enabled` も必要です。プロジェクト管理者権限が必要です。

### 課題種別 (`issue-type`)

課題種別の作成・編集・削除を行います。エイリアス: `type`

| コマンド                         | 説明      |
|------------------------------|---------|
| `issue-type list`            | 種別一覧を表示 |
| `issue-type view <ID\|名前>`   | 種別詳細を表示 |
| `issue-type create`          | 種別を作成   |
| `issue-type edit <ID\|名前>`   | 種別を編集   |
| `issue-type delete <ID\|名前>` | 種別を削除   |

### 設定 (`config`)

| コマンド                       | 説明                           |
|----------------------------|------------------------------|
| `config get <KEY>`         | 設定値を取得                       |
| `config set <KEY> <VALUE>` | 設定値を変更                       |
| `config list`              | すべての設定を表示                    |
| `config path`              | 設定ファイルのパスを表示                 |
| `config import <ZIP>`      | Relay Config Bundle を取り込む   |
| `config hash [PASSPHRASE]` | bcryptハッシュを生成                |
| `config bundle create`     | Relay Config Bundle を作成     |

### Markdown (`markdown`)

Backlog 独自記法から GFM（GitHub Flavored Markdown）への変換をサポートします。

| コマンド               | 説明                       |
|--------------------|--------------------------|
| `markdown logs`    | Markdown 変換ログを表示         |
| `markdown migrate` | プロジェクト全体の Markdown を一括変換 |

#### Markdown マイグレーション

プロジェクト内の課題や Wiki、課題種別テンプレートを Backlog 記法から GFM に変換できます。
作業ディレクトリはデフォルトでカレントディレクトリを使います。

```bash
# 作業ディレクトリを初期化
backlog markdown migrate init DEV

# 変更点のプレビュー
backlog markdown migrate list --diff

# 変換を適用（対話モード）
backlog markdown migrate apply

# 自動適用（確認なし）
backlog markdown migrate apply --auto

# Dry-run（差分だけ表示、Backlog への反映とマージは行わない）
backlog markdown migrate apply --dry-run --auto

# 問題があればロールバック
backlog markdown migrate rollback

# 新規作成分を追加取り込み
backlog markdown migrate snapshot --append
```

作業ディレクトリは Git リポジトリとして扱われ、取得・変換・適用の差分がコミットとして記録されます。

#### 変換ルール

以下の変換ルールがサポートされています：

| ルール ID             | 変換内容                              |
|--------------------|-----------------------------------|
| `heading_asterisk` | `*見出し` → `# 見出し`                  |
| `quote_block`      | `{quote}` → `>`                   |
| `code_block`       | `{code}` → ` ``` `                |
| `emphasis_bold`    | `''bold''` → `**bold**`           |
| `emphasis_italic`  | `'''italic'''` → `*italic*`       |
| `strikethrough`    | `%%strike%%` → `~~strike~~`       |
| `backlog_link`     | `[[label>url]]` → `[label](url)`  |
| `toc`              | `#contents` → `[toc]`             |
| `line_break`       | `&br;` → `<br>`                   |
| `list_plus`        | `+ list` → `1. list`              |
| `list_dash_space`  | `-list` / `--nested` → インデント・空行補正 |
| `table_separator`  | `\|h` などのテーブル補正                   |
| `image_macro`      | `#image(...)` → `![image](...)`   |

#### Unsafe ルールの設定

一部のルールは誤変換のリスクがあるため、デフォルトでは `markdown migrate apply` 時にスキップされます。
これらは設定ファイルの `display.markdown_unsafe_rules` で管理されます：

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

Unsafe ルールを適用するには、設定から該当ルールを削除してください。

### その他

| コマンド         | 説明              |
|--------------|-----------------|
| `rate-limit` | Backlog API のレート制限状況を表示 |
| `star`       | 課題・コメント・Wiki・プルリクエストのスターを管理 |
| `team list`  | Backlog のチーム一覧を表示 |
| `team view <ID>` | Backlog のチーム詳細を表示 |
| `serve`      | OAuth 中継サーバーを起動 |
| `version`    | バージョン情報を表示      |
| `completion` | シェル補完スクリプトを生成   |

## グローバルオプション

| オプション           | 説明                        |
|-----------------|---------------------------|
| `--profile`     | 使用する設定プロファイル名             |
| `-p, --project` | プロジェクトキー                  |
| `-o, --output`  | 出力形式 (`table` または `json`) |
| `-f, --format`  | Go テンプレートで出力をフィルタリング      |
| `--no-color`    | カラー出力を無効化                 |
| `--debug`       | デバッグログを有効化                |

### Go テンプレート出力 (`--format`)

JSON 出力から必要なフィールドだけを抽出できます：

```bash
# 課題キーとサマリーのみを表示
backlog issue list --format '{{range .}}{{.IssueKey}}: {{.Summary}}{{"\n"}}{{end}}'

# 特定のフィールドを取得
backlog issue view PROJ-123 --format '{{.Status.Name}}'
```

## 設定

設定は以下の優先順位で読み込まれます：

1. コマンドライン引数
2. 環境変数
3. `.backlog.yaml`（カレントディレクトリ）
4. `$XDG_CONFIG_HOME/backlog/config.yaml`（グローバル設定、未設定時は `~/.config/backlog/config.yaml`）

### 環境変数

| 変数名               | 説明            |
|-------------------|---------------|
| `BACKLOG_SPACE`   | Backlog スペース名 |
| `BACKLOG_DOMAIN`  | Backlog ドメイン  |
| `BACKLOG_PROJECT` | デフォルトプロジェクトキー |

## シェル補完

### Bash

```bash
backlog completion bash >/etc/bash_completion.d/backlog
```

### Zsh

```bash
backlog completion zsh >"${fpath[1]}/_backlog"
```

### Fish

```bash
backlog completion fish >~/.config/fish/completions/backlog.fish
```

## Claude Code プラグイン

インストール方法は [インストール](#インストール) セクションを参照してください。

### 提供されるスキル

| スキル             | 説明                   |
|-----------------|----------------------|
| `backlog` | 課題・プロジェクト・Wiki・PR・ドキュメント・認証などの操作（課題キー `PROJECT-123` 検出で自動起動） |

### 機能

- **課題キーの自動検出**: ブランチ名やコミットメッセージから課題キーを検出
- **認証状態チェック**: `--quiet` オプションでスクリプト向けの終了コード
- **テキスト形式対応**: プロジェクトの設定に応じた Backlog 記法 / Markdown の使い分け

## 監査ログ

中継サーバー（Relay）と MCP サーバーは、認証イベントやツール呼び出しを `component: "audit"` の構造化ログとして出力します。すべてのログに `requestId` が付与されるため、アクセスログ・監査ログ・ツール詳細ログを横断的に追跡できます。

### ログフォーマット

```json
{"level":"info","ts":"2026-06-15T01:05:00.689Z","requestId":"57ffbf7f-...","component":"audit","action":"tool_call","tool":"backlog_query","result":"success","duration_ms":123,"tenant":"myspace.backlog.jp","userEmail":"user@example.com"}
```

### 監査アクション一覧

#### MCP サーバー

| action | トリガー | 説明 |
|---|---|---|
| `dcr` | `POST /mcp/register` | Dynamic Client Registration |
| `authorize` | `GET /mcp/authorize` | OAuth 認可ページ表示 |
| `callback` | `GET /mcp/authorize/callback` | Backlog からのコールバック受信 |
| `complete` | `POST /mcp/authorize/complete` | 全スペース認可完了 |
| `token_exchange` | `POST /mcp/token` | 認可コード → トークン発行 |
| `token_refresh` | `POST /mcp/token` | リフレッシュトークンによる更新 |
| `tool_call` | MCP ツール実行 | `backlog_query`, `backlog_mutate` 等のツール呼び出し |

#### Relay サーバー

| action | トリガー | 説明 |
|---|---|---|
| `auth_start` | `GET /auth/start` | CLI OAuth フロー開始 |
| `auth_callback` | `GET /auth/callback` | Backlog からのコールバック受信 |
| `token_exchange` | `POST /auth/token` | 認可コード → トークン交換 |
| `token_refresh` | `POST /auth/token` | リフレッシュトークンによる更新 |
| `access_denied` | 各エンドポイント | アクセス制御による拒否 |
| `portal_verify` | `POST /api/v1/portal/verify` | ポータルパスフレーズ検証 |
| `portal_download` | `POST /api/v1/portal/:name/bundle` | ポータル経由バンドルダウンロード |
| `portal_provision` | `POST /api/v1/portal/:name/provision` | プロビジョニングキー発行 |
| `relay_bundle` | `GET /v1/relay/tenants/:name/bundle` | 設定バンドルダウンロード |
| `bundle_auth` | バンドル認証ミドルウェア | バンドルトークン検証 |

### 共通フィールド

| フィールド | 説明 |
|---|---|
| `requestId` | リクエスト相関 ID（Lambda 環境では `x-amzn-request-id` を再利用） |
| `component` | 常に `"audit"` |
| `action` | 上記アクション名 |
| `result` | `"success"` または `"error"` |
| `space` | Backlog スペースホスト |
| `userEmail` | ユーザーのメールアドレス |
| `clientName` | MCP クライアント名 |
| `clientIp` | クライアント IP アドレス |
| `error` | エラーメッセージ（エラー時のみ） |

### CloudWatch Logs Insights クエリ例

```
filter component = "audit"
| fields @timestamp, requestId, action, result, tool, space, userEmail, clientName, clientIp, error
| sort @timestamp desc
| limit 100
```

## ライセンス

Apache License 2.0

## 関連リンク

- [Backlog](https://backlog.com/)
- [Backlog API ドキュメント](https://developer.nulab.com/ja/docs/backlog/)
