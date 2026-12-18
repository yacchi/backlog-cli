# エージェント安全な mutation（重複作成防止・冪等作成・dry-run・簡潔な作成結果）

## 概要

LLM エージェント（Claude Code / MCP 経由）が `issue create` 等の mutation を実行する際に、
「無意味な重複チケットを作ってしまう」事故を **CLI/MCP 側の仕組みで** 防ぐための改修プラン。

このドキュメントは `docs/plans/`（これから実装する作業計画）に置く。実装後、仕様として残す価値のある部分は
`docs/design/` に移す（例: `docs/design/cli.md` の mutation 節、または新規 `agent-safety.md`）。

### 背景（実際に発生した事故）

顧客セキュリティチェック対応中、エージェントが以下を行った:

1. `backlog issue create -p QQA ... --json issueKey,summary` で課題を1件作成（QQA-3397）。
   ただし出力を `tail` で切ってしまい、**採番された issueKey を取り損ねた**。
2. issueKey を取り直すために、本来は `issue list`/`view`（read）で照会すべきところ、
   誤って **もう一度 `issue create`（write）を実行**し、実チケット（QQA-3398）を重複作成した。
   タイトルに「重複確認用ダミー、これは実行しない」と書いていたが、create は常に実チケットを作るため無意味。
3. 事後に `issue delete` で QQA-3398 を削除。

エージェント側の規律（read で照会する／出力を切らない）で防ぐべきものだが、
**CLI/MCP 側にも「事故を構造的に起こしにくくする」余地がある**。本プランはその CLI/MCP 側対策を定義する。

### 解決する問題

- **重複作成（Lost-safety）**: 同じ内容の `create` を再実行すると、抑止なく実チケットが増える。
- **作成結果の取りこぼし**: `--json` の create 出力が課題オブジェクト全体（複数行）で、
  パイプで切ると issueKey を失い、再実行（＝重複作成）を誘発する。
- **プレビュー不可**: mutation を「実行前に確認」する手段（dry-run）がない。

## 現状の実装（把握済み）

- **create の JSON 出力は課題オブジェクト全体をダンプ**
  `packages/backlog/internal/cmd/issue/create.go`（`profile.Output == "json"` の分岐, 概ね 273-283 行）で
  `enc.Encode(issue)` により全フィールドを整形出力する。`--json issueKey,summary` のようなフィールド射影は
  この分岐では効かず、常に全体が出る（先頭付近の issueKey が切られやすい）。
- **read-only 強制の仕組みは存在する**
  `packages/backlog/internal/api/readonly.go` の `ReadOnlyTransport` が
  `BACKLOG_ACCESS_MODE=read-only` のとき **安全でない HTTP メソッドを拒否**する
  （`client.go:106` で装着）。MCP は `backlog_query` 実行時に `readOnly:true` を渡し
  この env を立てる（`packages/mcp-server/src/tools/backlog.ts:32`）。
  → **read 用ツールはガード済み。write（`backlog_mutate`）にはこの保護がない**（設計上当然）。
- **確認プロンプトのスキップ**
  `--yes/-y` と `BACKLOG_ASSUME_YES`（`root.go:179`, `cmdutil/helpers.go`）で確認を省略できる。
  MCP は常に `BACKLOG_ASSUME_YES=1` + `BACKLOG_MCP_MODE=1` で実行（`backlog.ts:29-30`）するため、
  mutation は一切プロンプトなしで通る。
- **冪等性・dry-run は未実装**（create 系すべて）。
  create コマンドは複数ある: `issue/create.go`, `issue_type/create.go`, `category/create.go`,
  `milestone/create.go`, `wiki/create.go`, `document/create.go`, `pr/create.go`。

## 改修方針（優先度順）

### 1. create の作成結果を「切れても失われない」形にする（最優先・低コスト）

- `--json <fields>` / `--jq` によるフィールド射影を **create の JSON 分岐でも尊重**する
  （現状 `create.go:273-277` は射影を無視して全体をダンプ）。
  グローバルな JSON 射影処理を通す共通ヘルパーに寄せ、create/edit も同じ経路にする。
- **MCP モード（`BACKLOG_MCP_MODE=1`）では、create の既定出力を最小の構造化結果に固定**する。
  例: `{"issueKey":"QQA-3397","id":123,"url":"https://.../view/QQA-3397"}` の1オブジェクトのみ。
  全体オブジェクトが要る場合だけ明示フラグ（例 `--json '*'`）で全項目にする。
  → 1行に収まるので `tail`/`head` で切っても issueKey を失わない＝再実行の動機自体を消す。

対象: `internal/cmd/issue/create.go` ほか create 系の JSON 出力箇所（共通化推奨）。

### 2. 冪等作成（重複作成の根絶・本命）

`create` に **事前検索してから作成する**オプションを追加する。

- `--idempotency-key <string>`:
  本文（description）末尾に不可視マーカー（例 `\n\n<!-- idem:<key> -->`。Backlog 記法なら
  `{code}idem:<key>{/code}` 等、レンダリングに影響しない形）を埋め込み、
  create 前に同プロジェクト内を全文検索（`GET issues?keyword=...`）。
  **一致があれば作成せず既存の issueKey を返す**（stderr に "already exists: QQA-XXXX, skipped" を出す）。
- または `--dedupe-by title`（同プロジェクト・同タイトルの未完了課題があれば作成しない）。
- MCP モードでは既定で `--dedupe-by title` 相当を有効化することも検討（誤再実行の常時ガード）。

戻り値は #1 の最小構造化結果に `"created": true|false` を含め、
作成したのか既存を返したのかをエージェントが判別できるようにする。

対象: `internal/cmd/issue/create.go`（＋共通ヘルパー `cmdutil`）。API 検索は既存の issue 一覧取得を利用。

### 3. mutation の dry-run（プレビュー手段の提供）

- `--dry-run` を create/edit/delete 等の mutating コマンドに追加。
  API を呼ばず、**解決済みの送信ペイロード**（projectId, summary, issueTypeId, priorityId, 本文 等）を
  JSON で出力して終了する。
- これにより「まず内容を確認したい」ケースで、誤って本番 create を打つ必要がなくなる。

対象: create 系共通のフラグとして `internal/cmd/root.go` の Persistent か、mutating コマンド群の共通ヘルパー。

### 4. write ツールのガード強化（MCP 側・任意）

- `backlog_mutate` に **危険度の高い操作（新規エンティティの create/delete）だけ**は、
  `confirm:true` 相当の明示指定を要求するモードを設ける（read/軽微 edit はそのまま）。
- あるいは MCP ツール説明に「作成前に `backlog_query` で重複確認する」ことを明記し、
  #2 の冪等作成をデフォルト経路にする。

対象: `packages/mcp-server/src/tools/backlog.ts`（ツール定義・説明文）。

## 実装順の推奨

1 →（最優先・すぐ効く）、2 →（重複の根絶・本命）、3 →（あると安全）、4 →（MCP の追加防御）。

1 と 2 だけでも今回の事故クラス（取りこぼし → 再実行 → 重複）は構造的に発生しなくなる。

## 影響・互換性

- #1 の「MCP モードで最小出力」は既定挙動の変更になるため、MCP のパーサ側（結果の取り出し）と合わせて変更する。
  通常 CLI（非 MCP）の `--json` 既定はフィールド射影の尊重に留め、無指定時の全体出力は維持して後方互換とする。
- #2 のマーカー埋め込みは、顧客可視の本文に痕跡が残らない形式（レンダリングされない）を選ぶこと。
- いずれも create 系コマンドが複数あるため、**共通ヘルパーに集約**して一貫適用する。
