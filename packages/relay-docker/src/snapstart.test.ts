import { describe, it, expect, vi, afterEach } from "vitest";
import {
  SNAPSTART_ENV,
  createSnapStartHandler,
  createConfigRefresher,
  type RefreshableConfigSource,
  type SnapStartHooks,
} from "./snapstart.js";
import type { ConfigVersions } from "./config-source.js";

const BEFORE_PATH = "/snapstart/before";
const AFTER_PATH = "/snapstart/after";
const env = {
  [SNAPSTART_ENV.BEFORE_CHECKPOINT]: BEFORE_PATH,
  [SNAPSTART_ENV.AFTER_RESTORE]: AFTER_PATH,
};

const V1: ConfigVersions = { parameterVersion: 1, secretVersionId: "s1" };
const V2: ConfigVersions = { parameterVersion: 2, secretVersionId: "s1" };

afterEach(() => {
  vi.restoreAllMocks();
});

type LogLine = Record<string, unknown> & { meta?: Record<string, unknown> };

/** console.log（info）と console.error（error）へ書かれた JSON ログ行を分けて収集する。 */
function captureLogs(): { info: LogLine[]; error: LogLine[] } {
  const logs = { info: [] as LogLine[], error: [] as LogLine[] };
  const parse = (chunk: unknown): LogLine => JSON.parse(String(chunk)) as LogLine;
  vi.spyOn(console, "log").mockImplementation((chunk: unknown) => {
    logs.info.push(parse(chunk));
  });
  vi.spyOn(console, "error").mockImplementation((chunk: unknown) => {
    logs.error.push(parse(chunk));
  });
  return logs;
}

function post(path: string): Request {
  return new Request(`https://relay.example.com${path}`, { method: "POST" });
}

function makeHooks(): SnapStartHooks {
  return {
    beforeCheckpoint: vi.fn(async () => {}),
    afterRestore: vi.fn(async () => {}),
  };
}

describe("createSnapStartHandler", () => {
  it("returns null for a GET request to a hook path", () => {
    const handler = createSnapStartHandler(makeHooks(), env);
    const request = new Request(`https://relay.example.com${BEFORE_PATH}`);
    expect(handler(request)).toBeNull();
  });

  it("returns null for a POST to a path that is not a hook", () => {
    const hooks = makeHooks();
    const handler = createSnapStartHandler(hooks, env);
    expect(handler(post("/auth/start"))).toBeNull();
    expect(hooks.beforeCheckpoint).not.toHaveBeenCalled();
    expect(hooks.afterRestore).not.toHaveBeenCalled();
  });

  it("returns null for every request when the env vars are unset", () => {
    const hooks = makeHooks();
    const handler = createSnapStartHandler(hooks, {});
    expect(handler(post("/"))).toBeNull();
    expect(handler(post(BEFORE_PATH))).toBeNull();
    expect(hooks.beforeCheckpoint).not.toHaveBeenCalled();
  });

  it("returns null for every request when the env vars are empty strings", () => {
    const handler = createSnapStartHandler(makeHooks(), {
      [SNAPSTART_ENV.BEFORE_CHECKPOINT]: "",
      [SNAPSTART_ENV.AFTER_RESTORE]: "",
    });
    expect(handler(post("/"))).toBeNull();
  });

  it("runs beforeCheckpoint on a POST to its path and resolves 200", async () => {
    const hooks = makeHooks();
    const handler = createSnapStartHandler(hooks, env);
    const response = handler(post(BEFORE_PATH));
    expect(response).not.toBeNull();
    const res = await response!;
    expect(res.status).toBe(200);
    expect(await res.text()).toBe("ok");
    expect(hooks.beforeCheckpoint).toHaveBeenCalledTimes(1);
    expect(hooks.afterRestore).not.toHaveBeenCalled();
  });

  it("runs afterRestore on a POST to its path and resolves 200", async () => {
    const hooks = makeHooks();
    const handler = createSnapStartHandler(hooks, env);
    const res = await handler(post(AFTER_PATH))!;
    expect(res.status).toBe(200);
    expect(hooks.afterRestore).toHaveBeenCalledTimes(1);
    expect(hooks.beforeCheckpoint).not.toHaveBeenCalled();
  });

  it("resolves 500 and logs the error when a hook throws", async () => {
    const logs = captureLogs();
    const hooks = makeHooks();
    hooks.afterRestore = vi.fn(async () => {
      throw new Error("restore boom");
    });
    const handler = createSnapStartHandler(hooks, env);
    const res = await handler(post(AFTER_PATH))!;
    expect(res.status).toBe(500);
    expect(logs.error).toContainEqual(
      expect.objectContaining({
        level: "error",
        component: "snapstart",
        meta: expect.objectContaining({
          message: "SnapStart hook failed",
          error: "restore boom",
        }),
      }),
    );
  });
});

