export type ErrorKind =
    | "script_syntax" | "script_cli_limit" | "timeout" | "output_limit" | "cli_usage" | "project_required" | "read_only"
    | "auth" | "permission" | "rate_limited" | "not_found" | "invalid_request"
    | "decode_error" | "script_runtime" | "sandbox" | "other";

interface Rule {
    kind: ErrorKind;
    test: (msg: string, category?: string) => boolean;
}

function contains(text: string): (msg: string) => boolean {
    const needle = text.toLowerCase();
    return (msg) => msg.toLowerCase().includes(needle);
}

function matches(...patterns: (RegExp | RegExp[])[]): (msg: string) => boolean {
    const flat = patterns.flat();
    return (msg) => flat.some((p) => p.test(msg));
}

/** Matches `"code": N` (JSON) or `(code: N)` (Backlog API error text). */
function code(n: number): RegExp[] {
    return [
        new RegExp(`"code"\\s*:\\s*${n}(?!\\d)`, "i"),
        new RegExp(`\\(code:\\s*${n}\\)`, "i"),
    ];
}

function status(n: number): RegExp {
    return new RegExp(`status(?: code)?:?\\s*${n}(?!\\d)`, "i");
}

/** All kinds, in the rule order of the table below. */
export const ERROR_KINDS: readonly ErrorKind[] = [
    "script_syntax",
    "script_cli_limit",
    "timeout",
    "output_limit",
    "cli_usage",
    "project_required",
    "read_only",
    "auth",
    "permission",
    "rate_limited",
    "not_found",
    "invalid_request",
    "decode_error",
    "script_runtime",
    "sandbox",
    "other",
];

// Order matters: the first matching rule wins.
const RULES: readonly Rule[] = [
    { kind: "script_syntax", test: contains("[syntax_error]") },
    { kind: "script_cli_limit", test: contains("CLI call limit exceeded") },
    { kind: "timeout", test: contains("timed out") },
    { kind: "output_limit", test: contains("output limit exceeded") },
    {
        kind: "cli_usage",
        test: matches(
            /unknown (shorthand )?flag/i,
            /unknown command/i,
            /accepts (\d+|between \d+ and \d+) arg\(s\)/i,
            /requires at (least|most) \d+ arg\(s\)/i,
            /invalid argument .* for .*flag/i,
            /required flag\(s\)/i,
        ),
    },
    { kind: "project_required", test: contains("project is required") },
    { kind: "read_only", test: contains("not allowed in read-only mode") },
    { kind: "auth", test: matches(code(11), status(401)) },
    { kind: "permission", test: matches(code(4), code(5), status(403)) },
    { kind: "rate_limited", test: matches(code(13), status(429)) },
    {
        kind: "not_found",
        test: matches(code(6), status(404), /\bnot found\b/i),
    },
    { kind: "invalid_request", test: matches(code(7), status(400)) },
    { kind: "decode_error", test: contains("decode response") },
    {
        kind: "script_runtime",
        test: (msg, category) =>
            contains("[runtime_error]")(msg)
            || contains("[import_error]")(msg)
            || contains("[permission_error]")(msg)
            || category === "script_error",
    },
    {
        kind: "sandbox",
        test: (_msg, category) => category === "sandbox_unavailable" || category === "sandbox_error",
    },
];

/** Classify a tool error message (plus the optional logToolCall category). Pure, never throws. */
export function classifyToolError(error: string, category?: string): ErrorKind {
    for (const rule of RULES) {
        if (rule.test(error, category)) {
            return rule.kind;
        }
    }
    return "other";
}
