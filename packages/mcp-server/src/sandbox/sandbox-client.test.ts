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

const HANG_WORKER_BODY = `
import { writeFileSync } from "node:fs";
writeFileSync(new URL("pid", import.meta.url), String(process.pid));
setInterval(() => {}, 1000);
`;

const dirs: string[] = [];
let logger: Logger;
let info: MockInstance<Logger["info"]>;
let error: MockInstance<Logger["error"]>;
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

    it("accepts a port line without boot_ms and omits worker_boot_ms from the log", async () => {
        client = await create(writeWorker(okWorkerBody("")));

        await client.execute("print(1)", token, undefined);

        const meta = infoMeta("Sandbox worker started");
        expect(typeof meta.port).toBe("number");
        expect(typeof meta.boot_ms_total).toBe("number");
        expect(meta).not.toHaveProperty("worker_boot_ms");
    });
});
