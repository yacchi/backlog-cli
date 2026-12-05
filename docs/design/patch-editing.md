# パッチ編集（Wiki・課題説明・ドキュメント本文の部分更新と衝突検出）

## 概要

Wiki ページ、課題の説明文（description）、ドキュメント本文（`backlog document edit`）に対して、全文置換せずに部分的な更新を行う機能。
Backlog API にはバージョン管理や楽観的ロックの仕組みがないため、クライアントサイドで
Read-Modify-Write パターンと三方マージによる衝突検出を実装する。

### 解決する問題

- **Lost Update**: 複数人が同時に同じ Wiki/課題/ドキュメントを編集すると、後から保存した方が先の変更を上書きする
- **大規模ドキュメントの部分更新**: 巨大な Wiki ページの一部だけを変更したい場合でも全文を送る必要がある
- **MCP コンテキスト最適化**: LLM が MCP 経由で更新する際、全文を生成するとトークンを大量に消費する

## 3つの編集モード

### 1. Search-and-Replace（検索置換）

JSON で検索・置換のペアを指定する。単体オブジェクトまたは配列を受け付ける。

```bash
# 単一
backlog wiki edit 12345 --patch '{"find":"旧テキスト","replace":"新テキスト"}'

# ドキュメント
backlog document edit 01939983409c79d5a06a49859789e38f --patch '{"find":"旧テキスト","replace":"新テキスト"}'

# 複数
backlog issue edit PROJ-123 --patch '[{"find":"旧","replace":"新"},{"find":"古い","replace":"新しい"}]'

# stdin から読み込み
echo '[{"find":"A","replace":"B"}]' | backlog wiki edit 12345 --patch-file -
```

- JSON 形式: `{"find":"...","replace":"..."}` または配列 `[{...},{...}]`
- 対象テキストが見つからない場合はエラー（古い内容を参照していたことを検出）
- 内部で `strings.Replace(content, find, replace, 1)` を適用

### 2. Append / Prepend（追記・挿入）

```bash
backlog wiki edit 12345 --append "## 新セクション"
backlog issue edit PROJ-123 --prepend "> 更新日: 2024-01-01"
backlog document edit 01939983409c79d5a06a49859789e38f --append "## 追記"
```

- 現在のコンテンツの末尾/先頭にテキストを追加
- 既存の内容には一切触れないため、衝突リスクが最も低い

### 3. Safe Full Replacement（安全な全文置換）

```bash
backlog wiki edit 12345 --content "新しい全文" --safe
backlog issue edit PROJ-123 --body "新しい本文" --safe
backlog document edit 01939983409c79d5a06a49859789e38f --content-file new.md --safe
```

- `--safe` を付けると、書き込み前に衝突検出を行う
- 衝突があれば三方マージで自動解決を試みる
- `--safe` なしの `--content`/`--body`（`document edit` の `--content` を含む）は従来どおり last-write-wins

## Safe Write プロトコル

すべてのパッチモードで使用される衝突検出の仕組み。

### フロー

```
1. GET wiki/issue/document → base content, updated timestamp, content hash を記録
2. patchFn(base)      → ours（ユーザーの変更を適用した結果）
3. GET wiki/issue/document → theirs（現在のリモート状態）
4. updated/hash 比較
   ├─ 変更なし → PATCH ours（安全に書き込み）
   └─ 変更あり → ThreeWayMerge(base, ours, theirs)
                 ├─ クリーンマージ → PATCH merged
                 └─ コンフリクト   → ConflictError を返す
```

ドキュメントの読み取りは `plain` フィールド（Markdown）を base content として使う。
2 回の GET はいずれもレスポンスキャッシュを通さない。

### 衝突検出の仕組み

| 比較対象 | 目的 |
|---------|------|
| `updated` タイムスタンプ | 高速な変更検出（秒精度） |
| SHA-256 コンテンツハッシュ | 同一秒内の変更や `updated` が更新されない変更の検出 |

両方を組み合わせることで、タイムスタンプの秒精度の限界をカバーする。

### レースウィンドウ

2回目の GET と PATCH の間（数十ミリ秒）にも他者の更新が入る可能性がある。
完全な排他は不可能だが、ウィンドウは実用上無視できるレベルに縮小される。

## 三方マージアルゴリズム

`internal/textmerge/` パッケージに Go 純粋実装。外部依存なし。

### アルゴリズム

1. base/ours/theirs を行に分割
2. LCS（最長共通部分列）で base↔ours、base↔theirs の差分 Hunk を計算
3. Hunk の位置関係で分岐:
   - 重複しない → 両方適用（クリーンマージ）
   - 重複するが同一変更 → 片方を採用
   - 重複して異なる → コンフリクトマーカー挿入

### パッケージ構成

```
internal/textmerge/
├── diff.go        # LCS ベースの行差分（Hunk 列を返す）
├── merge.go       # ThreeWayMerge(base, ours, theirs) → MergeResult
└── merge_test.go  # テーブル駆動テスト
```

### API

