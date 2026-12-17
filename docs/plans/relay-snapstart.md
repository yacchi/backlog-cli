# relay Lambda への SnapStart 導入（コンテナイメージ）

## 背景

v0.36.3（2026-12-07）で、MCP 有効時の relay Lambda を 1769MB（1 vCPU）にした。目的は sandbox worker（Deno + Pyodide）の起動を速くすることだった。デプロイ後 11 日間（〜2026-12-18）の本番の数値は次のとおり。

| 指標 | 値 |
|---|---|
| 呼び出し / コールドスタート | 17,302 / 712 |
| 処理時間 平均 / p95 | 143ms / 394ms |
| 初期化 平均 | 680ms |
| 使ったメモリ 最大 | 790MB |
| sandbox 起動 開始 / 完了 / 起動途中で SIGTERM | 903 / 98 / 805 |
| `backlog_query_script` 平均 / p95 | 3.8s / 11.3s（変更前は 3.3s / 8.8s、ただし 106 件） |

- sandbox の起動は、コールドスタートのたびに `warmUp()` で先に始めている。Lambda はリクエストの合間に実行環境を止める（凍結）ので、起動は少しずつしか進まない。9 割はそのまま実行環境ごと片付けられ、起動に使った CPU は無駄になっている。
- `boot_ms_total` は凍結中の時間も含む壁時計の値で、中央値は 790 秒ある。利用者が実際に待った時間ではない。
- CPU を増やしても、script の応答はほとんど速くなっていない。

## 方針

SnapStart を有効にする。初期化の中で sandbox の起動を最後まで待ち、Deno の子プロセスも含めて起動済みの状態をスナップショットに入れる。

- sandbox の起動は、版を公開するときに 1 回だけ行う。新しい実行環境は、どれも起動済みの状態から復元される。
- 起動を速くするために CPU を増やす必要がなくなるので、メモリは 1024MB に戻す。復元にかかる時間と warm の性能を測ったうえで決める。
- Provisioned Concurrency は採らない。温かく保てるのは 1 台分だけで、同時実行が 2 台目以上になるとコールドスタートが残るうえ、常時課金で SnapStart より高い。

## 設計

### 1. イメージ（`packages/relay-docker/Dockerfile`）

- Lambda Web Adapter（LWA）を 1.0.1 から 1.1.0 に上げる。1.1.0 は SnapStart に対応していて、Runtime API の `/runtime/restore/next` を LWA が扱う。そのため LABEL（`snapstart="Allow"`）は要らない。
- LWA は環境変数で指定したパスに、スナップショットの前（`AWS_LWA_SNAPSTART_BEFORE_CHECKPOINT_PATH`）と復元の後（`AWS_LWA_SNAPSTART_AFTER_RESTORE_PATH`）に、空の POST を送る。2xx 以外を返すと、その段階は失敗する。外からこれらのパスへ来たリクエストは、LWA が 403 で断る。

### 2. スナップショットの前に sandbox の起動を待つ（`packages/relay-docker/src/index.ts`）

- スナップショット前の hook で、sandbox client の `whenReady()`（起動の完了を待つ API、今回追加）を待つ。起動に失敗したら 500 を返し、版の公開を失敗させる。
- 初期化とスナップショット前の hook を合わせた制限時間は `max(関数のタイムアウト, 130 秒)` である。1024MB での起動は約 16 秒なので間に合う。
- 環境変数が無いとき（ローカル、Docker、SnapStart を無効にした構成）は、いまの動作を変えない。

### 3. 復元後の状態の作り直し

スナップショットから復元すると、初期化の時点の状態をすべての実行環境が共有する。次のものを扱う。

