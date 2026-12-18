# Remote MCP Server 設計書

## 概要

Backlog CLI の Remote MCP Server は、Claude Desktop / claude.ai / Claude Code から Backlog API にアクセスするためのリモート MCP サーバーです。

**特徴:**
- **ステートレス認証** — ユーザートークンは JWE 暗号化してクライアント側に保持（サーバーに DB 不要）
- **OAuth ログインのみ** — ユーザーは URL を追加してブラウザでログインするだけ
- **組織のツール制御** — テナント設定で CLI コマンドパターンを allow/deny で制御
- **ツール** — `backlog_help`（CLI リファレンス）、`who`、`backlog_query` / `backlog_mutate`（CLI 実行）、`backlog_query_script` / `backlog_mutate_script`（Python sandbox。run_script 有効時のみ）。書き込み系は書き込み可のスペースでのみ出す
- **Skills 拡張** — 作業単位のスキル（`backlog-issues` / `backlog-content` / `backlog-analysis`）を MCP Skills 拡張で配布する（modern 版のみ）
- **`who` ツール** — クエリなしでは `whoami --json`、クエリ（名前・ID・メール）指定時は `user list --json` を実行して検索。管理者以外は参加プロジェクトのメンバーから検索する（フォールバック）

## アーキテクチャ

```
┌──────────────────┐                       ┌──────────────────────────────────┐
│ Claude Desktop   │                       │  MCP Server (独立サービス)        │
│ claude.ai        │  Streamable HTTP      │                                  │
│ Claude Code      │◄─────────────────────►│  MCP OAuth AS + Transport        │
│                  │  Bearer: JWE token     │  backlog CLI + Deno sandbox     │
└──────┬───────────┘                       └────────┬──────────────┬─────────┘
       │  ブラウザでログイン                          │              │
       └──────────────────────────────────┐         │              │
                                          ▼         ▼              ▼
                                     ┌──────────┐  ┌───────────────┐
                                     │  Relay   │  │ Backlog API   │
                                     │  Server  │  └───────────────┘
                                     └──────────┘
```

## MCP プロトコル対応（dual-era）

サーバーは modern 版（`2026-07-28` 以降。バージョン・クライアント識別・capability を
リクエストごとの `_meta` で運ぶ）と legacy 版（`initialize` ハンドシェイクでセッションを
確立する `2025-11-25` 以前）を同一エンドポイントで両対応する。

| 対応バージョン | 位置づけ |
|---|---|
| `2026-07-28` | modern。`server/discover` / `_meta` / `resultType` を使用 |
| `2025-11-25`, `2025-06-18`, `2025-03-26` | legacy。`initialize` でネゴシエート |

### バージョン決定

1. リクエストボディの `_meta["io.modelcontextprotocol/protocolVersion"]`
2. なければ `MCP-Protocol-Version` ヘッダ
3. どちらも無ければ `2025-03-26` とみなす（ヘッダ導入前のクライアント向け。仕様の MAY）

`_meta` とヘッダの両方があって値が異なる場合は `400` + JSON-RPC `-32020`
(`HeaderMismatch`)。未サポートのバージョンは `400` + `-32022`
(`UnsupportedProtocolVersion`, `data.supported` にサポート一覧)。

`initialize`（legacy）はクライアントが要求したバージョンがサポート範囲なら**そのまま返す**。
範囲外なら最新の legacy 版（`2025-11-25`）を返す — legacy クライアントには fall-forward の
手段がないため、返答が唯一の診断情報になる。

### ミラーヘッダの検証

`Mcp-Method` / `Mcp-Name` はボディの `method` / `params.name`（または `params.uri`）を
ミラーしたもの。ロードバランサ等がヘッダで振り分け、サーバーがボディで実行すると
判断根拠がズレるため、**値の不一致は `-32020` で拒否**する。`Mcp-Name` の
`=?base64?<b64>?=` 形式はデコードして比較する。

ヘッダの**欠落は拒否しない**（仕様上は MUST だが、移行途上のクライアントを壊さないため。
不一致だけを拒否すればセキュリティ上の目的は満たせる）。

### `server/discover`

modern では実装が MUST。`supportedVersions` / `capabilities` / `instructions` を返し、
サーバー識別は `_meta["io.modelcontextprotocol/serverInfo"]` に入れる。
バージョン宣言のないリクエストでも応答する（クライアントが era 判定のプローブに使えるように）。

### 応答エンベロープ

modern と判定したリクエストの結果にのみ以下を付与する（legacy 応答は変更しない）:

| フィールド | 値 |
|---|---|
| `resultType` | 常に `"complete"`（MRTR の `input_required` は未使用） |
| `_meta["io.modelcontextprotocol/serverInfo"]` | サーバー名/バージョン |
| `ttlMs` / `cacheScope` | `tools/list` / `prompts/list` は 5 分 / `private`（呼び出し元のトークンに依存するため）、`server/discover` は 1 時間 / `public` |

未実装メソッドは modern では `404` + `-32601`（stray な HTTP 404 と区別できるよう本文に
JSON-RPC エラーを入れる）、legacy では従来どおり `200` + `-32601`。

### 未対応（意図的）

MRTR / tasks 拡張 / `subscriptions/listen` / Roots / Sampling / MCP Logging は未実装。
いずれも 2026-07-28 で新設または deprecated となった機能で、このサーバーが提供していない
ため対応不要。セッション（`Mcp-Session-Id`）と SSE 再開（`Last-Event-ID`）は元から未使用で、
2026-07-28 の削除とすでに整合している。

## Skills 拡張（`io.modelcontextprotocol/skills`、Beta）

