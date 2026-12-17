/**
 * Lambda SnapStart 対応のフック群。
 *
 * Lambda Web Adapter（LWA）は `AWS_LWA_SNAPSTART_*` 系の環境変数で指定されたパスへ、
 * スナップショット取得前（before checkpoint）と復元後（after restore）に空の HTTP POST を送る。
 * 非 2xx が返るとそのフェーズは失敗する。これらのパスは外部リクエストから LWA が 403 で遮断する。
 *
 * - {@link createSnapStartHandler}: フックパスへの POST を捕捉し、フックを実行する。
 * - {@link createConfigRefresher}: 復元後に AWS 上の設定バージョンを確認し、変化していれば
 *   設定を読み直してアプリを再構築する。失敗時は次のリクエストで 1 回だけ再試行する。
 */

import { randomBytes } from "node:crypto";
import { sameConfigVersions, type ConfigVersions } from "./config-source.js";

/**
 * LWA の SnapStart フックパスを指定する環境変数名。
 */
export const SNAPSTART_ENV = {
  BEFORE_CHECKPOINT: "AWS_LWA_SNAPSTART_BEFORE_CHECKPOINT_PATH",
  AFTER_RESTORE: "AWS_LWA_SNAPSTART_AFTER_RESTORE_PATH",
} as const;

export interface SnapStartHooks {
  beforeCheckpoint(): Promise<void>;
  afterRestore(): Promise<void>;
}

/**
 * 設定バージョンの確認と再読込に必要な {@link ../config-source.AwsConfigSource} の最小インターフェース。
 */
export interface RefreshableConfigSource {
  loadedVersions(): ConfigVersions | null;
  fetchVersions(): Promise<ConfigVersions>;
  invalidateCache(): void;
  loadRawConfig(): Promise<Record<string, unknown>>;
}

function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

/**
 * 構造化ログを 1 行の JSON で出す。info は console.log、error は console.error。
 * 形式は既存のランタイムログと同じ `{ level, ts, component, meta: { message, ... } }`。
 */
function logLine(level: "info" | "error", meta: Record<string, unknown>): void {
  const line = JSON.stringify({
    level,
    ts: new Date().toISOString(),
    component: "snapstart",
    meta,
  });
  if (level === "error") {
    console.error(line);
  } else {
    console.log(line);
  }
}

/**
 * 復元完了のログ行を出す（config_changed は呼び出し側が決める）。
 */
export function logSnapStartRestored(configChanged: boolean): void {
  logLine("info", {
    message: "SnapStart restored",
    random_probe: randomBytes(4).toString("hex"),
    config_changed: configChanged,
  });
}

/**
 * LWA のフックパスへの POST を捕捉する。
 *
 * 対象外のリクエストには null を返す（呼び出し側は通常処理を続ける）。
 * 環境変数が未設定または空のときは常に null を返す。
 */
export function createSnapStartHandler(
  hooks: SnapStartHooks,
  env: NodeJS.ProcessEnv = process.env,
): (request: Request) => Promise<Response> | null {
  return (request: Request) => {
    if (request.method !== "POST") {
      return null;
    }

    const pathname = new URL(request.url).pathname;
    const beforePath = env[SNAPSTART_ENV.BEFORE_CHECKPOINT];
    const afterPath = env[SNAPSTART_ENV.AFTER_RESTORE];

    let hook: (() => Promise<void>) | undefined;
    let hookName: string;
    if (beforePath && pathname === beforePath) {
      hook = () => hooks.beforeCheckpoint();
      hookName = "before_checkpoint";
    } else if (afterPath && pathname === afterPath) {
      hook = () => hooks.afterRestore();
      hookName = "after_restore";
    } else {
      return null;
    }

    return runHook(hook, hookName);
  };
}

async function runHook(
  hook: () => Promise<void>,
  hookName: string,
): Promise<Response> {
  try {
    await hook();
    return new Response("ok", { status: 200 });
  } catch (err) {
    logLine("error", {
      message: "SnapStart hook failed",
      hook: hookName,
      error: errorText(err),
    });
    return new Response("error", { status: 500 });
  }
}

/**
 * 復元後の設定再読込を行う。
 *
 * - `afterRestore()` は例外を投げない。AWS 上のバージョンが変わっていた（または未読込だった）
 *   場合のみ再読込・再構築する。失敗時は保留状態にする。
 * - `beforeRequest()` は保留中のときだけ同じ再読込を 1 回再試行する。同時に来た呼び出しは
 *   進行中の 1 回の試行を共有する。保留中でなければ AWS 呼び出しなしで即座に戻る。
 */
export function createConfigRefresher(opts: {
  source: RefreshableConfigSource;
  rebuild: (rawConfig: Record<string, unknown>) => Promise<void>;
  /**
   * 復元後の再読込を待つ上限（ミリ秒）。Lambda の Restore 段階は 10 秒で打ち切られるため、
   * 超えたら待つのをやめて hook を返し、続きは最初のリクエストが待つ。
   */
  restoreTimeoutMs?: number;
}): {
  afterRestore(): Promise<void>;
  beforeRequest(): Promise<void>;
} {
  const { source, rebuild } = opts;
  const restoreTimeoutMs = opts.restoreTimeoutMs ?? 5000;
  let pending = false;
  let inFlight: Promise<void> | null = null;

  /** 設定が変わっていれば再読込・再構築し、変わったかどうかを返す。失敗時は例外を投げる。 */
  async function refreshIfChanged(): Promise<boolean> {
    const loaded = source.loadedVersions();
    const latest = await source.fetchVersions();
    if (loaded && sameConfigVersions(loaded, latest)) {
      return false;
    }
    source.invalidateCache();
    const raw = await source.loadRawConfig();
    await rebuild(raw);
    return true;
  }

  return {
    async afterRestore(): Promise<void> {
      let configChanged = false;
      let failure: { error: unknown } | null = null;
      const attempt = refreshIfChanged();
      let timer: ReturnType<typeof setTimeout> | undefined;
      const timedOut = new Promise<"timeout">((resolve) => {
        timer = setTimeout(() => resolve("timeout"), restoreTimeoutMs);
      });
      try {
        const outcome = await Promise.race([attempt, timedOut]);
        if (outcome === "timeout") {
          // 再読込は続けたまま hook を返す。最初のリクエストがこの試行の完了を待つ。
          logSnapStartRestored(false);
          pending = true;
          inFlight = attempt
            .then(
              () => undefined,
              (err: unknown) => {
                logLine("error", {
                  message: "SnapStart config refresh failed",
                  error: errorText(err),
                });
              },
            )
            .finally(() => {
              pending = false;
              inFlight = null;
            });
          logLine("error", {
            message: "SnapStart config refresh timed out",
            timeout_ms: restoreTimeoutMs,
          });
          return;
        }
        configChanged = outcome;
      } catch (err) {
        failure = { error: err };
      } finally {
        clearTimeout(timer);
      }

      logSnapStartRestored(configChanged);

      if (failure) {
        pending = true;
        logLine("error", {
          message: "SnapStart config refresh failed",
          error: errorText(failure.error),
        });
      } else {
        pending = false;
      }
    },

    async beforeRequest(): Promise<void> {
      if (!pending) {
        return;
      }

      if (!inFlight) {
        inFlight = (async () => {
          try {
            await refreshIfChanged();
          } catch (err) {
            logLine("error", {
              message: "SnapStart config refresh failed",
              error: errorText(err),
            });
          } finally {
            pending = false;
            inFlight = null;
          }
        })();
      }
      await inFlight;
    },
  };
}