```go
// MergeResult holds the output of a three-way merge.
type MergeResult struct {
    Content   string     // マージ結果（コンフリクトマーカー含む場合あり）
    Clean     bool       // true ならコンフリクトなし
    Conflicts []Conflict // Clean=false の場合、コンフリクト箇所のリスト
}

func ThreeWayMerge(base, ours, theirs string) MergeResult
```

## API 層

### 共通実装（safeUpdate）

Wiki・課題・ドキュメントの Read-Modify-Write は共通の `safeUpdate` に集約し、各 `SafeUpdate*` は薄いアダプタとする。

```go
// rmwState は Read-Modify-Write の読み取り結果。
type rmwState[T any] struct {
    Value     T      // 読み取ったリソース（パッチ結果が元と同一なら、これをそのまま返す）
    Content   string // パッチ対象の本文
    Updated   string // 更新日時（競合検出用）
    UpdatedBy string // 最終更新者名（ConflictError.UpdatedBy 用、不明なら ""）
}

func safeUpdate[T any](
    ctx context.Context,
    resource string, // エラーメッセージ用: "wiki" / "issue" / "document"
    read func(ctx context.Context) (rmwState[T], error),
    patchFn func(current string) (string, error),
    write func(ctx context.Context, content string) (T, error),
) (result T, merged bool, err error)
```

アルゴリズム（`<r>` は resource）:

1. `read` で読み取る。エラーは `failed to read <r>: ...`。
2. `patchFn(base.Content)` を適用する。そのエラーはそのまま返す。
3. 結果が `base.Content` と同一なら `base.Value` を返す（2 回目の読み取りも書き込みも行わない）。
4. 2 回目の `read`。エラーは `failed to re-read <r> for conflict check: ...`。
5. `Updated` が等しく、かつ SHA-256 コンテンツハッシュも等しければ、ours を書き込む。エラーは `failed to update <r>: ...`。`merged=false`。
6. それ以外は `textmerge.ThreeWayMerge(base, ours, theirs)`。クリーンでなければ 2 回目の読み取りの `UpdatedBy` を持つ `*ConflictError` を返し、書き込まない。
7. クリーンならマージ結果を書き込む。エラーは `failed to update <r> after merge: ...`。`merged=true`。

| 関数 | resource | read | Content・Updated・UpdatedBy | write |
|------|----------|------|-----------------------------|-------|
| `SafeUpdateWiki`（wiki_patch.go） | `wiki` | `GetWiki` | Content・Updated・UpdatedUser.Name | `UpdateWiki`（Content） |
| `SafeUpdateIssueDescription`（issue_patch.go） | `issue` | `getIssueNoCache` | Description・Updated・UpdatedUser.Name | `UpdateIssue`（Description） |
| `SafeUpdateDocumentContent`（document_patch.go） | `document` | 生成クライアントの `c.backlogClient.GetDocument`（キャッシュを返す `c.GetDocument` は並行編集を隠すため使わない） | Plain・Updated・UpdatedUser.Name（nil なら `""`） | `UpdateDocumentContent`（キャッシュを無効化） |

`SafeUpdateWiki` は `&SafeUpdateResult{Wiki, Merged}` を、`SafeUpdateIssueDescription` は `(issue, merged, err)` を返す。
Wiki/課題のエクスポート済みシグネチャは変更しない（薄いアダプタ）。

### Wiki

```go
// SafeUpdateWiki は Read-Modify-Write で安全に Wiki を更新する
func (c *Client) SafeUpdateWiki(
    ctx context.Context, wikiID int,
    patchFn func(current string) (string, error),
) (*SafeUpdateResult, error)
```

### Issue

```go
// SafeUpdateIssueDescription は課題説明を安全に部分更新する
func (c *Client) SafeUpdateIssueDescription(
    ctx context.Context, issueIDOrKey string,
    patchFn func(current string) (string, error),
) (*backlog.Issue, bool, error)
```

### Document

```go
// SafeUpdateDocumentResult はドキュメント本文の安全な更新結果
type SafeUpdateDocumentResult struct {
    Document *UpdatedDocument // 書き込み後の応答。書き込まなかった場合は読み取った内容
    Merged   bool             // 三方マージを行って書き込んだ場合 true
}

// SafeUpdateDocumentContent はドキュメント本文を Read-Modify-Write で衝突検出付きに更新する
func (c *Client) SafeUpdateDocumentContent(
    ctx context.Context, documentID string,
    patchFn func(current string) (string, error),
) (*SafeUpdateDocumentResult, error)
```

`UpdateDocumentContent(ctx, documentID, content string) (*UpdatedDocument, error)` は
`PATCH /documents/{documentId}/content`（Markdown の置換）である。
`UpdateDocument(ctx, documentID string, input *UpdateDocumentInput) (*UpdatedDocument, error)` は
`PATCH /documents/{documentId}`（タイトル・絵文字のみ。nil のフィールドは送らず、空文字列は空として送る）である。
どちらも成功した後にのみドキュメントのキャッシュを無効化する。
書き込みが発生しない場合、`Document` は読み取った詳細から組み立て、`JSON` は nil とする。