ツールの使い方（作業手順・落とし穴）をスキルとして配る。ホストは name / description だけを常駐させ、
本文は該当作業のときに読み込むため、instructions やツール description に書くより常駐コストが小さい。
フラグの正確な構文は引き続き `backlog_help`（`cli-ref` の動的出力）が担う。

### 宣言と対象リクエスト

- modern（`2026-07-28` 以降）のみ。`server/discover` の `capabilities` に
  `extensions["io.modelcontextprotocol/skills"]: {}` と、拡張が必須とする `resources: {}` を載せる
- legacy の `initialize` 応答の capabilities は従来どおり（tools / prompts）。legacy で `skills/*` / `resources/read`
  を呼ぶと未知メソッドと同じ `-32601`
- 仕様が `2026-07-28` 前提で legacy の扱いを定めていないため、legacy には出さない

### メソッド

| メソッド | 内容 |
|---|---|
| `skills/list` | 呼び出し元に見えるスキルの一覧。ページングなし |
| `skills/get` | `params.uri`（`skill://<name>/SKILL.md`）のスキル。未知・非表示は `-32602` |
| `resources/read` | `skill://` URI のファイル本文（`text/markdown` / `text/x-python` / `text/plain`）。それ以外の URI は `-32602` |

`resources/list` / `resources/templates/list` / `resources/directory/read` は実装しない（仕様上不要）。
`skills/list` / `skills/get` の結果には `tools/list` と同じ `ttlMs`（5 分）/ `cacheScope: "private"` を付ける。

各スキルの `resources` は `SKILL.md` を含む全ファイルを `{uri, digest: "sha256:<hex>", size}` で列挙する。
digest / size は UTF-8 の生バイト列で計算する。ホストは読み込み時に照合し、
不一致なら読み込みを拒否するため、`resources/read` が返す本文と必ず一致させる（テストで検査）。
内容が変わるとホスト側のユーザー承認が取り消されるので、頻繁に変わる情報はスキルに入れず instructions / `backlog_help` に置く。

### 表示の絞り込み

script ツールが無効（run_script 未設定）のときは `backlog-analysis` を一覧から外し、その URI も `-32602` にする。
書き込み可否では絞り込まない（承認対象の集合を利用者ごとに変えないため）。

### 内容の管理

```
packages/mcp-server/skills/<name>/...      # スキル本体（SKILL.md と補助ファイル）
packages/mcp-server/skills/includes.json   # リポジトリ内の他ファイルを同梱する対応表
.agent/skills/backlog/references/*.md      # CLI 版スキル（Claude Code プラグイン）と共有する参照資料
packages/mcp-server/src/skills/generated.ts  # 生成物（編集禁止）
```

- `node packages/mcp-server/scripts/gen-skills.ts`（`pnpm --filter @yacchi/backlog-mcp-server gen:skills`）で
  `generated.ts` を再生成してコミットする。実行時にファイルシステムへ依存しないため、relay-runtime の再バンドルにもそのまま載る
- 生成物が古いとテストが失敗する（再生成結果と比較）
- frontmatter は YAML の部分集合（`key: value` と 1 段の `metadata:`）のみ受け付け、`name` はディレクトリ名と一致させる
- パッチ編集・テキスト記法は CLI 版と MCP 版で共有ファイルを使い、二重管理しない。各 `SKILL.md` 本体は呼び出し方
  （Bash か MCP ツールか）が違うため別々に書く

## クライアント登録

| 方式 | 状態 |
|---|---|
| Client ID Metadata Documents (CIMD) | 推奨。`client_id_metadata_document_supported: true` で広告 |
| Dynamic Client Registration (DCR) | 後方互換用に維持（`/mcp/register`、署名 JWS を `client_id` として発行） |

### CIMD

`client_id` が https URL の場合、その URL からクライアントメタデータ文書を取得して検証する
（`src/oauth/cimd.ts`）。文書の `client_id` は URL と完全一致していなければならず、
`redirect_uris` は認可リクエストの `redirect_uri` 照合に使う。

クライアント指定の URL に対してサーバーが外向き通信を行うため、以下で囲い込む:

- https のみ / パス必須 / fragment・credentials 禁止
- IP リテラル・`localhost`・`.local`・`.localhost`・`.internal`・`.home.arpa`・ドット無しホストを拒否
  （リンクローカルのメタデータエンドポイント等への SSRF 防止）
- リダイレクト追跡なし（`redirect: "error"`）、5 秒タイムアウト、32KB 上限、`application/json` 以外を拒否
- `Cache-Control: max-age` を尊重したインメモリキャッシュ（60 秒〜24 時間、既定 5 分、最大 256 エントリ）
- 任意の許可ホストリスト（`cimd.allowed_hosts`、完全一致の正規表現。既定は空＝公開ホストなら許可）

設定例:

```json
{
    "cimd": {
        "enabled": true,
        "allowed_hosts": ["claude\\.ai", ".*\\.anthropic\\.com"]
    }
}
```

`enabled: false` で CIMD を無効化でき、その場合 URL 形式の `client_id` は `invalid_client`
として拒否される（DCR のみ受け付ける）。

### 認可レスポンスの `iss`

認可コードを返すリダイレクト（単一スペースの `/mcp/authorize/callback`、
複数スペースの `/mcp/authorize/complete`）には RFC 9207 の `iss` パラメーターを付与する。
クライアントはコードを交換する前に、記録した issuer と一致するか検証できる（mix-up 攻撃対策）。
AS メタデータでは `authorization_response_iss_parameter_supported: true` として広告する。

### PKCE と認可コードのバインディング（下流：MCP クライアント ↔ 本サーバー）

本サーバーは MCP クライアントに対する認可サーバー (AS) として PKCE (S256) を必須とする。
`/mcp/authorize` は `code_challenge` が無ければ `invalid_request` を返し、`S256` 以外の
`code_challenge_method` を拒否する。

