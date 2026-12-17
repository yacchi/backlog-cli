# 運用者ガイド（組織への展開）

組織のメンバーに Backlog CLI と Remote MCP サーバー（claude.ai / Claude Desktop のコネクタ）を
配布する運用者向けの手順です。利用者向けの使い方はリポジトリ直下の [README](../../README.md) を参照してください。

## 全体像

1 つの中継サーバー（Relay）のデプロイで、次の 3 つを提供します。

| 機能 | 利用者 | 役割 |
|---|---|---|
| OAuth 中継 | CLI 利用者 | Backlog の Client Secret を中継サーバーだけが持ち、CLI の OAuth ログインを代行する |
| Remote MCP サーバー | claude.ai / Claude Desktop / Claude Code の利用者 | URL を追加してブラウザでログインするだけで使える MCP コネクタ |
| 配布ポータル | CLI 利用者 | パスフレーズで保護された画面から、署名付きの設定バンドルを取得する |

利用者に Client Secret や API キーを配る必要はありません。

## デプロイ

| 方式 | パッケージ | 備考 |
|---|---|---|
| AWS（推奨） | [`packages/relay-aws-deploy`](../../packages/relay-aws-deploy/README.md) | CDK の雛形。公開済みコンテナイメージを ECR にコピーするだけで、Go / Docker は不要。シークレットは Secrets Manager で自動生成・ローテーションされる |
| AWS（construct として組み込む） | [`packages/relay-aws`](../../packages/relay-aws/README.md) | 既存の CDK アプリに組み込む場合 |
| Docker | [`packages/relay-docker`](../../packages/relay-docker) | 任意のコンテナ基盤で動かす場合 |
| Cloudflare Workers | [`packages/relay-cloudflare`](../../packages/relay-cloudflare) | OAuth 中継のみ |

事前に、Backlog の「個人設定 → アプリケーション」で OAuth アプリを登録し、Client ID / Client Secret を
控えておきます。リダイレクト URI は `https://<中継サーバー>/auth/callback` です。

### SnapStart（AWS、任意）

MCP の script ツール（`backlog_query_script` / `backlog_mutate_script`）は、初回の呼び出しで Python の
sandbox を起動します。SnapStart を使わない場合、Lambda のコールドスタートのたびにこの起動が走るため、
最初の script 呼び出しに 7〜16 秒ほどかかります。`config.ts` で `snapStart: { enabled: true }` を指定すると、
sandbox の起動を終えた状態を Lambda SnapStart のスナップショットに保存し、コールドスタートでも
1 秒ほどで応答します。

既定は無効です。有効にするかどうかは、利用量と費用で決めてください。

| | 無効（既定） | 有効 |
|---|---|---|
| メモリ（MCP 有効時） | 1769MB | 1024MB |
| 固定費 | なし | スナップショットの保管料。1024MB で月 4 ドル前後（us-east-1 の単価での概算）。呼び出しが無い月もかかる |
| コールドスタートごと | 起動時間分の実行課金 | 復元料（1 回あたり 0.0001 ドル台） |
| 最初の script 呼び出し | 7〜16 秒 | 1 秒前後 |

- **有効にするとよい組織:** 日常的に script ツールを使い、コールドスタートが日に何十回も起きる組織。
  月数ドルで、script の待ち時間が大きく減ります。
- **無効のままでよい組織:** 利用者が少ない、または script ツールをほとんど使わない組織。
  固定費に見合う効果がありません。
- **注意:** 有効・無効を切り替えると Function URL が変わります（有効時はエイリアス `live` に付きます）。
  CloudFront 経由（既定）なら利用者の URL は変わりません。CloudFront を無効にして Function URL を
  直接配っている場合は、配り直しが必要です。

仕組みは [Remote MCP サーバー](../design/remote-mcp-server.md) の「SnapStart」を参照してください。

設計の詳細:

- [OAuth 中継サーバー](../design/oauth-relay-server.md)
- [Remote MCP サーバー](../design/remote-mcp-server.md)
- [Relay Config Bundle](../design/relay-config-bundle.md)

## Remote MCP サーバー

### 利用者への案内

利用者には MCP の URL（`https://<中継サーバー>/mcp`）だけを伝えます。

- **claude.ai**: 設定 → コネクタ → カスタムコネクタを追加 → URL を入力
- **Claude Desktop**: claude.ai と同じくコネクタとして追加する
- **Claude Code**: `claude mcp add --transport http backlog https://<中継サーバー>/mcp`

初回の利用時にブラウザが開き、Backlog にログインすれば完了です。

### 提供するツール

| ツール | 内容 |
|---|---|
| `backlog_help` | CLI のコマンドリファレンス |
| `backlog_query` | 読み取り系の CLI コマンドを実行 |
| `backlog_mutate` | 書き込み系の CLI コマンドを実行 |
| `backlog_query_script` / `backlog_mutate_script` | Python サンドボックスで複数のコマンドをまとめて実行（`script.enabled` のときのみ） |
| `who` | ログイン中のユーザーとスペース。名前・ID・メールで検索すると `user list` 経由で探す（管理者以外は参加プロジェクトのメンバーから検索） |

