# MCP Skills 拡張対応 実装プラン

Remote MCP Server（`packages/mcp-server`）で MCP Skills 拡張
（SEP-2640 / `io.modelcontextprotocol/skills`）を実装し、ツールの使い方をスキルとして配る。

## 背景と狙い

現在、MCP クライアントへの使い方の伝達は次の手段に分散している
（いずれも `packages/mcp-server/src/transport/handlers.ts`）。

| 手段 | 中身 | 問題 |
|---|---|---|
| `SERVER_INSTRUCTIONS` | ローカル CLI 優先、`backlog_help` を先に呼べ、2026 追加機能 | 毎回コンテキストに入る。追記するほど重くなる |
| ツール description | `issue list` / `issue view` / `issue create` の主要フラグ、`-c=all` の注意、`backlog()` の誤用例 | 常駐するのに代表コマンドしか書けない |
| `backlog_help` | 静的ルール（`buildCliReferencePrompt`）＋ `cli-ref --diff` | 呼ぶかどうかはモデル次第（IMPORTANT で懇願している） |
| prompt `backlog-cli-reference` | `backlog_help` と同内容 | prompts はユーザー起動。モデルは自発的に使わない |
| `.agent/skills/backlog/SKILL.md` | 200 行超の実戦ノウハウ（パッチ編集、記法、添付） | Claude Code プラグイン経由でしか届かず、Bash 前提。コネクタ利用者には届かない |

Skills 拡張では、ホストは name / description だけを常駐させ、本文は必要時に読み込む。
これにより:

1. コネクタ利用者（非エンジニアを含む）に、CLI と同水準のノウハウを届ける
2. サーバーのデプロイだけで配布でき、プラグインの版ズレが起きない
3. ノウハウを常駐テキストから外し、description / instructions を軽くできる（第 3 段階、計測次第）

## 仕様の要点（実装に効くもの）

出典: `modelcontextprotocol/ext-skills` の `specification/beta/skills.mdx`、SEP-2640。
拡張は **Beta**。

- **modern 版専用**: 基本プロトコル `2026-07-28` 以降を前提に書かれている。
  宣言先は `server/discover` の `capabilities.extensions["io.modelcontextprotocol/skills"]`。
  legacy（`initialize`）セッションでの扱いは仕様に記述がない → **legacy には出さない**。
- `resources` capability の宣言が必須。ただし `resources/list` の実装は不要で、
  `resources/read` で skill URI を読めればよい。
- メソッド:
  - `skills/list` → `{ resultType, skills: Skill[], nextCursor?, ttlMs, cacheScope }`
  - `skills/get`（`params.uri` は `SKILL.md` の URI。未知なら `-32602`）
    → `{ resultType, skill: Skill, ttlMs, cacheScope }`
  - `resources/directory/read` は任意（`directoryRead: true` のときのみ）→ 実装しない
- `Skill` = `{ uri, frontmatter, resources: SkillResource[] | "dynamic" }`、
  `SkillResource` = `{ uri, digest: "sha256:<64桁小文字hex>", size }`。
  digest と size は生バイト列に対して計算し、ホストは読み込み時に照合する。
- URI は `skill://<skill-path>/<file-path>`。`<skill-path>` の最後のセグメントは frontmatter の `name` と一致させる。
- ホストは一覧取得時に本文を読まない（段階的読み込み）。
  `resources` の集合が変わるとユーザー承認は取り消される（Claude Code は版ごとの承認）。
- クライアントが拡張に対応しているかを判別する正式な手段は仕様にない。
  一覧が空・部分的でも「スキルなし」とみなしてはならない。

## 設計判断

### D1. スキル構成: 作業単位で 3 本

| name | 発動条件（description の主旨） | 主な中身 |
|---|---|---|
| `backlog-issues` | 課題の確認・起票・更新、課題キー（`PROJ-123`）が出たとき | 起票前に種別・優先度・担当者を解決する手順、`-c=all` の `=` 必須、`-p all`、`--json=` の `=`、`@me` |
| `backlog-content` | Wiki・ドキュメント・課題本文の作成・編集、添付ファイル | パッチ編集の選び方、テキスト整形ルールの確認と記法、`files` パラメータ／`--body-file $file[0]`、添付の `--link` ダウンロード、document ID は文字列 |
| `backlog-analysis` | 複数プロジェクト・複数呼び出しにまたがる集計・レポート | `backlog_query_script` / `backlog_mutate_script` の使い分け、`backlog()` の正しい呼び方、雛形スクリプト |