発行する認可コード（JWS）には以下を埋め込み、`/mcp/token` で全て照合する
（`verifyCodeBinding()`）。単一スペースの `/mcp/authorize/callback` と複数スペースの
`/mcp/authorize/complete` の双方で同じクレームを載せる。

| クレーム | 照合内容 |
|---|---|
| `code_challenge` / `code_challenge_method` | `base64url(SHA-256(code_verifier))` と定数時間比較 |
| `client_id` | リクエストの `client_id` と一致すること |
| `redirect_uri` | リクエストの `redirect_uri` と一致すること |

`code_challenge` を持たないコードは**ダウングレードさせず拒否する**（`invalid_grant`）。
認可コードの寿命は 300 秒なので、デプロイ跨ぎで旧形式のコードを受理する必要はない。

未対応: 認可コードの単回利用強制。ステートレス設計のため `jti` と使用済みストアが必要で、
現状は有効期間（300 秒）内の再利用を防げない。

### 上流（本サーバー ↔ Backlog 認可サーバー）で PKCE を使わない理由

Backlog の OAuth 2.0 は PKCE に対応していないため、上流では `code_challenge` を送らず、
`client_secret` を用いた認可コード交換を中継サーバー経由で行う（`docs/design/oauth-relay-server.md`）。
この制約は下流の PKCE とは独立しており、下流の PKCE 必須化に影響しない。

#### 非対応の実測根拠（2026-09-02 時点）

Backlog は AS メタデータを公開していないため（`/.well-known/oauth-authorization-server`
等はいずれも 404）、実際にエンドポイントを叩いて確認した。authorize エンドポイントは
ログイン前に一切パラメーター検証をせず（不正な `code_challenge_method` でも同じ 303 を返す）
判定材料にならないため、トークンエンドポイント `POST /api/v2/oauth2/token` で測定した。

| プローブ | 結果 | 判定 |
|---|---|---|
| `client_secret` なし / `code_verifier` なし | `401 invalid_client` | — |
| `client_secret` なし / `code_verifier` あり | `401 invalid_client`（上と完全同一） | `code_verifier` は `client_secret` を代替しない＝public client 非対応 |
| `client_secret` あり / `code_verifier` なし | `400 invalid_grant` | 基準 |
| `client_secret` あり / 正常形式の `code_verifier`（48 文字） | `400 invalid_grant`（同一） | — |
| `client_secret` あり / 5 文字の `code_verifier` | `400 invalid_grant`（同一） | RFC 7636 の 43〜128 文字制約を検証していない |
| `client_secret` あり / 不正文字を含む `code_verifier` | `400 invalid_grant`（同一） | unreserved 文字の制約も検証していない |

`error_description` はいずれも `"Authorized information is not found by the code"` で、
コード検索の段階で停止しており `code_verifier` に到達していない。形式違反を弾かない
ことから、RFC 準拠の検証ロジックは存在しないと判断した。

再確認する場合は bogus な `code` で上記 6 パターンを投げ直せばよい（承認操作は不要。
`invalid_client` と `invalid_grant` の切り替わりで client 認証の要否が分かる）。
`code_verifier` の有無・形式でレスポンスが変わるようになっていれば、対応した可能性がある。

Backlog が将来 PKCE に対応した場合のトレードオフ:

- 利点: 中継サーバーが `client_secret` を保持・行使する必要がなくなり、共有中継サーバーを
  立てる際の「中継側でトークンを使われる」リスクが消える
- 欠点: 監査機能（アクセストークンでユーザー情報を取得して監査ログに残す、
  `audit.collect_user_info`）はトークンが中継を通らなくなるため成立しない

## セットアップ手順

### 前提条件

- Node.js 22+、Go 1.23+、pnpm がインストール済み
- AWS アカウント（Lambda デプロイの場合）

### 1. 設定ファイルの作成

#### Relay 統合デプロイ（推奨）

```bash
cd packages/relay-aws
cp config.example.ts config.ts
```

`config.ts` を編集。テナント設定は `tenants` ディクトに統合されています:

```typescript
export const config: RelayConfig = {
    parameterName: "/backlog-relay/config",
    parameterValue: {
        server: {},
        backlog_apps: [
            {
                domain: "backlog.jp",
                client_id: "your-client-id",
                client_secret: "your-client-secret",
            },
        ],
        tenants: {
            "your-space.backlog.jp": {
                // Relay バンドル署名設定（オプション）
                relay: {
                    jwks: { keys: [{ kty: "OKP", crv: "Ed25519", kid: "2025-01", x: "...", d: "..." }] },
                    active_keys: "2025-01",
                    passphrase: "your-passphrase",  // デプロイ時に自動 bcrypt ハッシュ化
                },
                // MCP アクセス制御設定（オプション）
                mcp: {
                    cli_access: {
                        allow: ["issue list *", "issue view *", "project list *", "project view *",
                                "wiki list *", "wiki view *", "notification list *",
                                "api /api/v2/* -X GET"],
                        deny: [],
                    },
                    script: { enabled: false, max_cli_calls: 20, timeout_ms: 30000 },
                },
            },
        },
    },
    // MCP 有効化（いずれかのテナントに mcp 設定がある場合に自動検出）
    mcp: {
        tokenKeyRotationDays: 30,  // MCP token key の自動ローテーション間隔
    },
};
```

**シークレットの自動管理:**
- `client_secret`、JWKS 秘密鍵、passphrase ハッシュ → Secrets Manager に自動分離
- MCP token key → Secrets Manager で自動生成・ローテーション
- SSM Parameter Store には非秘匿情報のみ保存

#### Docker デプロイ

環境変数 `MCP_CONFIG` に JSON 文字列で設定を渡します。Docker の場合は `token_key` を JSON に含めます:

