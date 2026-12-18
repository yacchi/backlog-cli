# エージェント安全な mutation（作成結果・dry-run・冪等作成）

## 背景

顧客セキュリティチェック対応中、エージェントが `backlog issue create -p QQA ... --json issueKey,summary` で課題 QQA-3397 を作成した。しかし出力を `tail` で切ったため issueKey を取り損ね、課題を照会せずに `issue create` を再実行した。その結果 QQA-3398 が重複作成され、後から削除された。

この事故には、同じ create の再実行で重複作成されること、create 結果が複数行でキーを切り落としやすいこと、mutation を実行前に確認する方法がないこと、という三つの問題があった。本書は、これらを防ぐ現在の CLI/MCP の契約を定める。

## MCP モードの作成結果

`BACKLOG_MCP_MODE=1` の場合、create コマンドの結果は `cmdutil.OutputCreate` が次の順序で決める。

1. 明示的な JSON 出力が要求されていれば、完全なオブジェクトを `OutputJSONFromProfileTo` で出力する。
2. 明示的な JSON 出力がなければ、MCP モード用の最小結果をコンパクトな 1 行の JSON で出力する。
3. それ以外では従来のテキスト出力を行う。

明示的な JSON 出力とは `ExplicitJSONRequested` が真になる場合であり、`-o json`、`--json [fields|*]`、`--format` を指す。MCP モードではこれに `--jq` も含む。`--json '*'` は全フィールドを要求する。

MCP モードで明示的な JSON 出力を指定しない場合の最小結果は次のとおりである。キーの順序も契約の一部である。

| コマンド | 最小結果のキー | URL |
| --- | --- | --- |
| `issue create` | `issueKey,id,url,created` | `https://{space}/view/{issueKey}` |
| `pr create` | `number,id,url,created` | `https://{space}/git/{projectKey}/{repo}/pullRequests/{number}` |
| `wiki create` | `id,name,url,created` | `https://{space}/alias/wiki/{id}` |
| `document create` | `id,title,url,created` | `https://{space}/document/{id}` |
| `issue-type create` / `category create` / `milestone create` | `id,name,created` | なし |

`document create` の `id` は文字列である。`created:false` を返せるのは `issue create` だけである。作成に成功した課題の例は次の 1 行になる。

```json
{"issueKey":"QQA-3397","id":123,"url":"https://example.backlog.jp/view/QQA-3397","created":true}
```

`Creating issue...` の進捗行は `cmdutil.UsesTextOutput` が真のときだけ表示する。MCP モード以外の出力は変更しない。

## MCP モード以外でのキー取得

通常の CLI で作成した課題のキーだけを取得する場合は、次のように `--jq` を JSON 出力と組み合わせる。

```console
$ backlog issue create ... --json issueKey --jq .issueKey
QQA-1
```

`--jq` の文字列結果は gh 互換で raw に出力される。`--jq` 単独ではフィルターだけが設定され、JSON 出力は選択されない。そのため MCP モード以外ではテキスト出力が残る。キーを取得する用途では常に `--jq` と `--json <fields>` または `-o json` を同じコマンドで指定する。

## --dry-run

`--dry-run` は永続的な root flag ではなく、mutation ごとのコマンドフラグである。`cmdutil.AddDryRunFlag` が次の usage string で登録する。

```text
Print the resolved request as JSON without sending it (no data is changed)
```

対象は `issue create`、`issue edit`、`issue close`、`issue reopen`、`issue delete`、`issue comment`、`issue-type create`、`category create`、`milestone create`、`wiki create`、`document create`、`pr create` である。