1 本にまとめず分けるのは、description が発動のきっかけになり、該当作業でだけ本文が読み込まれるようにするため。
フラグの正確な構文・コマンド一覧は引き続き `backlog_help`（`cli-ref` の動的出力）が担う。
スキルは「何をどの順でやるか」、`backlog_help` は「構文」という分担にする。

**不採用**: 1 本の `backlog` スキル＋参照ファイル群。発動条件が広すぎて常に読み込まれ、段階的読み込みの効果が薄れる。

### D2. 内容の単一ソース化: ツールに依存しない部分を共有ファイルに切り出す

`.agent/skills/backlog/SKILL.md`（Bash 前提、Claude Code プラグイン）と MCP スキルが別々に育つのを防ぐ。

- ツールに依存しない知識（パッチ編集、テキスト整形ルールと記法）を
  `.agent/skills/backlog/references/patch-editing.md`、`text-formatting.md` に切り出す
- CLI 版 SKILL.md はそれらへのリンクに置き換える（プラグインの skills ディレクトリ配下なので、Claude Code からも読める）
- MCP スキルは同じファイルを補助リソースとして同梱する（ビルド時に取り込む）
- 各スキルの `SKILL.md` 本体は呼び出し側（Bash か MCP ツールか）ごとに書く
- `buildCliReferencePrompt` の静的ルールのうちスキルへ移した項目は、第 3 段階で削る
  （スキル未対応ホストでは `backlog_help` が唯一の手がかりなので、計測で効果を確認するまで残す）

### D3. 配置とバンドル

```
packages/mcp-server/skills/
├── backlog-issues/SKILL.md
├── backlog-content/SKILL.md            # references/ は .agent/skills/backlog/references/ から同梱
└── backlog-analysis/
    ├── SKILL.md
    └── templates/aggregate-by-assignee.py
```

- スキルのファイル群を生成スクリプト（`packages/mcp-server/scripts/gen-skills.ts`）で
  `src/skills/generated.ts`（パス → 文字列の表）に変換し、コミットする。起動時に digest / size を一度だけ計算する
  - 実行時にファイルシステムへ依存しない。`relay-docker` の tsup 再バンドルにも、`src` を直接読む vitest にもそのまま載る
  - **不採用**: tsup の text loader で `.md` を import する方式。vitest 側に別の設定が要り、ビルドとテストで経路が分かれる
  - 生成物が古いままになるのを防ぐため、「生成し直しても差分が出ない」ことをテストで検査する（`make generate` と同じ運用）
- スキル定義の登録は `src/skills/registry.ts` に集約する（name → ファイル群、URI の組み立て）
- 補助リソースはすべて静的にする。`"dynamic"` は使わない（スペースごとの動的情報は `backlog_help` 側）

### D4. 呼び出し元の権限に応じた絞り込み

`tools/list` と同じ条件で絞り込む。

- `access.writable` が false のスペースでは、書き込み手順中心の記述を出さない
  （`backlog-content` は読み取り専用版を用意するのではなく、書き込み系の節を「書き込み可のときのみ」と明記する方を第一案とする。
  承認対象の集合をユーザーごとに変えないため）
- `hasScript` が false のときは `backlog-analysis` を一覧から外す
- 呼び出し元に依存するので `cacheScope: "private"`、`ttlMs` は `tools/list` と同じ 5 分

### D5. legacy クライアントとフォールバック

- 宣言と `skills/*` は modern 版のリクエストでのみ受け付ける。legacy には `-32601` を返す
- 対応していないホストでも動くよう、第 1・2 段階では instructions とツール description を**削らない**。
  instructions に「スキルが使えるなら `backlog-issues` 等を読む」旨を 1 行だけ足す
  （仕様上、instructions から skill URI を指すのは許されている）
- `resources/read` で `SKILL.md` を読んでも有効化にはならない（仕様）。
  有効化はホストのスキル読み込み経路に任せる