```bash
docker run -p 8080:8080 \
  -e MCP_CONFIG='{"base_url":"https://...","relay_url":"https://...","token_key":"<base64url-key>","backlog_apps":[...],"tenants":{...}}' \
  backlog-mcp-server
```

### 2. デプロイ

#### Lambda (CDK)

```bash
cd packages/relay-aws
pnpm cdk deploy
```

デプロイ後に出力される `FunctionUrl` を `config.ts` の `server.base_url` に設定し、再度デプロイします。
初回デプロイで Secrets Manager に以下が自動作成されます:
- Relay secrets（client_secret, JWKS, passphrase_hash）
- MCP token key（ランダム生成、自動ローテーション）

#### Docker

```bash
docker build -f packages/mcp-server/Dockerfile -t backlog-mcp-server .
docker run -p 8080:8080 -e MCP_CONFIG='...' backlog-mcp-server
```

### 4. Deno + Pyodide のセットアップ (run_script 有効化時)

`run_script` ツールを使用する場合、Deno バイナリと Pyodide WASM キャッシュが必要です。

```bash
# Deno バイナリを vendor/ に配置
mkdir -p packages/mcp-server/vendor
curl -fsSL https://github.com/denoland/deno/releases/latest/download/deno-aarch64-unknown-linux-gnu.zip -o /tmp/deno.zip
unzip -o /tmp/deno.zip -d packages/mcp-server/vendor/

# Pyodide WASM をキャッシュ
cd packages/mcp-server
DENO_DIR=.deno-cache deno cache src/sandbox/sandbox-worker.mjs
```

sandbox worker は Deno/V8 の JSPI（`WebAssembly.Suspending`）を必要とします。JSPI が使えない環境では、worker は port 行を出力する前に次のメッセージを stderr に出して exit 1 します。

```
Sandbox worker requires WebAssembly JSPI (WebAssembly.Suspending is not available)
```

Python 側の `backlog()` は同期関数で、内部では `pyodide.ffi.run_sync`（WebAssembly JSPI）を使って CLI の完了を待ちます。`def`、lambda、内包表記の中でも呼べ、結果に対して添字やメソッドを直接使えます（例: `backlog('issue view X')[:6000]`）。

- `await backlog(...)` も引き続き動作します。AST の前処理が `backlog(...)` に直接適用された `await` を取り除き、そのような `await` が存在する場合にのみソースを書き換えます。文字列とコメントは書き換えません。前処理で SyntaxError が出た場合は `syntax_error` として扱います。
- 同期呼び出しができない文脈（ブロッキング不可能な場所）で `backlog()` が呼ばれた場合は `RuntimeError("backlog() cannot run here: synchronous calls are unavailable in this context")` を送出します。

worker は起動時に stdout の最初の行へ port 情報を出力します（ms 単位の起動時間内訳を含む）。

```json
{"port": 41234, "boot_ms": {"startup": 85, "load": 690, "load_pre_wasm": 120, "load_wasm": 380, "load_post_wasm": 190, "load_wasm_calls": 1, "setup": 40, "snapshot": 12}}
```

`load`（`loadPyodide()` の所要時間）は、`loadPyodide()` 中の WebAssembly の compile / instantiate 呼び出しを計時して 3 つに分ける。

| キー | 区間 | 主な中身 |
|---|---|---|
| `load_pre_wasm` | `load` の開始 → 最初の WebAssembly 呼び出し | バイナリに埋め込まれた Pyodide のファイルの読み込み、JS の初期化 |
| `load_wasm` | 最初の WebAssembly 呼び出し → 最後の呼び出しの完了 | WASM のコンパイルとインスタンス化 |
| `load_post_wasm` | 最後の呼び出しの完了 → `load` の終了 | 標準ライブラリとインタープリターの初期化 |
| `load_wasm_calls` | — | 計時した WebAssembly 呼び出しの回数 |

計時は `loadPyodide()` の間だけ WebAssembly の関数を包んで行い、引数と戻り値はそのまま通す。終わったら元の関数に戻すので、
スクリプトの実行には影響しない。WebAssembly の呼び出しが計時できなかったときは、`load_*` の 4 つは出さない。

`boot_ms` は古いビルドでは省略されることがあります。

### 5. ユーザー側の設定

#### Claude Desktop

`claude_desktop_config.json` に追加:

```json
{
  "mcpServers": {
    "backlog": {
      "url": "https://your-function-url.lambda-url.ap-northeast-1.on.aws/mcp"
    }
  }
}
```

初回アクセス時にブラウザが開き、Backlog にログインすれば完了です。

## テナント設定

### アクセス制御パターン

`cli_access` の `allow` / `deny` はグロブパターンで CLI コマンドを制御します。`deny` は `allow` より優先されます。

**読み取り専用:**
```json
{
    "allow": ["issue list *", "issue view *", "pr list *", "pr view *",
              "wiki list *", "wiki view *", "project list *", "project view *",
              "notification list *", "api /api/v2/* -X GET"],
    "deny": []
}
```

**フル機能:**
```json
{
    "allow": ["*"],
    "deny": ["config *", "auth *"]
}
```

### run_script 設定

```json
{
    "script": {
        "enabled": true,
        "max_cli_calls": 30,
        "timeout_ms": 30000
    }
}
```

- `max_cli_calls`: 1 回のスクリプト実行で呼べる `backlog()` の回数上限
- `timeout_ms`: スクリプト実行のタイムアウト

#### sandbox worker のライフサイクル