| コマンド | method | path | params |
| --- | --- | --- | --- |
| `issue create` | POST | `/api/v2/issues` | 作成リクエストの全パラメータ |
| `issue edit` | PATCH | `/api/v2/issues/{issueIdOrKey}` | `UpdateIssueInput` の設定されたフィールド |
| `issue close` | PATCH | `/api/v2/issues/{issueIdOrKey}` | `statusId` |
| `issue reopen` | PATCH | `/api/v2/issues/{issueIdOrKey}` | `statusId` |
| `issue delete` | DELETE | `/api/v2/issues/{issueIdOrKey}` | なし |
| `issue comment --body` | POST | `/api/v2/issues/{issueIdOrKey}/comments` | `content`、通知ユーザー、添付ファイル |
| `issue comment --body-file` | POST | `/api/v2/issues/{issueIdOrKey}/comments` | `content`、通知ユーザー、添付ファイル |
| `issue-type create` | POST | `/api/v2/projects/{projectId}/issueTypes` | `name`、`color`、テンプレート |
| `category create` | POST | `/api/v2/projects/{projectId}/categories` | `name` |
| `milestone create` | POST | `/api/v2/projects/{projectId}/versions` | `name`、開始日、リリース予定日 |
| `wiki create` | POST | `/api/v2/wikis` | `projectId`、`name`、`content` |
| `document create` | POST | `/api/v2/projects/{projectId}/documents` | `title`、`content` |
| `pr create` | POST | `/api/v2/projects/{projectKey}/repos/{repo}/pullRequests` | `summary`、`description`、`base`、`branch` |

出力は `DryRunRequest` の次のキーを持つ JSON で、2 スペースでインデントする。

```json
{
  "dryRun": true,
  "method": "POST",
  "path": "/api/v2/issues",
  "params": {
    "projectId": 1,
    "summary": "s",
    "issueTypeId": 2,
    "priorityId": 3
  },
  "target": null,
  "existing": null,
  "notes": []
}
```

キーは `dryRun,method,path,params,target,existing,notes` の順である。`--json`、`--jq`、`--format` は適用しない。`params` には `api-input-json.md` の JSON tag を使い、Backlog のパラメータ名（`projectId`、`issueTypeId`、`categoryId` など）をそのまま出力する。`UpdateIssueInput` のポインタフィールドは設定されたものだけが現れる。

対象名の解決に必要な GET は通常どおり行うが、POST、PATCH、PUT、DELETE は送信しない。添付ファイルもアップロードせず、対象があれば `attachments not uploaded: <paths>` を `notes` に記録する。確認プロンプトは省略し、終了コードは 0 である。GET だけを行うため `BACKLOG_ACCESS_MODE=read-only` でも動作し、MCP の `backlog_query` 経由でも利用できる。

## issue create の冪等作成と重複防止

`issue create` は `--idempotency-key <key>` と `--dedupe-by title|none` を受け付ける。`--idempotency-key` の usage は冪等キーを指定するためのもので、`--dedupe-by` の usage は `title` または `none` による重複検査方法を指定するためのものである。

冪等キーは本文にキーそのものを保存せず、`IdempotencyMarker(key)` として不可視マーカーを付ける。マーカーは次の形式である。

- `IdempotencyMarker(key)` = `U+2063` + 64 rune + `U+2063`
- 64 rune は `sha256("backlog-cli/idempotency-key:" + key)` の先頭 8 byte を MSB first で読み、bit 0 を `U+200B` ZERO WIDTH SPACE、bit 1 を `U+2060` WORD JOINER にする
- 本文が空でなければ `description + "\n\n" + marker`、空なら marker だけを保存する。既にマーカーがあれば変更しない
- キー自体は保存しない

文書中では不可視文字を直接書かず、常に `U+200B`、`U+2060`、`U+2063` というコードポイント表記を使う。

`FindDuplicateIssue` の検索は次の順序で行い、最初に一致したものを採用する。

