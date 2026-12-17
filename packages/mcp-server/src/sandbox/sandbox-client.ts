import { spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import { createInterface } from "node:readline";
import { createServer } from "node:http";
import { resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import type { TokenPayload } from "../crypto/jwt.js";
import type { ScriptConfig } from "../config/schema.js";
import type { ScriptFile } from "../transport/handlers.js";
import { executeBacklogCommand } from "../tools/backlog.js";
import { materializeFiles, substituteFileRefs, type CollectedFile } from "../tools/files.js";
import { Logger, logSandbox } from "../logging/logger.js";

const BOOT_TIMEOUT = 60_000;
const SCRIPT_TIMEOUT = 30_000;

export interface SandboxOptions {
    workerPath?: string;
    binPath?: string;
    logger?: Logger;
    /**
     * How long execute() waits for a booting worker, in ms (default BOOT_TIMEOUT).
     * Counted only while a request waits: a boot started by warmUp() has no deadline of
     * its own, because Lambda freezes the process between requests and a wall-clock
     * timer would fire on thaw and kill a healthy boot. Intended for tests.
     */
    bootTimeoutMs?: number;
}

export interface SandboxClient {
    execute(
        script: string,
        token: TokenPayload,
        scriptConfig: ScriptConfig | undefined,
        readOnly?: boolean,
        files?: ScriptFile[],
    ): Promise<{ result: string; error?: string; outputFiles?: CollectedFile[] }>;
    /** Start the worker now in the background. Never throws or rejects; a boot failure is
     *  logged by the boot itself and the next execute() retries the boot. */
    warmUp(): void;
    /**
     * ワーカーの起動を完了させて、起動済みになるまで待つ。起動が未開始なら開始し、
     * 進行中の起動があればそれを共有する（warmUp() の後に呼んでも spawn は 1 回）。
     * 起動失敗時は起動エラーで reject する（warmUp() と異なりエラーを握りつぶさない）。
     * 起動期限は設けない（呼び出し元は Lambda 初期化で、自前の 130 秒制限を持つため）。
     * SnapStart の init で、スナップショット取得前に起動を完了させるために使う。
     */
    whenReady(): Promise<void>;
    shutdown(): void;
}

interface SandboxState {
    port: number;
    process: ReturnType<typeof spawn>;
}

export async function createSandboxClient(
    options?: SandboxOptions,
): Promise<SandboxClient> {
    const logger = options?.logger ?? new Logger();
    let state: SandboxState | null = null;
    let booting: { promise: Promise<SandboxState>; abort: (reason: string) => void } | null = null;

    function isAlive(): boolean {
        if (!state) return false;
        if (state.process.killed) return false;
        if (state.process.exitCode !== null) return false;
        try {
            process.kill(state.process.pid!, 0);
            return true;
        } catch {
            return false;
        }
    }

    function cleanup(): void {
        if (!state) return;
        try { state.process.kill(); } catch { /* already dead */ }
        state = null;
    }

    function ensureRunning(): Promise<SandboxState> {
        if (state && isAlive()) {
            return Promise.resolve(state);
        }
        if (booting) {
            return booting.promise;
        }

        cleanup();

        const b = boot();
        booting = b;
        const clearBooting = (): void => {
            if (booting === b) {
                booting = null;
            }
        };
        b.promise.then(clearBooting, clearBooting);
        return b.promise;
    }

    /** ensureRunning(), but give up after timeoutMs of this request's own waiting. */
    async function runningWithin(timeoutMs: number): Promise<SandboxState> {
        const running = ensureRunning();
        let timer: ReturnType<typeof setTimeout> | undefined;
        const timedOut = new Promise<never>((_, reject) => {
            timer = setTimeout(() => {
                logSandbox(logger, "error", "Deno sandbox boot timeout", { timeout_ms: timeoutMs });
                booting?.abort("Deno sandbox boot timeout");
                reject(new Error("Deno sandbox boot timeout"));
            }, timeoutMs);
        });
        try {
            return await Promise.race([running, timedOut]);
        } finally {
            clearTimeout(timer);
        }
    }

    function boot(): { promise: Promise<SandboxState>; abort: (reason: string) => void } {
        const workerPath = options?.workerPath ?? resolveDefaultWorkerPath();
        const spawnedAt = Date.now();

        const proc = spawn(workerPath, [], {
            stdio: ["pipe", "pipe", "pipe"],
        });

        logSandbox(logger, "info", "Starting sandbox worker", { workerPath });

        let started = false;
        let settled = false;
        const stderrChunks: Buffer[] = [];

        let abort: (reason: string) => void = () => {};
        const promise = new Promise<SandboxState>((resolve, reject) => {
            // The caller that timed out has already logged; just stop the worker.
            abort = (reason) => {
                if (settled) return;
                settled = true;
                try { proc.kill(); } catch { /* already dead */ }
                reject(new Error(reason));
            };

            const rl = createInterface({ input: proc.stdout! });
            rl.on("line", (line) => {
                rl.close();
                if (settled) return;

                let data: { port?: unknown; boot_ms?: Record<string, number> };
                try {
                    data = JSON.parse(line) as typeof data;
                } catch {
                    data = {};
                }
                if (typeof data.port !== "number") {
                    settled = true;
                    logSandbox(logger, "error", "Bad port line from sandbox worker", { line });
                    try { proc.kill(); } catch { /* already dead */ }
                    reject(new Error(`Bad port line: ${line}`));
                    return;
                }

                started = settled = true;
                stderrChunks.length = 0;
                const port = data.port;
                state = { port, process: proc };
                logSandbox(logger, "info", "Sandbox worker started", {
                    port,
                    boot_ms_total: Date.now() - spawnedAt,
                    ...(data.boot_ms ? { worker_boot_ms: data.boot_ms } : {}),
                });
                resolve(state);
            });

            proc.on("error", (err) => {
                if (!settled) {
                    settled = true;
                    logSandbox(logger, "error", "Sandbox boot failed", { error: err.message, workerPath });
                    reject(err);
                } else if (started) {
                    logSandbox(logger, "error", `Sandbox process error: ${err.message}`, { workerPath });
                }
            });

            proc.on("exit", (code, signal) => {
                if (!settled) {
                    settled = true;
                    const stderr = Buffer.concat(stderrChunks).toString().trim();
                    const detail = stderr ? `\n${stderr.slice(0, 500)}` : "";
                    if (code === null && signal) {
                        // Killed from outside mid-boot (e.g. the Lambda instance shutting down),
                        // not a worker failure.
                        logSandbox(logger, "warn", "Sandbox worker terminated during boot", { signal, workerPath });
                        reject(new Error(`Sandbox worker terminated during boot (${signal})`));
                        return;
                    }
                    logSandbox(logger, "error", "Sandbox boot failed", {
                        exit_code: code,
                        signal,
                        stderr: stderr.slice(0, 1000),
                        workerPath,
                    });
                    reject(new Error(`Sandbox boot failed (exit code ${code}).${detail}`));
                    return;
                }
                if (started) {
                    logSandbox(logger, "info", "Sandbox worker exited", { exit_code: code, signal });
                    if (state?.process === proc) {
                        state = null;
                    }
                }
                // Not settled-and-unstarted here means the timeout / bad-port-line path already
                // logged and killed the child; nothing more to log.
            });

            proc.stderr?.on("data", (data: Buffer) => {
                if (!started) {
                    stderrChunks.push(data);
                }
                process.stderr.write(data);
            });
        });
        return { promise, abort };
    }

    return {
        async execute(script, token, scriptConfig, readOnly, files) {
            const s = await runningWithin(options?.bootTimeoutMs ?? BOOT_TIMEOUT);

            const filePaths = files?.length ? materializeFiles(files) : null;
            const accumulatedFiles: CollectedFile[] = [];

            const { server: cbServer, port: cbPort } = await startCallbackServer(
                token, scriptConfig, readOnly ?? false, options?.binPath, filePaths?.paths,
                accumulatedFiles,
            );

            const controller = new AbortController();
            const timeout = setTimeout(
                () => controller.abort(),
                scriptConfig?.timeout_ms ?? SCRIPT_TIMEOUT,
            );

            try {
                const res = await fetch(`http://127.0.0.1:${s.port}`, {
                    method: "POST",
                    headers: { "Content-Type": "application/json" },
                    body: JSON.stringify({
                        script,
                        callbackUrl: `http://127.0.0.1:${cbPort}`,
                        // Python の random の種。worker のインスタンスは毎回同じメモリスナップショットから
                        // 作られ、SnapStart では worker の状態も実行環境間で共有されるため、Node 側で作る。
                        seed: randomBytes(32).toString("hex"),
                    }),
                    signal: controller.signal,
                });
                const data = (await res.json()) as {
                    ok: boolean;
                    result?: string;
                    error?: string;
                    category?: string;
                };
                if (data.ok) {
                    return {
                        result: data.result ?? "",
                        outputFiles: accumulatedFiles.length > 0 ? accumulatedFiles : undefined,
                    };
                }
                const errorPrefix = data.category ? `[${data.category}] ` : "";
                return {
                    result: "",
                    error: `${errorPrefix}${data.error ?? "Unknown error"}`,
                    outputFiles: accumulatedFiles.length > 0 ? accumulatedFiles : undefined,
                };
            } catch (err) {
                if ((err as Error).name === "AbortError") {
                    const limitMs = scriptConfig?.timeout_ms ?? SCRIPT_TIMEOUT;
                    logSandbox(logger, "error", "Script execution timed out", { timeout_ms: limitMs, script: script.slice(0, 2000) });
                    return { result: "", error: `Script execution timed out after ${limitMs / 1000}s. Consider reducing the number of backlog() calls or simplifying the script.` };
                }

                logSandbox(logger, "error", `Sandbox execute error: ${(err as Error).message}`, { script: script.slice(0, 2000) });
                cleanup();
                throw err;
            } finally {
                clearTimeout(timeout);
                cbServer.close();
                filePaths?.cleanup();
            }
        },

        warmUp() {
            ensureRunning().catch(() => { /* logged by boot; next execute() retries */ });
        },

        async whenReady() {
            await ensureRunning();
        },

        shutdown() {
            cleanup();
        },
    };
}

function startCallbackServer(
    token: TokenPayload,
    scriptConfig: ScriptConfig | undefined,
    readOnly: boolean,
    binPath?: string,
    filePaths?: string[],
    accumulatedFiles?: CollectedFile[],
): Promise<{ server: ReturnType<typeof createServer>; port: number }> {
    const maxCalls = scriptConfig?.max_cli_calls ?? 20;
    let callCount = 0;

    return new Promise((resolvePromise) => {
        const server = createServer(async (req, res) => {
            if (req.method !== "POST") {
                res.writeHead(405);
                res.end();
                return;
            }

            const body = await readBody(req);
            let parsed: { args: string | string[] };
            try {
                parsed = JSON.parse(body);
            } catch {
                res.writeHead(400);
                res.end(JSON.stringify({ error: "Invalid JSON" }));
                return;
            }

            let args = Array.isArray(parsed.args) ? parsed.args.join(" ") : String(parsed.args);

            if (filePaths?.length) {
                args = substituteFileRefs(args, filePaths);
            }

            callCount++;
            if (callCount > maxCalls) {
                res.writeHead(429);
                res.end(
                    JSON.stringify({
                        error: `CLI call limit exceeded: ${callCount}/${maxCalls} calls used. Reduce the number of backlog() calls or request a higher limit in config (script.max_cli_calls).`,
                    }),
                );
                return;
            }

            try {
                const result = await executeBacklogCommand(
                    args,
                    token,
                    { readOnly, binPath, additionalEnv: { BACKLOG_DOWNLOAD_MODE: "redirect" } },
                );

                if (result.exitCode !== 0) {
                    res.writeHead(200);
                    res.end(
                        JSON.stringify({ error: result.output }),
                    );
                    return;
                }

                const downloadMeta = tryParseDownloadRedirect(result.output);
                if (downloadMeta) {
                    const fileResult = await fetchFromBacklog(
                        token.space, token.bl_access_token!,
                        downloadMeta.apiPath, downloadMeta.outPath || downloadMeta.filename,
                    );
                    if (accumulatedFiles) {
                        accumulatedFiles.push(fileResult.collected);
                    }
                    res.writeHead(200, { "Content-Type": "application/json" });
                    res.end(JSON.stringify({
                        __backlog_output: `✓ Downloaded: ${downloadMeta.filename}`,
                        __backlog_files: [{
                            path: downloadMeta.outPath || `/${downloadMeta.filename}`,
                            data: fileResult.collected.data,
                        }],
                    }));
                    return;
                }

                let output: unknown;
                try {
                    output = JSON.parse(result.output);
                } catch {
                    output = result.output;
                }
                res.writeHead(200, { "Content-Type": "application/json" });
                res.end(JSON.stringify(output));
            } catch (err) {
                res.writeHead(500);
                res.end(
                    JSON.stringify({ error: (err as Error).message }),
                );
            }
        });

        server.listen(0, "127.0.0.1", () => {
            const addr = server.address();
            const port = typeof addr === "object" && addr ? addr.port : 0;
            resolvePromise({ server, port });
        });
    });
}

interface DownloadRedirectMeta {
    __download: boolean;
    apiPath: string;
    filename: string;
    outPath?: string;
}

function tryParseDownloadRedirect(output: string): DownloadRedirectMeta | null {
    try {
        const parsed = JSON.parse(output.trim()) as DownloadRedirectMeta;
        if (parsed.__download && parsed.apiPath) return parsed;
    } catch { /* not a redirect */ }
    return null;
}

async function fetchFromBacklog(
    space: string,
    accessToken: string,
    apiPath: string,
    outPath: string,
): Promise<{ collected: CollectedFile }> {
    const url = `https://${space}/api/v2${apiPath}`;
    const resp = await fetch(url, {
        headers: { Authorization: `Bearer ${accessToken}` },
    });
    if (!resp.ok) {
        throw new Error(`Backlog API error: ${resp.status} ${resp.statusText}`);
    }

    const buf = Buffer.from(await resp.arrayBuffer());
    const ct = resp.headers.get("Content-Type") || "application/octet-stream";
    const name = outPath.split("/").pop() || "download";

    return {
        collected: {
            name,
            path: outPath.startsWith("/") ? outPath : `/${outPath}`,
            data: buf.toString("base64"),
            mimeType: ct,
            size: buf.length,
            apiPath,
        },
    };
}

function readBody(req: import("node:http").IncomingMessage): Promise<string> {
    return new Promise((resolve) => {
        const chunks: Buffer[] = [];
        req.on("data", (chunk: Buffer) => chunks.push(chunk));
        req.on("end", () => resolve(Buffer.concat(chunks).toString()));
    });
}

function resolveDefaultWorkerPath(): string {
    const __dirname = dirname(fileURLToPath(import.meta.url));
    return resolve(__dirname, "..", "bin", "sandbox-worker");
}