ツールは内部で `backlog` CLI を実行します。そのため CLI に機能を足せば、MCP からもそのまま使えます。

### アクセス制御

テナント設定の `mcp.cli_access` で、実行を許す CLI コマンドをグロブパターンで制御します。
`deny` は `allow` より優先されます。

```json
{
    "allow": ["*"],
    "deny": ["config *", "auth *"]
}
```

読み取り専用にする例:

```json
{
    "allow": ["issue list *", "issue view *", "pr list *", "pr view *",
              "wiki list *", "wiki view *", "project list *", "project view *",
              "notification list *", "api /api/v2/* -X GET"],
    "deny": []
}
```

詳細は [Remote MCP サーバー設計書](../design/remote-mcp-server.md#テナント設定) を参照してください。

## Relay Config Bundle と配布ポータル

CLI が不正な中継サーバーへ接続しないよう、組織は署名付きの設定バンドル（ZIP）を「信頼の起点」として配布します。
利用者はポータルからバンドルをダウンロードし、`backlog config import` で取り込むだけです。

### AWS でデプロイする場合

`packages/relay-aws-deploy` の `config.ts` でテナントを定義します。署名鍵（JWKS）とパスフレーズは、
省略するとデプロイ時に自動生成され、Secrets Manager に保存されます。手作業での鍵生成は不要です。

### AWS 以外でデプロイする場合

サーバー設定の `server.tenants` を手で用意します。テナントのキーがバンドルの `name` になります。

```yaml
server:
  tenants:
    spaceid.backlog.jp:
      jwks: '{"keys":[{"kty":"OKP","crv":"Ed25519","kid":"2025-01","x":"...","d":"..."}]}'
      active_keys: "2025-01"
      info_ttl: 600
      passphrase_hash: "$2a$12$..."
```

Ed25519 の秘密 JWK・公開 JWKS・thumbprint は、次の Go プログラムで生成できます。

```bash
mkdir -p /tmp/relay-keygen
cat <<'EOF' > /tmp/relay-keygen/main.go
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

KID=2025-01 go run /tmp/relay-keygen/main.go
```

ポータル用パスフレーズの bcrypt ハッシュは CLI で生成します。

```bash
backlog config hash your-secret-passphrase
backlog config hash   # 対話入力（入力は表示されない）
```

### バンドルの配布

1. パスフレーズをメンバーに共有します。
2. メンバーはポータル `https://<中継サーバー>/portal/<スペース>`（例: `https://relay.example.com/portal/myspace.backlog.jp`）を開き、
   パスフレーズを入力してバンドルをダウンロードします。
3. `backlog config import <ダウンロードした ZIP>` で取り込みます。

ポータルを使わず、`GET /v1/relay/tenants/<スペース>/bundle` から直接取得することもできます。
このエンドポイントは自動更新用で無認証です。配布を制限するゲートはポータル側のパスフレーズです。

## 監査ログ

中継サーバーと MCP サーバーは、認証イベントやツール呼び出しを `component: "audit"` の構造化ログとして出力します。
すべてのログに `requestId` が付くため、アクセスログ・監査ログ・ツール詳細ログを横断して追跡できます。

```json
{"level":"info","ts":"2026-06-15T01:05:00.689Z","requestId":"57ffbf7f-...","component":"audit","action":"mcp_tool_call","tool":"backlog_query","result":"success","duration_ms":123,"tenant":"myspace.backlog.jp","userEmail":"user@example.com"}
```

### MCP サーバーのアクション

| action | トリガー | 説明 |
|---|---|---|
| `mcp_dcr` | `POST /mcp/register` | Dynamic Client Registration |
| `mcp_client_resolve` | CIMD などによるクライアント解決 | クライアント解決の失敗 |
| `mcp_authorize` | `GET /mcp/authorize` | OAuth 認可ページ表示 |
| `mcp_callback` | `GET /mcp/authorize/callback` | Backlog からのコールバック受信 |
| `mcp_complete` | `POST /mcp/authorize/complete` | 全スペース認可完了 |
| `mcp_token_exchange` | `POST /mcp/token` | 認可コード → トークン発行 |
| `mcp_token_refresh` | `POST /mcp/token` | リフレッシュトークンによる更新 |
| `mcp_tool_call` | MCP ツール実行 | `backlog_query`, `backlog_mutate` 等のツール呼び出し |
| `mcp_download` | ファイルダウンロード | ダウンロードの記録 |

`mcp_token_exchange` / `mcp_token_refresh` で Backlog からメールアドレスを取れなかったときは、その理由を `user_info_error`（`status 429`、`no_mail_address`、`network_error`、`decrypt_error`）に載せます。更新時に取れなかった場合は、前のトークンのメールアドレスを引き継ぎます。

### mcp_tool_call のフィールド

| フィールド | 説明 |
|---|---|
| `tool` | ツール名 |
| `duration_ms` | 実行時間（ミリ秒） |
| `input_bytes` / `output_bytes` | 入力・出力のバイト数 |
| `category` | ツール側のエラー分類（ある場合のみ） |
| `error` | エラーメッセージ（エラー時のみ） |
| `error_kind` | 正規化したエラー種別（エラー時のみ）。値と判定規則は `docs/design/remote-mcp-server.md` の「ツール呼び出しログと利用状況ビュー」を参照 |

成功時は `error_kind` キー自体がありません。同じ `error_kind` は `component: "tool"` の詳細ログ行にも出力されます。

### 中継サーバーのアクション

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
| `portal_oauth_start` | `GET /portal/:name/auth/start` | ポータルの OAuth ログイン開始 |
| `portal_oauth_login` | `GET /auth/callback`（ポータル用 state の場合） | ポータル OAuth ログインの結果 |
| `portal_logout` | `DELETE /api/v1/portal/session` | ポータルからのログアウト |
| `admin_audit_query` | `GET /api/v1/portal/:name/admin/audit` | 監査ログ照会 |
| `admin_usage_query` | `GET /api/v1/portal/:name/admin/usage` | 利用状況照会 |
| `admin_passphrase_view` | `GET /api/v1/portal/:name/admin/passphrase` | パスフレーズ表示 |
| `admin_passphrase_set` | `PUT /api/v1/portal/:name/admin/passphrase` | パスフレーズ設定 |
| `admin_passphrase_generate` | `POST /api/v1/portal/:name/admin/passphrase/generate` | パスフレーズ生成 |
| `admin_passphrase_clear` | `DELETE /api/v1/portal/:name/admin/passphrase` | パスフレーズ削除 |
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

### 管理画面: 利用状況

- 管理画面 `/portal/<スペース>/admin` の「利用状況」タブ（監査ログとパスフレーズ管理の間）。管理者のみ。
  表示のたびに監査イベント `admin_usage_query` が記録される。
- 期間: 過去7日 / 過去30日（既定 7 日）。日付は JST。期間の開始は JST の日付境界 00:00、終了は現在時刻。
- 表示内容:
  - 期間と合計（呼び出し数・エラー数・ユーザー数）
  - 日別推移（JST 日ごとの呼び出し・エラー・ユーザー数）
  - ユーザー別（呼び出し・エラー率・利用日数・初回/最終利用・よく使うツール上位 3）
  - ツール別（呼び出し・エラー率・ユーザー数・p50/p95 実行時間）
  - エラー種別（件数・影響ユーザー数・最終発生・最新のサンプル最大 3 件）
- サンプルのエラーメッセージと入力は先頭 300 文字に切り詰める。メールアドレスと入力は管理者にのみ表示される。
- 「未分類」= `error_kind` 導入前に記録されたエラー。`userEmail` のない呼び出しは「不明なユーザー」。
  更新時はメールアドレスを引き継ぐため、不明になるのは初回のトークン発行で取れなかった場合（`mcp_token_exchange` の `user_info_error` で確認できる）と、引き継ぎ導入前に発行されたトークンに限られる。
- 一部の集計が失敗・タイムアウトした場合は、そのセクションに注記を出して残りを表示する。
- 利用条件: AWS でログ グループを参照できること（`AUDIT_LOG_GROUP_NAME`、Lambda では `/aws/lambda/<関数名>`）
  かつ MCP が有効であること。満たさない環境では「この環境では利用状況を表示できません（MCP が無効、
  またはログの参照が設定されていません）」と表示される。
- コスト: 1 回の表示で Logs Insights クエリを 6 本並列に実行し、スキャンしたデータ量に応じて課金される
  （20 秒で打ち切り）。集計対象はログ グループ全体（監査ログ検索と同じ）。

### CloudWatch Logs Insights クエリ例

CDK スタックが保存するクエリ（名前は `backlog/<名前>`）:

| 名前 | 内容 |
|---|---|
| `requestId でリクエスト追跡` | リクエスト ID で 1 リクエストのログを追跡 |
| `MCP ユーザー別利用状況` | MCP ツール呼び出しをユーザー別に集計（呼び出し数・エラー数・初回/最終利用） |
| `MCP ツール別利用状況` | ツール別の呼び出し数・エラー数・ユーザー数・p50/p95 実行時間 |
| `MCP エラー種別` | `error_kind` 別のエラー件数・影響ユーザー数・最終発生 |
| `MCP 日別推移（UTC 日区切り）` | 日別の呼び出し・エラー・ユーザー数。UTC 日区切りのため、管理画面（JST）とは日付の区切りが異なる |
| `エンドポイント別レイテンシ` | アクセスログのエンドポイント別リクエスト数・p95・最大値 |
| `監査アクション集計` | 監査イベントの action・result 別件数 |

MCP エラー種別の集計例:

```
filter component = "tool" and level = "error"
| fields coalesce(error_kind, "unclassified") as kind, userEmail, @timestamp
| stats count(*) as occurrences, count_distinct(userEmail) as users, latest(@timestamp) as lastSeen by kind
| sort occurrences desc
| limit 50
```
