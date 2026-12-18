# CLI構成（コマンドと主要パッケージ）

## エントリーポイント

- `cmd/backlog/main.go` → `packages/backlog/app.Run()` → `packages/backlog/internal/cmd.Execute()`

## コマンド体系

実装: `packages/backlog/internal/cmd/root.go`

- `backlog api ...`
- `backlog auth ...`
- `backlog config ...`
- `backlog issue ...`
- `backlog issue-type ...`
- `backlog markdown ...`
- `backlog pr ...`
- `backlog project ...`
- `backlog user ...`
- `backlog wiki ...`

## 設定の読み込み

全コマンド共通で、`PersistentPreRunE` で設定をロードしてから実行します。

- `packages/backlog/internal/config.Load()` で `jubako` ベースのストアを初期化・ロード
- `--profile/--project/--output/--format` 等のグローバルフラグは、Args レイヤーに反映して上書き
- `--json` は値なしで全フィールド、`--json=a,b` または `--json a,b`（空白区切り）でフィールド指定。空白区切りは cobra に渡す前に `--json=a,b` へ正規化する（`normalizeJSONFlag`）。次トークンが小文字始まりの識別子（`^[a-z][A-Za-z0-9_]*(,...)*$`）のときのみ結合するため、`repo view --json backend` のように後ろへ小文字の位置引数を書くとフィールド指定と解釈される。位置引数は `--json` の前に書くこと

詳細は `docs/design/config.md` を参照。

## APIクライアント

- `packages/backlog/internal/api/*`: CLIのユースケース層（Backlog API呼び出し、リトライ/エラー整形など）
- `packages/backlog/internal/gen/backlog/*`: OpenAPI から `ogen` で生成されたクライアント/型
- 手書き thin client のエラーは `*api.APIError` となる。ogen クライアントは非 2xx に対して
  `*validate.UnexpectedStatusCodeError` を返すが、`api.AsAPIError(err) (*APIError, bool)` が
  Backlog のエラー JSON をパースして `*APIError` に変換する。ogen は先にレスポンスボディを閉じるため、
  `NewClient` は `c.httpClient` をラップして非 2xx のボディをメモリにバッファする（最大 1 MiB）。
  2xx のレスポンス（ダウンロード等）には手を加えない。
- `APIError.Error()` は `Backlog API error: <Message> (code: <Code>)` で、`moreInfo` が空でなければ
  末尾に `: <MoreInfo>` が付く。
- `HandleError`（`internal/cmd/errors.go`）は `AsAPIError` を使い、401/403/404/429 の扱いと終了コードを維持する。
  `moreInfo` がある場合はメッセージを `<Message>: <MoreInfo>`、ない場合は `<Message>` として表示する。
- 利用ログ起点で変更したコマンドの契約は末尾の「利用ログ起点の CLI 契約」を参照。

## 出力/UI

