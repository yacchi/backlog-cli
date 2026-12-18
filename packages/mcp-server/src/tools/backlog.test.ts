import { describe, it, expect, beforeAll, afterAll } from "vitest";
import { mkdtemp, writeFile, chmod, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { parseArgs, executeBacklogCommand, timeoutMessage, OUTPUT_LIMIT_MESSAGE } from "./backlog.js";
import type { TokenPayload } from "../crypto/jwt.js";

const TOKEN: TokenPayload = { space: "example", iat: 0, bl_access_token: "test-token" };

describe("parseArgs", () => {
    it("splits simple args", () => {
        expect(parseArgs("issue list --project PROJ")).toEqual([
            "issue", "list", "--project", "PROJ",
        ]);
    });

    it("handles double quotes", () => {
        expect(parseArgs('issue create --summary "Hello World"')).toEqual([
            "issue", "create", "--summary", "Hello World",
        ]);
    });

    it("handles single quotes", () => {
        expect(parseArgs("issue list --jq '.[] | select(.x)'")).toEqual([
            "issue", "list", "--jq", ".[] | select(.x)",
        ]);
    });

    it("handles escaped characters outside quotes", () => {
        expect(parseArgs("issue create --summary Hello\\ World")).toEqual([
            "issue", "create", "--summary", "Hello World",
        ]);
    });

    it("interprets escape sequences inside double quotes", () => {
        // MCP JSON delivers literal backslash + n as two chars; parseArgs converts to newline
        const input = 'issue create -b "line1\\nline2"';
        expect(parseArgs(input)).toEqual([
            "issue", "create", "-b", "line1\nline2",
        ]);
    });

    it("handles escaped double quote inside double quotes", () => {
        expect(parseArgs('issue create -b "say \\"hello\\""')).toEqual([
            "issue", "create", "-b", 'say "hello"',
        ]);
    });

    it("preserves unknown escapes inside double quotes", () => {
        const input = 'issue create -b "path\\x"';
        expect(parseArgs(input)).toEqual([
            "issue", "create", "-b", "path\\x",
        ]);
    });

    it("preserves all characters inside single quotes", () => {
        expect(parseArgs("issue create -b 'line1\\nline2'")).toEqual([
            "issue", "create", "-b", "line1\\nline2",
        ]);
    });

    it("handles empty input", () => {
        expect(parseArgs("")).toEqual([]);
    });

    it("handles multiple spaces", () => {
        expect(parseArgs("issue   list   --project   PROJ")).toEqual([
            "issue", "list", "--project", "PROJ",
        ]);
    });
});

describe("timeoutMessage", () => {
    it("renders milliseconds as seconds", () => {
        expect(timeoutMessage(30_000)).toContain("timed out after 30s and was stopped");
        expect(timeoutMessage(200)).toContain("timed out after 0.2s and was stopped");
    });
});

describe("executeBacklogCommand", () => {
    let fakeDir: string;
    let sleepBin: string;
    let bigBin: string;
    let failBin: string;
    let selfkillBin: string;

    beforeAll(async () => {
        fakeDir = await mkdtemp(join(tmpdir(), "backlog-exec-"));
        sleepBin = join(fakeDir, "sleep");
        bigBin = join(fakeDir, "big");
        failBin = join(fakeDir, "fail");
        selfkillBin = join(fakeDir, "selfkill");

        const sources: Array<[string, string[]]> = [
            [sleepBin, [
                `process.stdout.write("partial\\n");`,
                `setTimeout(() => {}, 10_000);`,
            ]],
            [bigBin, [
                `process.stdout.write("x".repeat(4096));`,
            ]],
            [failBin, [
                `process.stderr.write("boom\\n");`,
                `process.exitCode = 3;`,
            ]],
            [selfkillBin, [
                `process.stdout.write("partial\\n", () => process.kill(process.pid, "SIGKILL"));`,
            ]],
        ];
        for (const [path, body] of sources) {
            const src = [`#!${process.execPath}`, ...body, ``].join("\n");
            await writeFile(path, src, { mode: 0o755 });
            await chmod(path, 0o755);
        }
    });

    afterAll(async () => {
        await rm(fakeDir, { recursive: true, force: true });
    });

    it("reports a timeout stop as exit 124 with the timeout message and discards partial output", async () => {
        const result = await executeBacklogCommand("issue list", TOKEN, {
            binPath: sleepBin,
            timeoutMs: 200,
        });
        expect(result).toEqual({ output: timeoutMessage(200), exitCode: 124 });
    });

    it("reports a maxBuffer stop as exit 1 with the output limit message, not as a timeout", async () => {
        const result = await executeBacklogCommand("issue list", TOKEN, {
            binPath: bigBin,
            maxBufferBytes: 1024,
        });
        expect(result).toEqual({ output: OUTPUT_LIMIT_MESSAGE, exitCode: 1 });
    });

    it("keeps the exit code and output of a normal non-zero exit", async () => {
        const result = await executeBacklogCommand("issue list", TOKEN, { binPath: failBin });
        expect(result).toEqual({ output: "boom\n", exitCode: 3 });
    });

    it("reports a child killed by an outside signal as exit 1 with its output", async () => {
        const result = await executeBacklogCommand("issue list", TOKEN, { binPath: selfkillBin });
        expect(result).toEqual({ output: "partial\n", exitCode: 1 });
    });
});