- 同時に起動するのは 1 回だけです（warm-up と並行呼び出しで共有）。起動に失敗した場合は、次の呼び出しで再度起動を試みます。
- ログ（component `sandbox`）:
  - `Starting sandbox worker`: 起動開始
  - `Sandbox worker started`（meta: `port`, `boot_ms_total`, `worker_boot_ms`）: port 行を受信して起動完了
  - `Sandbox boot failed`（error）: port 行を出す前に exit / error した場合のみ出力
  - `Sandbox worker terminated during boot`（warn、meta: `signal`）: 起動中の worker が外からシグナルで止められた場合（Lambda のインスタンス終了など）。worker 自身の失敗ではないので error にはしません
  - `Deno sandbox boot timeout`（error）: 呼び出しが起動を 60 秒待っても終わらなかった場合。子プロセスを kill し、追加の error ログは出しません
  - `Sandbox worker exited`（info、meta: `exit_code`, `signal`）: 起動済みの worker が終了した場合。次の呼び出しで新しい worker を起動します
- 起動タイムアウトは、呼び出し（`execute()`）が起動を待っている間だけ数えます。`warmUp()` で始めた起動には期限を付けません。
  Lambda はリクエストの合間にプロセスを止めるため、起動を始めた時点から壁時計で測ると、再開した瞬間にタイマーが発火して
  正常に起動中の worker を kill してしまうためです（v0.34.0〜v0.36.0 で発生）。リクエストの処理中は止まらないので、待っている間の時間は正しく測れます。
- 起動タイミング: relay-docker の `createRunScript` は `createSandboxClient(...)` の直後に `warmUp()` を fire-and-forget で呼び出します。サーバーの起動、readiness、`/health` は worker の起動を待ちません。
- Python の `random` の種: worker は実行ごとに、起動時に作った同じ Pyodide のメモリスナップショットからインスタンスを作ります。そのままでは `random` が毎回同じ値を返すため、client が実行ごとに `randomBytes(32)`（hex）を `seed` として送り、worker はインスタンスを作った直後に `random.seed()` します。`seed` が無い・形式が不正な場合は、worker 側の `crypto.getRandomValues` で補います。`os.urandom` / `secrets` は Deno の乱数をそのまま使います。

#### SnapStart（AWS Lambda、任意）

relay-aws の `snapStart: { enabled: true }` で有効にします（既定は無効。判断の目安は運用者ガイドを参照）。
有効時の構成と流れは次のとおりです。

- CDK: `SnapStart: PublishedVersions`、エイリアス `live`（Function URL・CloudFront の OAC 権限はエイリアスに付く）、
  メモリ 1024MB（MCP 有効時）、古い版は置き換え時に削除（`currentVersionOptions.removalPolicy: DESTROY`）。
- Lambda Web Adapter（1.1.0 以上）が SnapStart の Runtime API を扱い、環境変数で指定したパスへ空の POST を送ります。
  外部からこれらのパスへのリクエストは LWA が 403 で拒否します。
  - `AWS_LWA_SNAPSTART_BEFORE_CHECKPOINT_PATH=/_lwa/snapstart/before`: スナップショットの前。sandbox client の
    `whenReady()` で worker の起動完了を待ちます（期限なし。初期化全体は Lambda が 130 秒で打ち切る）。
    起動に失敗したら 500 を返し、版の公開を失敗させます。
  - `AWS_LWA_SNAPSTART_AFTER_RESTORE_PATH=/_lwa/snapstart/after`: 復元の後。`AwsConfigSource.fetchVersions()` で
    SSM パラメーターの Version と Secret の AWSCURRENT の VersionId を取り、スナップショット時点
    （`loadedVersions()`）と違えば設定を読み直して app を作り直します。SSM の設定だけを変えても版は増えないため、
    古いスナップショットの設定はここで追従します。
- 復元の段階は Lambda が 10 秒で打ち切るため、再読込は 5 秒で待つのをやめて 200 を返します。続きは最初のリクエストが
  同じ試行の完了を待ちます。失敗した場合も 200 を返し、最初のリクエストで 1 回だけやり直します。
- 環境変数が無いとき（ローカル、Docker、SnapStart 無効）は、hook も再読込も動きません。
- ログ（component `snapstart`）:
  - `SnapStart restored`（meta: `random_probe`, `config_changed`）: 復元ごとに 1 回。`random_probe` は Node の
    `randomBytes(4)` で、実行環境ごとに値が違うこと（乱数の状態が複製されていないこと）の確認用
  - `SnapStart config refresh failed` / `SnapStart config refresh timed out`（error）
  - 復元時間は REPORT の `restoreDurationMs`
- 本番の実測（1024MB）: 復元 0.66〜0.74 秒、復元後の最初の script 1.1 秒。スナップショット作成時の sandbox 起動 13〜16 秒は、版の公開時にだけかかります。

## シークレット管理

### Secrets Manager 構成

CDK スタックが以下の 2 つの Secrets Manager シークレットを自動作成します:

| シークレット | 名前 | 内容 |
|------------|------|------|
| Relay secrets | `{parameterName}-secrets` | apps の client_secret + tenants の JWKS/passphrase_hash |
| MCP token key | 設定可能 (default: `/backlog-mcp/token-key`) | base64url 32 バイト AES-256 鍵 |

SSM Parameter Store には非秘匿情報のみ保存されます。Lambda ハンドラがコールドスタート時に
SM から秘匿情報を読み込み、SSM の設定とマージして使用します。

### MCP token key ローテーション

CDK スタックがローテーション Lambda を自動作成し、設定間隔（デフォルト 30 日）で鍵をローテーションします。

- **`AWSCURRENT`** → 暗号化 + 復号に使用（`token_key`）
- **`AWSPREVIOUS`** → 復号のみに使用（`token_key_prev`）

`mcp.tokenKeyRotationDays` で間隔を設定。`0` でローテーション無効。

手動ローテーション:
```bash
aws secretsmanager rotate-secret --secret-id /backlog-mcp/token-key
```

### Docker / スタンドアロン

