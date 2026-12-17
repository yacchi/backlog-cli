import { describe, it, expect, vi, beforeEach, afterEach, type MockInstance } from "vitest";
import { mkdtempSync, readFileSync, rmSync, writeFileSync, chmodSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { createSandboxClient, type SandboxClient } from "./sandbox-client.js";
import { Logger } from "../logging/logger.js";
import type { TokenPayload } from "../crypto/jwt.js";

const token = {} as unknown as TokenPayload;

const BOOT_MS_FIELD = ", boot_ms: { startup: 85, load: 690, setup: 40, snapshot: 12 }";

function okWorkerBody(portLineExtra: string): string {
    return `
import { createServer } from "node:http";
const server = createServer((req, res) => {
    let body = "";
    req.on("data", (chunk) => { body += chunk; });
    req.on("end", () => {
        const { script } = JSON.parse(body);
        res.setHeader("Content-Type", "application/json");
        res.end(JSON.stringify({ ok: true, result: "hi" }));
        if (script === "__exit__") {
            setTimeout(() => process.exit(3), 20);
        }
    });
});
server.listen(0, "127.0.0.1", () => {
    const port = server.address().port;
    console.log(JSON.stringify({ port${portLineExtra} }));
});
`;
}

const FAIL_WORKER_BODY = `
process.stderr.write("boom");
process.exit(2);
`;

// Like the ok worker, but prints its port line only after a delay (a slow boot).
function slowWorkerBody(delayMs: number): string {
    return okWorkerBody("").replace(
        "server.listen(0, \"127.0.0.1\", () => {",
        `server.listen(0, "127.0.0.1", () => setTimeout(() => {`,
    ).replace(
        "console.log(JSON.stringify({ port }));\n});",
        `console.log(JSON.stringify({ port }));\n}, ${delayMs}));`,
    );
}

const HANG_WORKER_BODY = `
import { writeFileSync } from "node:fs";
writeFileSync(new URL("pid", import.meta.url), String(process.pid));
setInterval(() => {}, 1000);
`;

const dirs: string[] = [];
let logger: Logger;
let info: MockInstance<Logger["info"]>;
let error: MockInstance<Logger["error"]>;
let warn: MockInstance<Logger["warn"]>;
let client: SandboxClient | undefined;

function writeWorker(body: string): string {
    const dir = mkdtempSync(join(tmpdir(), "sbx-"));
    dirs.push(dir);
    const path = join(dir, "worker.mjs");
    writeFileSync(path, `#!/usr/bin/env node\n${body}`);
    chmodSync(path, 0o755);
    return path;
}

function create(workerPath: string, bootTimeoutMs?: number): Promise<SandboxClient> {
    return createSandboxClient({ workerPath, logger, bootTimeoutMs });
}

function infoMessages(): string[] {
    return info.mock.calls.map((call) => (call[0] as { meta: { message: string } }).meta.message);
}

function errorMessages(): string[] {
    return error.mock.calls.map((call) => (call[0] as { error: string }).error);
}

function infoMeta(message: string): Record<string, unknown> {
    const call = info.mock.calls.find(
        (c) => (c[0] as { meta: { message: string } }).meta.message === message,
    );
    return (call![0] as { meta: Record<string, unknown> }).meta;
}

beforeEach(() => {
    logger = new Logger();
    info = vi.spyOn(logger, "info").mockImplementation(() => {});
    error = vi.spyOn(logger, "error").mockImplementation(() => {});
    warn = vi.spyOn(logger, "warn").mockImplementation(() => {});
});

afterEach(() => {
    client?.shutdown();
    client = undefined;
    for (const dir of dirs.splice(0)) {
        rmSync(dir, { recursive: true, force: true });
    }
    vi.restoreAllMocks();
});

describe("sandbox client lifecycle", () => {
    it("logs a worker exit after start as info and boots a new worker on the next execute", async () => {
        client = await create(writeWorker(okWorkerBody(BOOT_MS_FIELD)));

        const first = await client.execute("__exit__", token, undefined);
        expect(first.result).toBe("hi");

        await vi.waitFor(() => {
            expect(infoMessages()).toContain("Sandbox worker exited");
        });
        expect(infoMeta("Sandbox worker exited")).toMatchObject({ exit_code: 3, signal: null });
        expect(errorMessages()).not.toContain("Sandbox boot failed");

        const second = await client.execute("print(2)", token, undefined);
        expect(second.result).toBe("hi");
        expect(infoMessages().filter((m) => m === "Starting sandbox worker")).toHaveLength(2);
    });

    it("shares one boot between warmUp() and a concurrent execute()", async () => {
        client = await create(writeWorker(okWorkerBody(BOOT_MS_FIELD)));

        client.warmUp();
        const [a, b] = await Promise.all([
            client.execute("print(1)", token, undefined),
            client.execute("print(2)", token, undefined),
        ]);

        expect(a.result).toBe("hi");
        expect(b.result).toBe("hi");
        expect(infoMessages().filter((m) => m === "Starting sandbox worker")).toHaveLength(1);
    });

    it("rejects with the exit code and stderr on a failed boot, and retries on the next execute", async () => {
        client = await create(writeWorker(FAIL_WORKER_BODY));

        await expect(client.execute("print(1)", token, undefined)).rejects.toThrow(
            /Sandbox boot failed \(exit code 2\)\.\nboom/,
        );
        expect(errorMessages().filter((m) => m === "Sandbox boot failed")).toHaveLength(1);

        await expect(client.execute("print(2)", token, undefined)).rejects.toThrow(
            /Sandbox boot failed \(exit code 2\)/,
        );
        expect(infoMessages().filter((m) => m === "Starting sandbox worker")).toHaveLength(2);
        expect(errorMessages().filter((m) => m === "Sandbox boot failed")).toHaveLength(2);
    });

    it("logs a failed warmUp() boot without an unhandled rejection", async () => {
        client = await create(writeWorker(FAIL_WORKER_BODY));

        expect(client.warmUp()).toBeUndefined();
        await vi.waitFor(() => {
            expect(errorMessages()).toContain("Sandbox boot failed");
        });
    });

    it("kills a hung worker on boot timeout and logs only the timeout", async () => {
        const workerPath = writeWorker(HANG_WORKER_BODY);
        // 1000 ms rather than 200 ms: the worker must start and write its pid before the timeout kills it.
        client = await create(workerPath, 1000);

        await expect(client.execute("print(1)", token, undefined)).rejects.toThrow(
            "Deno sandbox boot timeout",
        );

        const pid = Number(readFileSync(join(dirname(workerPath), "pid"), "utf8"));
        await vi.waitFor(() => {
            expect(() => process.kill(pid, 0)).toThrow();
        });
        expect(errorMessages()).toEqual(["Deno sandbox boot timeout"]);
    });

    it("does not put a deadline on a warmUp() boot that no request is waiting for", async () => {
        // Simulates a Lambda freeze: the boot outlives bootTimeoutMs while nobody waits.
        client = await create(writeWorker(slowWorkerBody(600)), 200);

        client.warmUp();
        await vi.waitFor(() => {
            expect(infoMessages()).toContain("Sandbox worker started");
        }, { timeout: 3000 });

        const r = await client.execute("print(1)", token, undefined);
        expect(r.result).toBe("hi");
        expect(errorMessages()).toEqual([]);
        expect(infoMessages().filter((m) => m === "Starting sandbox worker")).toHaveLength(1);
    });

    it("counts the boot timeout from when the request starts waiting", async () => {
        // The boot takes ~1.2 s (1 s delay + node startup), longer than the 900 ms timeout,
        // so a timer started at spawn would kill it. The request joins 600 ms in and waits
        // only ~600 ms, which is within its own 900 ms.
        client = await create(writeWorker(slowWorkerBody(1000)), 900);

        client.warmUp();
        await new Promise((resolve) => setTimeout(resolve, 600));
        const r = await client.execute("print(1)", token, undefined);
        expect(r.result).toBe("hi");
        expect(errorMessages()).toEqual([]);
    });

    it("logs a worker killed from outside during boot as a warning, not a boot failure", async () => {
        const workerPath = writeWorker(HANG_WORKER_BODY);
        client = await create(workerPath);

        client.warmUp();
        const pidFile = join(dirname(workerPath), "pid");
        let pid = 0;
        await vi.waitFor(() => {
            pid = Number(readFileSync(pidFile, "utf8"));
            expect(pid).toBeGreaterThan(0);
        });
        process.kill(pid, "SIGTERM");

        await vi.waitFor(() => {
            expect(warn).toHaveBeenCalled();
        });
        const meta = (warn.mock.calls[0][0] as { meta: Record<string, unknown> }).meta;
        expect(meta).toMatchObject({ message: "Sandbox worker terminated during boot", signal: "SIGTERM" });
        expect(errorMessages()).toEqual([]);
    });

    it("accepts a port line without boot_ms and omits worker_boot_ms from the log", async () => {
        client = await create(writeWorker(okWorkerBody("")));

        await client.execute("print(1)", token, undefined);

        const meta = infoMeta("Sandbox worker started");
        expect(typeof meta.port).toBe("number");
        expect(typeof meta.boot_ms_total).toBe("number");
        expect(meta).not.toHaveProperty("worker_boot_ms");
    });
});

describe("sandbox client whenReady()", () => {
    it("shares the warmUp() boot, so only one worker is spawned", async () => {
        client = await create(writeWorker(okWorkerBody(BOOT_MS_FIELD)));

        client.warmUp();
        await client.whenReady();
        const r = await client.execute("print(1)", token, undefined);

        expect(r.result).toBe("hi");
        expect(infoMessages().filter((m) => m === "Starting sandbox worker")).toHaveLength(1);
    });

    it("resolves after the worker has started, without spawning again on execute()", async () => {
        client = await create(writeWorker(okWorkerBody(BOOT_MS_FIELD)));

        await client.whenReady();
        expect(infoMessages()).toContain("Sandbox worker started");

        const r = await client.execute("print(1)", token, undefined);
        expect(r.result).toBe("hi");
        expect(infoMessages().filter((m) => m === "Starting sandbox worker")).toHaveLength(1);
    });

    it("resolves immediately when the worker is already running", async () => {
        client = await create(writeWorker(okWorkerBody(BOOT_MS_FIELD)));

        await client.whenReady();
        await client.whenReady();

        expect(infoMessages().filter((m) => m === "Starting sandbox worker")).toHaveLength(1);
    });

    it("rejects with the boot error and does not swallow it", async () => {
        client = await create(writeWorker(FAIL_WORKER_BODY));

        await expect(client.whenReady()).rejects.toThrow(
            /Sandbox boot failed \(exit code 2\)\.\nboom/,
        );
    });

    it("applies no boot deadline, even when bootTimeoutMs is shorter than the boot", async () => {
        // The boot takes ~1.2 s, longer than the 200 ms request timeout. whenReady() must not
        // create that timer, so the boot is not killed and the promise still resolves.
        client = await create(writeWorker(slowWorkerBody(600)), 200);

        await client.whenReady();

        expect(infoMessages()).toContain("Sandbox worker started");
        expect(errorMessages()).toEqual([]);
    });
});