1. キーが指定された場合、プロジェクト内の自分の課題を新しい順に最大 100 件、状態を問わず取得し、description にマーカーを含む課題を探す。理由は `idempotency key`。
2. `--dedupe-by title` が指定された場合、タイトルでキーワード検索し、新しい順に最大 100 件から、trim 後のタイトルが完全一致し、status != 4（完了）である課題を探す。理由は `same title`。
3. MCP モードで、`--dedupe-by` もキーも指定されていない場合、自分の新しい課題を最大 20 件から探す。trim 後のタイトル、種別、担当者、親課題が同じで、status != 4、作成から 10 分以内の課題を対象とする。理由は `same title created by you within the last 10 minutes; pass --dedupe-by none to create anyway`。

検索中のエラーは `duplicate check failed: ...` として返し、課題は作成しない。一致した場合はアップロードも作成も行わず、stderr に次を出す。

```text
already exists: <issueKey>, skipped (<reason>)
```

終了コードは 0 で、stdout は `OutputCreate` による結果になる。明示的な JSON 出力を指定しない場合は `created:false` を含む最小結果を返す。

既定値は次のとおりである。

| 実行環境 | 既定の検査 |
| --- | --- |
| CLI | `--dedupe-by title` を指定した場合だけタイトル検査 |
| MCP モード | 3 の最近の再試行検査 |
| いずれの環境でも `--dedupe-by none` | 検査を無効化 |

`--dedupe-by` に無効な値を指定すると、次のエラーになる。

```text
invalid --dedupe-by value "x" (must be title or none)
```

空のキーは次のエラーになる。

```text
--idempotency-key must not be empty
```

### 制約

- キーワード検索には Backlog のトークン化が適用されるため、タイトル検査が見落とすことがある。その場合は create が続行される。ただし照合はクライアント側で完全一致させるため、誤って一致することはない。
- Backlog がマーカーを保持しなかった場合は、stderr に `warning: the idempotency marker was not kept in the description of <KEY>; a retry with the same --idempotency-key will not find it` を出す。
- 明示的 JSON（`--json`、`-o json`、`--format`、または MCP モードで `--json issueKey --jq .issueKey` のように JSON と併用した `--jq`）では、一致した既存課題オブジェクトを `created` フィールドなしで出力する。stderr の行だけがスキップを示す。MCP サーバーは stdout が空の場合にだけ stderr を返すため、MCP で `created:false` が必要な呼び出し元はこれらの出力フラグを省略する。

## エージェント向けガイダンス

MCP の `backlog_mutate` の説明と、`.agent/skills/backlog/SKILL.md` および `packages/mcp-server/skills/backlog-issues/SKILL.md` は、エージェントに次を案内する。

- 作成前に `backlog_query` の `issue list` または `issue view` で重複を確認する。
- キーを取り損ねても create を再実行せず、read で作成済み課題を照会する。
- mutation は `--dry-run` でプレビューする。
- 再試行される可能性がある create には `--idempotency-key` を使う。
- MCP モードでは、最近の完全な再試行に対して既存課題を `created:false` で返す。無効にするには `--dedupe-by none` を指定する。

## 採用しなかった案

- HTML コメントのマーカー（`<!-- idem:... -->`）は Backlog 記法でテキストとして表示される。ゼロ幅 rune は Markdown と Backlog 記法の両方で不可視である。
- root の永続 `--dry-run` は、未実装のコマンドでもフラグを受け付けたまま書き込みを行う危険がある。コマンド単位のフラグなら、そのコマンドは `unknown flag` で失敗する。
- `backlog_mutate` の `confirm` パラメータは既存クライアントを壊し、read-only でないツールの承認はホストが既に行っている。
- MCP モードの `--dedupe-by title` 既定値は採用しなかった。正当な同名課題をブロックしないよう、同じタイトル・種別・担当者・親課題で、自分が作成したオープン課題かつ 10 分以内という狭い最近の再試行検査に置き換えた。
- 他の create コマンドへの重複検査は対象外とした。エージェントが最も多く使い、今回の事故が起きたのは issue create だからである。他の create コマンドには最小結果と `--dry-run` を適用する。