`MCP_CONFIG` JSON 内の `token_key` と `token_key_prev` を手動で管理します:

1. 新しい鍵を生成
2. `token_key_prev` に現在の `token_key` の値を設定
3. `token_key` に新しい鍵を設定
4. サーバーを再起動

## ツール呼び出しログと利用状況ビュー

MCP ツール呼び出しは構造化ログ（`component: "tool"`）と監査イベント（`component: "audit"`, `action: "mcp_tool_call"`）に記録される。
管理画面の「利用状況」タブは、この `component: "tool"` 行を CloudWatch Logs Insights で集計して表示する。

### ツール呼び出しログ

`logToolCall(...).finish(result)` は次の 2 つを出力する。

- `component: "tool"` の行: `tool`, `duration_ms`, `error`, `category`, `tenant`, `input`, `output`。`userEmail` は JWT に紐づいたロガーから付与される。
  JWT の `userEmail` は、トークン発行時と更新時に Backlog の `/users/myself` から取る（`audit.collect_user_info` が false なら載せない）。
  更新時に取れなかった場合は、リフレッシュトークン（署名済み）の `userEmail` を引き継ぐ。取れなかった理由は監査イベント `mcp_token_exchange` / `mcp_token_refresh` の `user_info_error` に載せる。
- 監査イベント `component: "audit", action: "mcp_tool_call"`: `tool`, `duration_ms`, `input_bytes`, `output_bytes`, `error`, `category`。

エラー時（`result.error` が空でない）は両方に `error_kind: classifyToolError(result.error, result.category)` を付ける。
成功時は `error_kind` キーを持たない。ログレベルは従来どおり（エラー時 `error`、それ以外 `info`）。

### error_kind の判定規則

判定は `packages/mcp-server/src/logging/error-kind.ts` の `classifyToolError(error, category?)` が行う。純粋関数で、例外を投げない。

All text tests are case-insensitive. `code N` = `/"code"\s*:\s*N(?!\d)/` or `/\(code:\s*N\)/`.
`status N` = `/status(?: code)?:?\s*N(?!\d)/`.

| # | kind | matches |
|---|------|---------|
| 1 | `script_syntax` | contains `[syntax_error]` |
| 2 | `script_cli_limit` | contains `CLI call limit exceeded` |
| 3 | `timeout` | contains `timed out` |
| 4 | `output_limit` | contains `output limit exceeded` |
| 5 | `cli_usage` | `/unknown (shorthand )?flag/`, `/unknown command/`, `/accepts (\d+\|between \d+ and \d+) arg\(s\)/`, `/requires at (least\|most) \d+ arg\(s\)/`, `/invalid argument .* for .*flag/`, `/required flag\(s\)/` |
| 6 | `project_required` | contains `project is required` |
| 7 | `read_only` | contains `not allowed in read-only mode` |
| 8 | `auth` | `code 11` or `status 401` |
| 9 | `permission` | `code 4`, `code 5` or `status 403` |
| 10 | `rate_limited` | `code 13` or `status 429` |
| 11 | `not_found` | `code 6`, `status 404`, or the words `not found` (`/\bnot found\b/`) |
| 12 | `invalid_request` | `code 7` or `status 400` |
| 13 | `decode_error` | contains `decode response` |
| 14 | `script_runtime` | contains `[runtime_error]`, `[import_error]` or `[permission_error]`, or category `script_error` |
| 15 | `sandbox` | category `sandbox_unavailable` or `sandbox_error` |
| 16 | `other` | anything else (including category `exception` / `cli_error` with no text match) |

`[permission_error]` is a Python PermissionError inside the sandbox, not a Backlog permission error: it must
never be classified `permission` (no rule matches the bare word "permission"). In the table, `\|` is the regex
alternation `|`, escaped only for Markdown.

ラベル（管理画面と本書で使う日本語表示名）:

| kind | label |
|------|-------|
| `script_syntax` | スクリプト構文エラー |
| `script_cli_limit` | スクリプトの CLI 呼び出し上限 |
| `timeout` | タイムアウト |
| `output_limit` | 出力サイズ超過 |
| `cli_usage` | CLI の引数・フラグ誤り |
| `project_required` | プロジェクト未指定 |
| `read_only` | 読み取り専用モードでの書き込み |
| `auth` | 認証エラー |
| `permission` | 権限不足 |
| `rate_limited` | レート制限 |
| `not_found` | 対象が見つからない |
| `invalid_request` | 不正なリクエスト |
| `decode_error` | レスポンス解析エラー |
| `script_runtime` | スクリプト実行時エラー |
| `sandbox` | サンドボックス障害 |
| `other` | その他 |
| `unclassified` | 未分類（error_kind 導入前のログ） |

### CLI 実行のタイムアウトと出力上限

- `executeBacklogCommand`（`packages/mcp-server/src/tools/backlog.ts`）は CLI を 30 秒（`timeoutMs`）、stdout/stderr 合計 10 MiB（`maxBufferBytes`）で実行する。
- 出力上限超過: 出力 `backlog command output limit exceeded and the command was stopped. Narrow the query (fewer projects, a shorter date range, a smaller -L/--limit) or select fields with --json <fields> or --jq.`、終了コード 1。→ `output_limit`
- タイムアウト: 出力 `backlog command timed out after 30s and was stopped. Narrow the query: fewer projects, a shorter date range, or a smaller -L/--limit.`、終了コード 124。→ `timeout`
- どちらも途中までの出力は捨てる。判定順は maxBuffer、タイムアウト、出力なしのエラー（reject）、それ以外（`error.code` が数値ならそれ、数値でなければ 1、エラーなしなら 0）。
- `backlog_query` / `backlog_mutate` は category `cli_error`、メッセージを `error` に記録する（`exception` ではない）。sandbox ブリッジは `{ error: output }` を返し、`cli-ref` の呼び出し側は非 0 の終了コードを失敗として静的リファレンスにフォールバックする。