### D6. 承認のやり直しを最小にする

内容（＝`resources` の集合と digest）が変わるとユーザー承認が取り消される。

- 新しいコマンドの案内など頻繁に変わる情報はスキルに入れず、instructions と `backlog_help` に置く
- スキルの更新はリリース単位でまとめる。frontmatter の `metadata.version` に版を入れる

## 段階

> 進捗（2026-12-05）: 第 1 段階・第 2 段階のコード部分は完了し、設計書（`docs/design/remote-mcp-server.md` の「Skills 拡張」）へ反映済み。
> 残りは第 2 段階の実機確認（サンドボックス環境）と第 3 段階。

### 第 1 段階: プロトコル実装（スキルは最小内容）

- `SERVER_CAPABILITIES` に `resources: {}` と `extensions["io.modelcontextprotocol/skills"]: {}` を追加。
  modern の `server/discover` だけで広告し、legacy の `initialize` 応答には含めない（D5）
- `handleMethod` に `skills/list`、`skills/get`、`resources/read`（`skill://` のみ。それ以外は `-32602`）を追加
- `CACHEABLE_LIST_METHODS` に `skills/list` を追加。`skills/get` にも `ttlMs` / `cacheScope` を付ける
- `Mcp-Name` のミラー検証は `params.uri` に対応済み（`checkMirroredHeaders`）。テストで確認する
- テスト（`transport/handlers.test.ts`）:
  - modern のみで宣言されること／legacy では `skills/list` が `-32601` になること
  - digest / size が実際のバイト列と一致すること（ホストの照合失敗を防ぐ回帰テスト）
  - frontmatter の `name` と URI の skill-path が一致すること
  - 権限による絞り込み（D4）
  - 未知の URI で `-32602` になること

### 第 2 段階: 内容の移設

- D2 の共有ファイル切り出しと、CLI 版 SKILL.md の書き換え
- 3 本の SKILL.md を書く（MCP ツール名で記述。`backlog issue view` ではなく `backlog_query` の `issue view ...`）
- `backlog-analysis/templates/` に雛形を置く（ホスト側で実行させず、`backlog_query_script` に渡す雛形として読ませる旨を本文に明記）
- サンドボックス環境で Claude Code / claude.ai から接続し、スキルが一覧に出て読み込めることを確認する

### 第 3 段階: 計測して常駐テキストを削る

- 基準は本番の利用ログ（`logToolCall` の `tool` / `error` / `category`）で取る。
  `b19ccca` で利用ログから多い失敗を洗い出して潰した実績があり、同じ集計を導入前後で比べる。
  あわせて「会話で最初の backlog 系ツール呼び出しより前に `backlog_help` が呼ばれた割合」も見る
- 補助として、シナリオを 5 件程度用意する（例: コメント全件付きで課題確認、種別・担当者を指定して起票、Wiki の一部置換、
  担当者別の未完了件数集計、添付画像を埋め込んだ課題作成）
- 現行版とスキル版で、ツール呼び出しエラー数、往復回数、入力トークンを比べる
- 改善が確認できたら:
  - ツール description から `Key flags for ...` 段落と誤用例を削り、スキルへの誘導 1 文にする
  - `SERVER_INSTRUCTIONS` をローカル CLI 優先と `backlog_help` の案内に絞る
  - prompt `backlog-cli-reference` を廃止する（`prompts` capability、`SKILL_PROMPT`、`handlePromptGet` ごと削除）
- 対応ホストが少ないうちは削らず、ここで止めてよい。
  クライアントの対応を判別する正式な手段がないため、ホストごとに出し分けることはしない

## 完了時に更新するもの

- `docs/design/remote-mcp-server.md`: 第 3 段階で description / instructions / prompt を変えたら反映する（Skills 拡張の節と概要は反映済み）
- このプランは削除する

## 未確定事項

- claude.ai / Claude Code の対応状況: ext-skills の `implementations.md` では beta 対応、
  modelcontextprotocol.io の client matrix では空欄。第 2 段階の実機確認で確かめる
- 公式 TypeScript SDK を使っていない（JSON-RPC を自前実装）ため、仕様が Beta から変わったときは自分で追随する必要がある