- **設定と秘密情報**：`AwsConfigSource` は、SSM と Secrets Manager から読んだ値をインスタンスが生きている間ずっとキャッシュする。SnapStart にすると、版を公開した時点の値が、復元されたすべての実行環境でよみがえる。
  - 対策：復元後の hook で、SSM パラメーターの Version と Secret の VersionId（AWSCURRENT）を確かめる。変わっていれば、設定を読み直して app を作り直す。復元の段階は 10 秒で打ち切られるので、確認に失敗しても hook は 200 を返す。そのうえで、最初のリクエストのときに 1 回だけやり直す。
  - 現状でも、管理画面からの秘密情報の更新は、その実行環境のキャッシュしか消さない。この点は別の課題として扱う。
- **乱数**：`randomBytes`（JTI、ポータルのセッション、バンドル）、`crypto.randomUUID`（nonce、request id）。Node の OpenSSL が持つ乱数生成器の状態がスナップショットで複製されないかを確かめる（「確かめること」の 2）。複製されるなら、上の「最初のリクエスト」の処理で乱数の種を入れ直すか、カーネルの乱数源から直接読む形に替える。
- **AWS の認証情報**：SDK のクライアントがキャッシュした認証情報が、復元の後も使えるかを確かめる（「確かめること」の 3）。
- **sandbox**：Deno の子プロセスと 127.0.0.1 のポートは、どの実行環境でも同じ値で困らない。Pyodide の `random` の種も共有されるが、利用者のスクリプトの中だけで使うので影響は小さい。資料に注記する。

### 4. CDK（`packages/relay-aws/lib/relay-stack.ts`）

- 設定に `snapStart.enabled` を足す。既定は `false`。
  - Function URL をエイリアスに付け直すとアドレスが変わる。CloudFront を使わない組織は Function URL を直接配っているので、既定では有効にしない。
- 有効のとき：
  - `snapStart: SnapStartConf.ON_PUBLISHED_VERSIONS` を設定し、`fn.currentVersion` にエイリアス `live` を作る。
  - Function URL はエイリアスに付ける。CloudFront の転送先（OAC）と、`lambda:InvokeFunctionUrl` の権限もエイリアスに合わせる。
  - メモリは 1024MB を候補にする。
  - 使わなくなった版は残すと保管料がかかり続けるので、デプロイのときに直近 N 個だけを残して消す仕組みを入れる。
- 本番（`backlog-relay.platform.ai2-jp.com`）は CloudFront 経由なので、利用者から見たアドレスは変わらない。

### 5. 費用の見込み（概算。東京の単価は実装時に確かめる）

| 方式 | 月額 |
|---|---|
| 現状 1769MB | 実行時間の課金のみ（月に数ドル） |
| PC 1（1769MB） | 常時課金で約 15 ドル |
| SnapStart（1024MB） | 保管料が有効な版 1 つにつき約 4 ドル、復元が月 2,000 回ほどで 1 ドル未満 |

## 確かめること（sandbox で検証）

1. LWA 1.1.0 で版を公開できるか。スナップショットに sandbox の起動済みの状態が入っているか（復元後の最初の script で "Starting sandbox worker" が出ないこと）。
2. 復元した実行環境どうしで、"SnapStart restored" のログの `random_probe` が重ならないか。
3. 復元から時間が経っても、SSM、Secrets Manager、CloudWatch Logs の呼び出しが通るか。
4. 次の数値を、1024MB と 1769MB で比べる。
   - 復元にかかる時間（REPORT の `Restore Duration`）
   - 最初の `backlog_query_script` の所要時間
   - warm のリクエストの p95
5. 版の公開にかかる時間（デプロイが延びる分）。

## 進め方

1. sandbox client に起動の完了を待つ API を足し、`/health` の待ち合わせと、最初のリクエストでの設定の確認を実装する（テストを含む）。
2. LWA を 1.1.0 に上げ、CDK に `snapStart` の設定と hook のパスを足す。
3. RC イメージを公開し、sandbox 環境で上の「確かめること」を確認する。
4. 結果をもとにメモリを決め、本番へ反映する（本番への反映は利用者の指示で行う）。
5. 反映後、`docs/design/` に起動の流れと復元後の扱いを残し、このプランを消す。