- `packages/backlog/internal/ui/*`: テーブル描画・色・プロンプト
- `packages/backlog/internal/cmdutil/*`: 出力形式（table/json/テンプレート）、Markdown view/render など
- JSON 出力の規則: `internal/cmd` 配下のコマンドは、ユーザー向け JSON を `cmdutil.OutputJSONFromProfile`（stdout）、`cmdutil.OutputJSONFromProfileTo`（writer と profile を渡す）、`cmdutil.OutputCreate`（create コマンドの結果）、または `cmdutil.OutputDryRun`（`--dry-run` のプレビュー。`--json` / `--jq` / `--format` は無視）だけで出力する。これにより `--json <fields>` / `--jq` / `--format` が効く。オプションは 1 つの共通ヘルパーで組み立てる（`Pretty: true`、fields はカンマ分割、template があれば jq より優先）。`OutputJSONToStdout` は廃止。`cmdutil.OutputJSON` は internal/cmd から直接呼ばない。
- ブラウザ起動は `cmdutil.OpenWebURL(w, profile, url)` だけで行う。MCP モード（`BACKLOG_MCP_MODE=1`）ではブラウザを起動せず URL を出力する（既定は `url` + 改行、`--json=url` なら `{"url": ...}`、`--jq .url` なら URL 文字列）。MCP モード以外は従来どおりブラウザを開き、何も書かない。
- エージェント安全な mutation: MCP モードの create 系は 1 行の最小 JSON（`created` 付き）を出力し、create 系と issue edit/close/reopen/delete/comment は `--dry-run` で解決済みリクエストを表示する。詳細は [agent-safety.md](agent-safety.md)。
- ガードテスト `TestOutputRules`（`internal/cmd/outputrule_test.go`）: `internal/cmd` を再帰的に走査し（`*_test.go` と `testdata` は除く）、ディレクトリ単位（直下のファイルは `root`）とファイル単位のサブテスト `TestOutputRules/<dir>/<file>.go` で検査する。ルールは `json-encode`（`encoding/json` の `NewEncoder` / `Marshal` / `MarshalIndent`）、`json-output-opts`（`cmdutil.OutputJSON` / `OutputJSONToStdout`）、`browser-open`（`github.com/pkg/browser` の全セレクタ）。import の別名も解決する。新しいコマンドやディレクトリも自動で対象になる。
- 例外マーカー: `// outputrule:allow <rule-id> <理由>` を該当行または直前の行に書くと、その規則の違反だけを抑止する。理由は必須。理由なし・未知の規則 ID・何も抑止していないマーカーはテストが失敗する。用途はコマンドのユーザー向け JSON ではない出力（ファイル出力、`__download` リダイレクトなどの MCP プロトコルメッセージ、API の生パススルー）と、URL を自分で表示してからブラウザ起動を試みる login/setup 系のフローに限る。
  ```go
  // outputrule:allow json-encode writes items.jsonl, not command output
  enc := json.NewEncoder(file)
  ```

## 認証UI（SPA）

- `packages/backlog/internal/auth/callback.go`: ローカルHTTPサーバー + Connect RPC
- `packages/web/`: SPA（`go:embed`）

詳細は `docs/design/auth-flow.md` を参照。

## 利用ログ起点の CLI 契約

利用ログで失敗が多かったコマンドの現行の契約です。

### issue の priority / status（単一値の名前・ID 解決）

- 対象: `issue create --priority`、`issue edit --priority`、`issue edit --status`。いずれも単一の ID または名前を受け取ります（StringVar）。
- 解決順:
  1. 前後の空白を trim し、空なら未指定として扱う
  2. カンマを含む場合は `--<flag> accepts a single value, got "<value>"` を返す
  3. 正の整数はそのまま ID として使う（API リクエストなし）
  4. それ以外は `cmdutil.ResolveNamedID` の規則（完全一致、alias の high/medium/low、一意な前方一致・部分一致）で解決する
- 解決エラーは `failed to resolve --<flag> "<value>": %w` でラップします。
- status 名は課題のプロジェクトに対して解決します。プロジェクトは課題キーから得られるキーを使い、なければ取得した課題のプロジェクトを使います。

### issue comment list

- `backlog issue comment list <issue-key>`
- `--limit` / `-L`: 既定 20。0 は全件。
- `--order asc|desc`: 既定 desc。
- limit が 1〜100 の場合は 1 リクエストで取得します。それ以外はページングして取得し、上限で切り詰めます。
- JSON 出力は profile の fields / jq / template に従います。
- テーブル列は ID, AUTHOR, CREATED, CONTENT です。
- 0 件の場合は stderr に `No comments found` を出力します。

### `-L` の規約

- すべての `--limit` フラグに短縮形 `-L` を付けます。
- 既定値は次のとおりです。

| コマンド | 既定の `--limit` | 備考 |
|---|---|---|
| `project list` | 0（全件） | クライアント側で切り詰め |
| `wiki list` | 0（全件） | クライアント側で切り詰め。`--count` 指定時は無視 |
| `issue comment list` | 20 | 上記「issue comment list」を参照 |
| `markdown logs` | 50 | |
| `markdown migrate logs` | 0（全件） | |