### patchFn ヘルパー

```go
PatchFnReplace(ops []PatchOp)         // 検索置換
PatchFnAppend(text string)            // 末尾追記
PatchFnPrepend(text string)           // 先頭挿入
PatchFnFullReplace(newContent string) // 全文置換（--safe 用）
```

CLI は `cmdutil.ParsePatchOps` と `cmdutil.BuildPatchFn(ops, prepend, append, fullReplace)`
（`internal/cmdutil/patch.go`）で patchFn を組み立てる。

## CLI フラグ

| フラグ | wiki edit | issue edit | document edit | 動作 |
|-------|-----------|------------|---------------|------|
| `--patch` / `--patch-file` | ✓ | ✓ | ✓ | 検索置換（JSON、単体 or 配列） |
| `--append` | ✓ | ✓ | ✓ | 末尾追記 |
| `--prepend` | ✓ | ✓ | ✓ | 先頭挿入 |
| `--safe` | ✓ | ✓ | ✓（`--content`/`--content-file` と併用） | `--content`/`--body` と併用で衝突検出 |
| `--content`/`--content-file`/`--body` | ✓ | ✓ | ✓（last-write-wins、空本文は拒否） | 全文置換（last-write-wins、変更なし） |

## ドキュメント本文の編集（document edit）

- フラグ: `-t, --title`, `--emoji`, `-c, --content`, `-F, --content-file`（`-` は stdin）, `--safe`,
  `--patch`, `--patch-file`, `--append`, `--prepend`。`--title`/`--emoji` は `Flags().Changed` で指定有無を判定するため、
  `--title ""` はタイトルを空にし、`--emoji ""` は絵文字を削除する。
- API 呼び出し前の検証（この順、メッセージは次のとおり）:
  1. `no changes specified. Use --title, --emoji, --content, --content-file, --patch, --append, or --prepend`
  2. `--patch/--append/--prepend cannot be combined with --content/--content-file (use --safe for safe full replacement)`
  3. `empty content: refusing to clear the document body`（直接モードで、TrimSpace 後に本文が空の場合）
- 本文は Markdown。API は損失なく変換できない Markdown を拒否し、その場合ドキュメントは変更されない。
  CLI は API の理由（`moreInfo`、`cli.md` 参照）を表示する。
- 実行順: 先に本文ステップ（パッチ系フラグまたは `--safe` なら `SafeUpdateDocumentContent`、それ以外は
  `UpdateDocumentContent`）、次にタイトルステップ（`UpdateDocument`）。これらは別々の API 呼び出しである。
  本文更新成功後にタイトル更新が失敗した場合は、警告 `document content was updated, but updating the title/emoji failed` と
  エラー `content updated but failed to update title/emoji: ...` を出す。
  本文更新の応答で `code`（本文が更新されなかった理由、例: `NO_CHANGE`）が空でなく、かつタイトル更新も指定されている場合は、
  警告 `document content was not updated (<CODE>); updating title/emoji` を stderr に出す。
  `markdownIsFallback` が true の場合は、応答の `plain` がフォールバックのプレーンテキストでありMarkdownではないことを示す警告を stderr に出す（どちらの警告も出力形式によらず表示）。
  衝突時は `✗ <err>` とヒント `resolve the conflict manually, or use --content without --safe to force overwrite.` を表示する。
- 出力: `-o json` は最後に成功した呼び出しの `UpdatedDocument` を出力する。それ以外は
  `✓ Document updated: <title> (ID: <id>)`（マージ時は `(auto-merged)` 付き）と `URL: https://<space>/document/<id>` を表示する。
  `code` が空でない場合は `✓ Document updated` の代わりに `! Document not updated (<CODE>): <title> (ID: <id>)` を表示する（終了コードは 0）。

## 設計判断

### Git コマンド不要

三方マージを Go 純粋実装とした理由:

- MCP サーバーコンテナ（`gcr.io/distroless/nodejs24-debian12`）に Git を入れると +8〜150MB
- CLI とコンテナで異なるコードパス（Git あり/なし）はテスト・挙動差異の問題
- LCS + 行マージは ~200 行で実装可能、外部依存ゼロ
- CLI/MCP 両方で同一バイナリ内の同一コードパスを通る

### 既存動作の完全な維持

- `--content`/`--body` のみ（`--safe` なし）は従来どおり last-write-wins
- パッチモードはオプトイン（`--patch`/`--patch-file`、`--append`、`--prepend`、`--safe` のいずれかを使用時のみ）
- 衝突検出が解決できない場合のフォールバックとして従来モードが常に使える

### ドキュメントは plain を基にする

パッチモードは `plain`（Markdown）を読み取る。これはコンテンツ API が受け付ける形式である。
ProseMirror の `json` は編集しない。

### キャッシュを通さない読み取り

document view は GET をキャッシュする。Read-Modify-Write は現在のライブな状態を見る必要があるため、キャッシュを通さない。
