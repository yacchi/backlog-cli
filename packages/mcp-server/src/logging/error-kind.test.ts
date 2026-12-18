import { afterEach, describe, expect, it, vi } from "vitest";
import { classifyToolError, type ErrorKind } from "./error-kind.js";
import { Logger, logToolCall } from "./logger.js";

type Example = [message: string, category: string | undefined, kind: ErrorKind];

const EXAMPLES: Example[] = [
    // script_syntax: the bracket tag wins over a Backlog-looking cause inside it
    ["[syntax_error] SyntaxError: invalid syntax (<exec>, line 3)", "script_error", "script_syntax"],
    ["[syntax_error] SyntaxError: x (code: 6) not found", "script_error", "script_syntax"],

    // script_cli_limit
    ["[runtime_error] Exception: CLI call limit exceeded: 51/50 calls used.", "script_error", "script_cli_limit"],

    // timeout
    ["Script execution timed out after 30s. Consider reducing the work.", "script_error", "timeout"],
    ["backlog command timed out after 30s and was stopped. Narrow the query: fewer projects, a shorter date range, or a smaller -L/--limit.", "cli_error", "timeout"],

    // output_limit
    ["backlog command output limit exceeded and the command was stopped. Narrow the query (fewer projects, a shorter date range, a smaller -L/--limit) or select fields with --json <fields> or --jq.", "cli_error", "output_limit"],

    // cli_usage
    ["unknown flag: --x", "cli_error", "cli_usage"],
    ["unknown shorthand flag: 'x' in -x", "cli_error", "cli_usage"],
    ["unknown command \"foo\" for \"backlog issue\"", "cli_error", "cli_usage"],
    ["accepts 1 arg(s), received 2", "cli_error", "cli_usage"],
    ["accepts between 1 and 2 arg(s), received 3", "cli_error", "cli_usage"],
    ["requires at least 1 arg(s), only received 0", "cli_error", "cli_usage"],
    ["invalid argument \"x\" for \"--count\" flag: strconv.ParseInt: parsing \"x\": invalid syntax", "cli_error", "cli_usage"],
    ["required flag(s) \"project\" not set", "cli_error", "cli_usage"],
    ["UNKNOWN FLAG: --X", undefined, "cli_usage"],

    // project_required
    ["project is required\nSpecify with -p/--project flag, use '-p all' ...", "cli_error", "project_required"],

    // read_only: the script-wrapped form still classifies as read_only, not script_runtime
    ["HTTP POST is not allowed in read-only mode", "cli_error", "read_only"],
    ["[runtime_error] Exception: HTTP POST is not allowed in read-only mode", "script_error", "read_only"],

    // auth
    ["Backlog API error: Authentication failure. (code: 11)", "cli_error", "auth"],
    ["Backlog API error: status 401", "cli_error", "auth"],

    // permission: "[permission_error]" is a Python sandbox error and must never land here
    ["Backlog API error: Access denied (code: 4)", "cli_error", "permission"],
    ["Backlog API error: status 403", "cli_error", "permission"],
    ["{\"errors\":[{\"message\":\"No permission\",\"code\": 5}]}", "exception", "permission"],

    // rate_limited
    ["Backlog API error: Too many requests (code: 13)", undefined, "rate_limited"],
    ["Backlog API error: status 429", undefined, "rate_limited"],

    // not_found
    ["Backlog API error: No issue. (code: 6)", "cli_error", "not_found"],
    ["[runtime_error] Exception: Backlog API error: No project. (code: 6)", "script_error", "not_found"],
    ["decode response: unexpected status code: 404", "exception", "not_found"],
    ["[runtime_error] Exception: decode response: unexpected status code: 404", "script_error", "not_found"],
    ["user not found", undefined, "not_found"],

    // invalid_request
    ["Backlog API error: Invalid request (code: 7)", undefined, "invalid_request"],
    ["Backlog API error: status 400", undefined, "invalid_request"],

    // decode_error
    ["decode response: json: unexpected end of JSON input", "exception", "decode_error"],

    // script_runtime
    ["[runtime_error] ValueError: bad value", "script_error", "script_runtime"],
    ["[import_error] ImportError: No module named 'requests'", "script_error", "script_runtime"],
    ["boom", "script_error", "script_runtime"],
    ["[permission_error] PermissionError: [Errno 13] Permission denied: '/etc/x'", "script_error", "script_runtime"],
    ["[permission_error] PermissionError: denied", undefined, "script_runtime"],

    // sandbox
    ["python sandbox is not available", "sandbox_unavailable", "sandbox"],
    ["fetch failed", "sandbox_error", "sandbox"],

    // other: digit guards and exact-case-insensitive matching
    ["Backlog API error: x (code: 50)", "cli_error", "other"],
    ["{\"code\":50}", undefined, "other"],
    ["Backlog API error: status 4040", undefined, "other"],
    ["Backlog API error: x (code: 60)", "cli_error", "other"],
    ["Backlog API error: limit must be a number", "cli_error", "other"],
    ["something odd", "exception", "other"],
    ["something odd", "cli_error", "other"],
    ["something odd", undefined, "other"],
    ["", undefined, "other"],
    ["notfound", undefined, "other"],
    ["PROJECT IS REQUIRED", "cli_error", "project_required"],
];

describe("classifyToolError", () => {
    it.each(EXAMPLES)("classifies %s [%s] as %s", (message, category, kind) => {
        expect(classifyToolError(message, category)).toBe(kind);
    });
});

describe("logToolCall", () => {
    afterEach(() => {
        vi.restoreAllMocks();
    });

    function parseLines(calls: unknown[][]): Record<string, unknown>[] {
        return calls.map((call) => JSON.parse(String(call[0])) as Record<string, unknown>);
    }

    it("sets error_kind on both the tool and audit error lines", () => {
        const stderr = vi.spyOn(process.stderr, "write").mockImplementation(() => true);
        vi.spyOn(process.stdout, "write").mockImplementation(() => true);

        logToolCall(new Logger(), { tool: "backlog", input: { args: ["issue"] } }).finish({
            error: "unknown flag: --x",
            category: "cli_error",
        });

        const lines = parseLines(stderr.mock.calls);
        expect(lines).toHaveLength(2);
        expect(lines.map((l) => l.component)).toEqual(["tool", "audit"]);
        for (const line of lines) {
            expect(line.error_kind).toBe("cli_usage");
        }
    });

    it("omits error_kind on successful calls", () => {
        const stdout = vi.spyOn(process.stdout, "write").mockImplementation(() => true);
        vi.spyOn(process.stderr, "write").mockImplementation(() => true);

        logToolCall(new Logger(), { tool: "backlog", input: { args: ["issue"] } }).finish({ output: "ok" });

        const lines = parseLines(stdout.mock.calls);
        expect(lines).toHaveLength(2);
        for (const line of lines) {
            expect(line).not.toHaveProperty("error_kind");
        }
    });
});