### 利用状況エンドポイント

`GET /api/v1/portal/:name/admin/usage?range=<7|30>`

- `usageReader` を渡したときだけ登録される（渡さなければ 404）。レスポンスは `Cache-Control: no-store`。
- 管理者セッション検証は監査ログ API（`/admin/audit`）と同じ。401 `{"error":"authentication_required"}`、403 `{"error":"forbidden"}`、
  403 `{"error":"admin_required"}`、401 `{"error":"reauth_required"}`。
- `range` の扱い: 省略または `""` は 7、`"7"` は 7、`"30"` は 30、それ以外は 400 `{"error":"invalid_range"}`。
  不正な range の場合は集計も監査も行わない。
- 成功時は 200 で `UsageReport` を返す（`partial` が true でも 200）。監査イベント `admin_usage_query` を `result: "success"` で記録する。
- reader が reject した場合は 500 `{"error":"query_failed"}`、監査イベントは `result: "error"`。
- 監査ログ API（`/admin/audit`）のフィルタ検証: `action` は `/^[a-z][a-z0-9_]{0,63}$/`、`user_email` は `/^[A-Za-z0-9._%+@-]{1,254}$/`、
  `result` は `success` か `error`。違反すると 400 `{"error":"invalid_filter"}`。
  これにより、Insights クエリに未検証の値が入ることはない。
- relay-docker は、`auditLogGroupName` が設定され、かつ MCP 設定がある場合にだけ `CloudWatchLogsUsageReader` を作る。

### 集計クエリとレポート組み立て

- `packages/relay-docker/src/usage-queries.ts` に固定クエリ 6 本（`users`, `userTools`, `tools`, `daily`, `errorKinds`, `errorSamples`）を定義する。
  どれも定数で、値を埋め込まない。読むのは `component = "tool"` の行だけ。
  値なしの印は `"-"`（`userEmail` や入力がない）、`error_kind` のないエラーは `"unclassified"`。
  `jstDay = floor((epochMs + 32400000) / 86400000)`（JST の日番号）。

  `users` クエリ（上限 500）:

  ```
  filter component = "tool"
  | fields coalesce(userEmail, "-") as user, strcontains(level, "error") as isError, floor((toMillis(@timestamp) + 32400000) / 86400000) as jstDay, toMillis(@timestamp) as tsMs
  | stats count(*) as calls, sum(isError) as errors, count_distinct(jstDay) as activeDays, min(tsMs) as firstSeenMs, max(tsMs) as lastSeenMs by user
  | sort calls desc
  | limit 500
  ```

  `errorKinds` クエリ（上限 50）:

  ```
  filter component = "tool" and level = "error"
  | fields coalesce(error_kind, "unclassified") as kind, userEmail, toMillis(@timestamp) as tsMs
  | stats count(*) as occurrences, count_distinct(userEmail) as users, max(tsMs) as lastSeenMs by kind
  | sort occurrences desc
  | limit 50
  ```

- `usage-report.ts` の `assembleUsageReport` が結果を組み立てる。
  - `users` ← `users` + `userTools`（`topTools` は上位 3 件）
  - `tools` ← `tools`
  - `daily` ← `daily`。期間内の JST 日をすべて並べ、データのない日は 0 とする。
  - `errorKinds` ← `errorKinds` + `errorSamples`。種別ごとに最新 3 件を入れ、message と input は 300 文字まで。
  - `errorRate` = errors / calls（calls が 0 なら 0）。
  - totals: `calls` / `errors` は `tools` セクションから、`users` は `users` セクションから求める（`userEmail` が null の行は数えない）。
    そのセクションに `error` があれば `null`。
- 期間: `from` は (rangeDays - 1) 日前の JST 00:00、`to` は現在時刻。タイムスタンプは ISO 8601 UTC、値がなければ `""`、`date` は JST の `YYYY-MM-DD`。

### 時間制限と部分結果

`getUsage` は 1 回の呼び出しで 20 秒の時間予算（`timeoutMs`、既定 20_000）を共有する。期限は一度だけ決め、
同時に開始した 6 本のクエリを `Promise.allSettled` で待つ。

返す行数は各クエリ末尾の `limit` コマンドで決め、StartQuery の `limit` パラメーターは渡さない。
`dedup` を含むクエリ（`errorSamples`）にこのパラメーターを渡すと、Insights が `MalformedQueryException`
（`unexpected symbol found limit`）で拒否するため。

- タイムアウトしたクエリはセクションのエラーを `"timeout"` とする。それ以外の失敗は `"query_failed"`。
- 失敗のたびに warn ログを 1 行出す: `{ component: "usage_reader", query, error_type, error }`。生のエラーメッセージはレポートに含めない。
- セクションの `error` は、そのセクションに届くクエリのいずれかが失敗したときに設定される。行は組み立てられた分だけ残す。
- `partial` は、いずれかのセクションが `error` を持つとき true。
- `getUsage` は、クエリが失敗またはハングしても reject しない。

### 対象範囲

集計はログ グループ全体が対象で、テナントでは絞り込まない。監査ログ検索と同じ範囲になる。

## セキュリティモデル

