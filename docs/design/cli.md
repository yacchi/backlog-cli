# CLI構成（コマンドと主要パッケージ）

## エントリーポイント

- `cmd/backlog/main.go` → `packages/backlog/app.Run()` → `packages/backlog/internal/cmd.Execute()`

## コマンド体系

実装: `packages/backlog/internal/cmd/root.go`

- `backlog auth ...`
- `backlog config ...`
- `backlog issue ...`
- `backlog issue-type ...`
- `backlog markdown ...`
- `backlog pr ...`
- `backlog project ...`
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

## 出力/UI

- `packages/backlog/internal/ui/*`: テーブル描画・色・プロンプト
- `packages/backlog/internal/cmdutil/*`: 出力形式（table/json/テンプレート）、Markdown view/render など

## 認証UI（SPA）

- `packages/backlog/internal/auth/callback.go`: ローカルHTTPサーバー + Connect RPC
- `packages/web/`: SPA（`go:embed`）

詳細は `docs/design/auth-flow.md` を参照。