describe("createConfigRefresher", () => {
  function makeSource(
    overrides: Partial<RefreshableConfigSource> = {},
  ): RefreshableConfigSource {
    return {
      loadedVersions: vi.fn(() => V1),
      fetchVersions: vi.fn(async () => V1),
      invalidateCache: vi.fn(),
      loadRawConfig: vi.fn(async () => ({ server: { port: 8080 } })),
      ...overrides,
    };
  }

  it("afterRestore does not rebuild when the versions are unchanged", async () => {
    const logs = captureLogs();
    const source = makeSource();
    const rebuild = vi.fn(async () => {});
    const refresher = createConfigRefresher({ source, rebuild });

    await refresher.afterRestore();

    expect(rebuild).not.toHaveBeenCalled();
    expect(source.invalidateCache).not.toHaveBeenCalled();
    expect(source.loadRawConfig).not.toHaveBeenCalled();
    const restored = logs.info.find((l) => l.meta?.message === "SnapStart restored");
    expect(restored).toMatchObject({
      level: "info",
      component: "snapstart",
      meta: expect.objectContaining({ config_changed: false }),
    });
    expect(restored?.meta?.random_probe).toMatch(/^[0-9a-f]{8}$/);
    expect(logs.error).toHaveLength(0);
  });

  it("afterRestore returns at the timeout and the first request waits for the same refresh", async () => {
    const logs = captureLogs();
    let release: (v: ConfigVersions) => void = () => {};
    const source = makeSource({
      fetchVersions: vi.fn(
        () => new Promise<ConfigVersions>((resolve) => { release = resolve; }),
      ),
    });
    const rebuild = vi.fn(async () => {});
    const refresher = createConfigRefresher({ source, rebuild, restoreTimeoutMs: 10 });

    await refresher.afterRestore();
    expect(rebuild).not.toHaveBeenCalled();
    expect(logs.error).toContainEqual(
      expect.objectContaining({
        meta: expect.objectContaining({ message: "SnapStart config refresh timed out" }),
      }),
    );

    const request = refresher.beforeRequest();
    release(V2);
    await request;

    // タイムアウトした試行を待つだけで、AWS への再試行はしない。
    expect(source.fetchVersions).toHaveBeenCalledTimes(1);
    expect(rebuild).toHaveBeenCalledTimes(1);
    await refresher.beforeRequest();
    expect(source.fetchVersions).toHaveBeenCalledTimes(1);
  });

  it("afterRestore reloads and rebuilds when the versions changed", async () => {
    const logs = captureLogs();
    const raw = { server: { port: 9000 } };
    const source = makeSource({
      fetchVersions: vi.fn(async () => V2),
      loadRawConfig: vi.fn(async () => raw),
    });
    const rebuild = vi.fn(async () => {});
    const refresher = createConfigRefresher({ source, rebuild });

    await refresher.afterRestore();

    expect(source.invalidateCache).toHaveBeenCalledTimes(1);
    expect(rebuild).toHaveBeenCalledWith(raw);
    expect(logs.info).toContainEqual(
      expect.objectContaining({
        meta: expect.objectContaining({
          message: "SnapStart restored",
          config_changed: true,
        }),
      }),
    );
  });

  it("afterRestore refreshes when nothing was loaded yet", async () => {
    captureLogs();
    const source = makeSource({ loadedVersions: vi.fn(() => null) });
    const rebuild = vi.fn(async () => {});
    const refresher = createConfigRefresher({ source, rebuild });

    await refresher.afterRestore();

    expect(rebuild).toHaveBeenCalledTimes(1);
  });

  it("afterRestore never throws and marks the refresh pending", async () => {
    const logs = captureLogs();
    const source = makeSource({
      fetchVersions: vi.fn(async () => {
        throw new Error("ssm down");
      }),
    });
    const refresher = createConfigRefresher({ source, rebuild: vi.fn(async () => {}) });

    await expect(refresher.afterRestore()).resolves.toBeUndefined();
    expect(logs.info).toContainEqual(
      expect.objectContaining({
        meta: expect.objectContaining({
          message: "SnapStart restored",
          config_changed: false,
        }),
      }),
    );
    expect(logs.error).toContainEqual(
      expect.objectContaining({
        level: "error",
        component: "snapstart",
        meta: expect.objectContaining({
          message: "SnapStart config refresh failed",
          error: "ssm down",
        }),
      }),
    );

    // 保留中なので次のリクエストで再試行される。
    await refresher.beforeRequest();
    expect(source.fetchVersions).toHaveBeenCalledTimes(2);
  });

  it("beforeRequest makes no AWS calls when nothing is pending", async () => {
    captureLogs();
    const source = makeSource();
    const refresher = createConfigRefresher({ source, rebuild: vi.fn(async () => {}) });

    await refresher.beforeRequest();

    expect(source.fetchVersions).not.toHaveBeenCalled();
    expect(source.loadedVersions).not.toHaveBeenCalled();
  });

  it("beforeRequest retries the failed refresh exactly once", async () => {
    captureLogs();
    const source = makeSource({
      fetchVersions: vi.fn(async () => {
        throw new Error("still down");
      }),
    });
    const refresher = createConfigRefresher({ source, rebuild: vi.fn(async () => {}) });

    await refresher.afterRestore();
    await refresher.beforeRequest();
    await refresher.beforeRequest();
    await refresher.beforeRequest();

    // afterRestore の 1 回 + 再試行の 1 回のみ。
    expect(source.fetchVersions).toHaveBeenCalledTimes(2);
  });

  it("beforeRequest never throws when the retry fails", async () => {
    const logs = captureLogs();
    const source = makeSource({
      fetchVersions: vi.fn(async () => {
        throw new Error("nope");
      }),
    });
    const refresher = createConfigRefresher({ source, rebuild: vi.fn(async () => {}) });

    await refresher.afterRestore();
    await expect(refresher.beforeRequest()).resolves.toBeUndefined();
    expect(
      logs.error.filter((l) => l.meta?.message === "SnapStart config refresh failed"),
    ).toHaveLength(2);
  });

  it("concurrent beforeRequest calls share one in-flight retry", async () => {
    captureLogs();
    let resolveRetry!: (v: ConfigVersions) => void;
    const source = makeSource({
      fetchVersions: vi
        .fn<() => Promise<ConfigVersions>>()
        .mockRejectedValueOnce(new Error("first failure"))
        .mockReturnValueOnce(
          new Promise<ConfigVersions>((resolve) => {
            resolveRetry = resolve;
          }),
        ),
    });
    const rebuild = vi.fn(async () => {});
    const refresher = createConfigRefresher({ source, rebuild });

    await refresher.afterRestore();

    const first = refresher.beforeRequest();
    const second = refresher.beforeRequest();
    expect(source.fetchVersions).toHaveBeenCalledTimes(2);

    resolveRetry(V2);
    await Promise.all([first, second]);

    expect(source.fetchVersions).toHaveBeenCalledTimes(2);
    expect(rebuild).toHaveBeenCalledTimes(1);
  });
});