| 脅威 | 対策 |
|------|------|
| トークン窃取 | JWE 暗号化 + HTTPS 必須 |
| トークンリプレイ | `exp` クレームで有効期限を強制 |
| 鍵漏洩 | SM 自動ローテーション + `AWSPREVIOUS` で旧鍵復号 |
| シークレット漏洩 | client_secret/JWKS/passphrase を SM に分離、SSM には非秘匿情報のみ |
| 不正な redirect_uri | DCR 時に登録された URI を client_id JWS に内包し、認可時に検証。CIMD ではメタデータ文書の `redirect_uris` と照合 |
| CIMD 解決による SSRF | https/パス必須、IP・ローカルホスト系を拒否、リダイレクト追跡なし、タイムアウト・サイズ上限、任意の許可ホストリスト |
| 認可サーバー mix-up | 認可レスポンスに `iss` を付与（RFC 9207） |
| ヘッダとボディの不整合 | ミラーヘッダ (`Mcp-Method` / `Mcp-Name` / `MCP-Protocol-Version`) の不一致を `-32020` で拒否 |
| コマンドインジェクション | `execFile` で引数を配列渡し（シェル経由しない） |
| CLI 設定ファイル干渉 | `HOME=/tmp` で既存設定を隔離 |
| sandbox エスケープ | Deno 権限 (OS 層) + Pyodide import 制限 (アプリ層) の二重防御 |
| CLI 乱用 | `max_cli_calls` で呼出回数制限 |

sandbox の隔離境界は引き続き Deno の権限フラグ（本番では `--allow-net=127.0.0.1`）のみです。この変更で権限は追加していません。各リクエストは、スナップショットから復元した新しい Pyodide インスタンスで実行されます。

## デプロイ方式

### A. Relay 統合デプロイ（推奨）

既存の Relay サーバーと同一 Lambda で MCP エンドポイントを提供します。

- CloudFront / ドメインを共有（追加インフラ不要）
- トークン交換がインプロセス（HTTP ラウンドトリップ不要）
- テナントの `mcp` フィールドで有効化（統合テナント設定）
- シークレットは SM に自動分離、SSM には非秘匿情報のみ

MCP 有効時（いずれかのテナントに `mcp` 設定がある場合）、CDK スタックが自動的に:
- Go CLI バイナリ + Deno + sandbox-worker を Lambda にバンドル
- MCP token key を SM で自動生成 + ローテーション Lambda 作成
- Relay secrets（client_secret, JWKS, passphrase_hash）を SM に保存
- メモリ 512MB → 1769MB、タイムアウト 10s → 120s に拡張

メモリを 1769MB（ちょうど 1 vCPU）にするのは、sandbox worker の起動を速くするため。Lambda の CPU は
メモリに比例し、worker の起動（大半は Pyodide の標準ライブラリとインタープリターの初期化）は CPU 待ちになる。
本番で新しいインスタンスの初回起動を測った値:

| メモリ | CPU | worker の起動 |
|---|---|---|
| 1024MB | 約 0.6 vCPU | 16〜17 秒 |
| 1769MB | 1 vCPU | 7〜8 秒 |
| 3008MB | 約 1.7 vCPU | 4〜6 秒 |

1769MB を選んだのは、cold start と warm のリクエスト、費用の釣り合いから。

- cold start は 1024MB の半分以下になる。3008MB との差は 1 回あたり約 2.5 秒で、MCP の利用では誤差の範囲。
- warm のリクエストは CLI の実行と Backlog API の待ちが中心で、CPU を増やしても速くなりにくい。
  費用はメモリにほぼ比例して増えるので、1 vCPU を超える分は見合わない。
- 1 vCPU を超えても少し速くなるのは、JS の実行は 1 スレッドでも、V8 が WASM の最適化コンパイル（TurboFan）や
  GC を別のスレッドで進めるため、と見ている（arm64 の Graviton は SMT を持たないので、物理コアの占有では説明しにくい）。未検証。

relay-docker（Docker 構成）では、起動時に sandbox worker を warm-up します（fire-and-forget、サーバーの起動は待ちません）。Lambda 構成の起動動作は変更していません。

`TokenExchange` インターフェースにより、MCP OAuth ハンドラが Relay の `BacklogAppConfig`（client_secret 含む）を使って Backlog API に直接トークン交換を行います。`relay_url` 経由の HTTP 呼び出しは不要です。

### B. スタンドアロンデプロイ

`packages/mcp-aws/` を使用して独立した Lambda としてデプロイします。
Relay サーバーへの HTTP 呼び出し（`relay_url`）でトークン交換を行います。

## パッケージ構成

```
packages/
├── mcp-server/          # MCP サーバー本体（ライブラリ）
│   ├── src/
│   │   ├── index.ts          # Hono app エントリーポイント
│   │   ├── serve.ts          # standalone サーバー (node:http)
│   │   ├── config/schema.ts  # Zod バリデーション
│   │   ├── crypto/jwe.ts     # JWE 暗号化/復号 (jose)
│   │   ├── oauth/            # MCP OAuth AS (CIMD + DCR + PKCE + TokenExchange)
│   │   ├── transport/        # Streamable HTTP (dual-era: modern + legacy)
│   │   ├── middleware/       # JWE 認証 + CLI アクセス制御
│   │   ├── tools/            # backlog CLI ツール
│   │   └── sandbox/          # Deno + Pyodide sandbox
│   └── Dockerfile            # Docker / Lambda Web Adapter 兼用
├── relay-aws/           # Relay + MCP 統合デプロイ (CDK) ← 推奨
│   ├── lib/relay-stack.ts    # CDK スタック（SM シークレット + MCP 条件付きバンドル）
│   ├── lib/handler.ts        # Lambda ハンドラ（SM マージ + relay + MCP マウント）
│   ├── lib/rotation-handler.ts  # MCP token key ローテーション Lambda
│   ├── lib/types.ts          # 統合設定型（UnifiedTenantInput, McpConfig）
│   └── config.example.ts     # 設定テンプレート
└── mcp-aws/             # MCP スタンドアロンデプロイ (CDK)
    ├── lib/mcp-stack.ts      # CDK スタック定義
    ├── lib/handler.ts        # Lambda ハンドラ
    └── config.example.ts     # 設定テンプレート
```