- `-L` の付与は、rootCmd 配下のコマンドを走査するガードテストで検証します。

### `backlog api`

- 形式: `backlog api [METHOD] <endpoint>`。引数は 1〜2 個です（`cobra.RangeArgs(1, 2)`）。
- METHOD は GET / POST / PUT / PATCH / DELETE のいずれかで、大文字小文字は区別しません。`-X` と同等に扱います。
- METHOD は大文字に正規化してから使います。PUT は PATCH と同様に送信します。
- エラー:
  - `invalid HTTP method "<arg>": expected one of GET, POST, PUT, PATCH, DELETE`
  - `conflicting HTTP methods: <POSITIONAL> (argument) and <FLAG> (-X)`
  - `missing endpoint after method <METHOD>`
- 読み取り専用モードの制限は、METHOD をどの方法で指定しても `api.ReadOnlyTransport` が適用します（`HTTP <METHOD> is not allowed in read-only mode`）。
- ステータス 400 以上のレスポンス:
  - `-i` のステータス行とヘッダーは従来どおり出力する。
  - `--json` / `--jq` / `--format` は適用せず、MCP のダウンロードリダイレクト（`__download`）も出さない。
  - `--silent` でなければ本文をそのまま stdout に出す（JSON はパススルー形式、JSON 以外は生の本文 + 改行）。
  - `api.CheckResponse` が作る `*api.APIError` を返すので、`HandleError` が `API error (<status>): <message>[: <moreInfo>]` を stderr に出し、終了コードは 401/403 が 2、404 が 3、それ以外が 1。`--silent` でもエラーは返す。
- 400 未満は従来どおり（`--json` / `--jq` / `--format` 指定時は `cmdutil.OutputJSONFromProfile`）。

### `user list` のフォールバック

- 通常は `GetUsers` でスペースの全ユーザーを取得します。
- `GetUsers` が HTTP 403 または Backlog エラーコード 5（UnauthorizedOperation）を返した場合のみ、次のフォールバックを行います。
  1. `GetProjects` で参加プロジェクトを取得（アーカイブ済みを含む）
  2. 各プロジェクトに `GetProjectUsers` を実行（同時実行数は最大 4）
     - プロジェクト単位の 403 / 404 はスキップします
     - それ以外のエラーは `failed to get project members: %w` で失敗します
  3. 結果を id で重複排除し、id 順にソートします
- `--search` は通常経路・フォールバック経路の両方に適用します。
- `GetUsers` のその他のエラーは変更せず、`failed to get users: %w` で返します。
- 出力:
  - JSON: `backlog.User` の配列 1 つを出力します。JSON モードでは stderr に何も出しません。`nulabAccount` / `lastLoginTime` は値がない場合に省略されます。
  - テーブル: フォールバック時のみ、テーブルの前に stderr へ次の 1 行を出力します。

    ```
    Note: showing members of your accessible projects (listing all space users requires administrator permission).
    ```

### メンションの自動変換

- 対象: 本文・コメントを投稿するコマンド `issue create`、`issue edit`、`issue comment`、`pr create`、`pr edit`、`pr comment`。
- 変換ルール: `@<name>` が、課題・PR のプロジェクトメンバーの名前に完全一致し、かつ 1 人に一意に決まる場合のみ `<@U{id}>` に変換します。曖昧（複数一致）な場合や一致しない場合は変換せず、本文をそのまま送信します。
- 無効化: `--no-mention-convert` を指定すると変換しません。
- stderr: 変換を行った場合と、変換しなかった候補がある場合に、stderr へ通知を出力します（出力文言は実装に従います）。
- 対象外: `backlog api` による投稿（POST / PUT / PATCH）は変換しません。コメントは `backlog issue comment <KEY> --body-file <file>` で投稿します。
- 通知の挙動: 構文 `<@U{id}>` / `<@T{id}>` / `<@project>` を使っても、プロジェクトメンバーでないユーザーには通知されません。平文の `@name` は通知しません。

