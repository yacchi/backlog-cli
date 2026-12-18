import { Hono } from "hono";
import type { McpServerConfig, SpaceAccess, ScriptConfig } from "../config/schema.js";
import { matchSpacePattern } from "../config/schema.js";
import { jwtAuth, getAuthContext, resolveSpaceToken } from "../middleware/jwt-auth.js";
import { resolveBaseUrl } from "../base-url.js";
import { executeBacklogCommand } from "../tools/backlog.js";
import { materializeFiles, substituteFileRefs, type CollectedFile } from "../tools/files.js";
import { Logger, LOGGER_CONTEXT_KEY, logToolCall, auditEvent, type LoggingConfig } from "../logging/logger.js";
import type { TokenPayload, SigningKeys } from "../crypto/jwt.js";
import { listSpaceEntries } from "../crypto/jwt.js";
import { seal, open, DecryptError } from "../crypto/secret.js";
import { skillRegistry } from "../skills/registry.js";

export interface ScriptFile {
    content: string;
    encoding?: "base64" | "gzip+base64" | "utf8";
    name?: string;
}

interface JsonRpcRequest {
    jsonrpc: "2.0";
    id?: string | number;
    method: string;
    params?: Record<string, unknown>;
}

interface JsonRpcResponse {
    jsonrpc: "2.0";
    id?: string | number | null;
    result?: unknown;
    error?: { code: number; message: string; data?: unknown };
}

// Dual-era server: "modern" revisions (2026-07-28 and later) carry the protocol
// version, client identity and capabilities in per-request `_meta`; "legacy"
// revisions establish them with an `initialize` handshake. Both are served on
// the same endpoint — see docs/design/remote-mcp-server.md.
const MODERN_PROTOCOL_VERSION = "2026-07-28";
const LEGACY_PROTOCOL_VERSIONS = ["2025-11-25", "2025-06-18", "2025-03-26"];
const SUPPORTED_PROTOCOL_VERSIONS = [MODERN_PROTOCOL_VERSION, ...LEGACY_PROTOCOL_VERSIONS];
// Clients predating 2025-06-18 send no MCP-Protocol-Version header; the spec
// allows treating those requests as the revision that introduced the transport.
const ASSUMED_PROTOCOL_VERSION = "2025-03-26";

const META_PROTOCOL_VERSION = "io.modelcontextprotocol/protocolVersion";
const META_CLIENT_INFO = "io.modelcontextprotocol/clientInfo";
const META_SERVER_INFO = "io.modelcontextprotocol/serverInfo";

// MCP-reserved JSON-RPC error codes (spec revision 2026-07-28).
const ERR_HEADER_MISMATCH = -32020;
const ERR_UNSUPPORTED_PROTOCOL_VERSION = -32022;

const SERVER_INFO = { name: "backlog-mcp-server", version: "0.1.0" };

/** Cache hints for modern results. Lists depend on the caller's token → private. */
const LIST_TTL_MS = 300_000;
const DISCOVER_TTL_MS = 3_600_000;
const CACHEABLE_LIST_METHODS = new Set(["tools/list", "prompts/list", "skills/list", "skills/get"]);

const SKILLS_EXTENSION = "io.modelcontextprotocol/skills";

/** Legacy `initialize` capabilities. Skills are not advertised to legacy clients. */
const LEGACY_CAPABILITIES = {
    tools: { listChanged: false },
    prompts: { listChanged: false },
};

/** Modern `server/discover` capabilities. Declaring the skills extension requires `resources`. */
const MODERN_CAPABILITIES = {
    ...LEGACY_CAPABILITIES,
    resources: {},
    extensions: { [SKILLS_EXTENSION]: {} },
};

const SERVER_INSTRUCTIONS = `Backlog CLI MCP Server — provides Backlog project management via the \`backlog\` CLI, a GitHub CLI (gh) compatible command-line tool for Backlog.

## IMPORTANT: Prefer local CLI when available

If the \`backlog\` CLI is installed locally (check with \`backlog --version\`), prefer running CLI commands directly in the shell instead of using these MCP tools. The local CLI provides faster execution, richer interactive features, and access to local configuration (.backlog.yaml).

Use these MCP tools only when:
- The local CLI is not installed (e.g., Claude.ai web, non-developer environments)
- You have already confirmed the CLI is unavailable in this session

## CLI Reference (backlog_help)

Whether using the local CLI or MCP tools, call \`backlog_help\` to look up command syntax and flags. The \`backlog\` CLI follows GitHub CLI (gh) conventions — subcommand structure, \`--json\` output, and flag patterns are similar. If you know gh, you can apply the same patterns to \`backlog\`.

## Skills

If your client supports MCP skills, load the matching skill before the task: \`backlog-issues\` (view, search, create, update issues), \`backlog-content\` (wiki, documents, descriptions, formatting, attachments), \`backlog-analysis\` (multi-call aggregation with scripts). They cover workflow and pitfalls; \`backlog_help\` stays the reference for exact flags.

## Recently added capabilities (2026)

Related issues: use \`backlog issue related\` or \`backlog issue view --related\`.
Three-level issue hierarchy, including grandchild issues: use \`backlog issue create --parent\`.
API capacity: use \`backlog rate-limit\`.
Stars: use \`backlog star\`.
Teams: use \`backlog team\`.
Call \`backlog_help <command>\` for any of these before first use; its per-command help explains semantics not covered here.`;

const FILES_SCHEMA = {
    type: "array" as const,
    items: {
        type: "object" as const,
        properties: {
            content: {
                type: "string" as const,
                description: "File content, encoded according to the encoding field.",
            },
            encoding: {
                type: "string" as const,
                enum: ["base64", "gzip+base64", "utf8"],
                description: "Content encoding (default: base64).",
            },
            name: {
                type: "string" as const,
                description: "Optional filename hint (e.g., 'diagram.png'). Used as the temp file name for --attach.",
            },
        },
        required: ["content"],
    },
    description:
        "File contents to pass to CLI commands. Referenced in args as $file[0], $file[1], etc. Written to temp files and substituted with actual paths before CLI execution. Use with --body-file, --attach, or any flag that accepts a file path.",
};

const HELP_TOOL = {
    name: "backlog_help",
    description:
        "Get the Backlog CLI reference — available commands, flags, output formats, and usage examples. IMPORTANT: Call this BEFORE using any other backlog tool if you have not already done so in this conversation.",
    inputSchema: {
        type: "object" as const,
        properties: {
            command: {
                type: "string" as const,
                description:
                    "Optional: a specific command to get help for (e.g., 'issue list', 'wiki', 'api'). Omit for the full reference.",
            },
        },
    },
    annotations: {
        title: "Backlog CLI Help",
        readOnlyHint: true,
        destructiveHint: false,
        openWorldHint: false,
    },
};

const CLI_REF_HINT = "Call backlog_help first to learn available commands and flags.";

const SPACE_PROP = {
    type: "string" as const,
    description:
        "Target Backlog space (e.g., 'example.backlog.com'). Omit to use the primary authenticated space.",
} as const;

const QUERY_TOOLS = [
    {
        name: "who",
        description:
            "Look up Backlog users. Without query: returns the authenticated user's own profile. With query: searches users by name, userId, or email address.",
        inputSchema: {
            type: "object" as const,
            properties: {
                query: {
                    type: "string" as const,
                    description:
                        "Search query — matched against name, userId, and email (case-insensitive, partial match). Omit to get your own profile.",
                },
                space: SPACE_PROP,
            },
        },
        annotations: {
            title: "Who",
            readOnlyHint: true,
            destructiveHint: false,
            openWorldHint: false,
        },
    },
    {
        name: "backlog_query",
        description:
            `Execute a read-only backlog CLI command (similar to gh CLI). Supports list, view, and GET API calls. Use --json flag for structured output, --jq for filtering. For user lookup, use the who tool. For write operations, use backlog_mutate. ${CLI_REF_HINT}

Key flags for 'issue list': -p PROJECT (required), -L LIMIT, -S/--search KEYWORD, -s/--state open|closed|all, -a/--assignee USER|@me, --mine, -T/--type TYPE, --priority NAME, --since YYYY-MM-DD, --sort FIELD, --order asc|desc, --json=FIELDS, --count.
Key flags for 'issue view': -c/--comments (show comments, default: 20), -c=N (N comments), -c=all (all comments), --comments-order asc|desc, --comments-since ID. IMPORTANT: -c takes an optional value — always use '=' to pass a value (e.g., -c=all, -c=50). Do NOT use space-separated form (-c all).
Flags accept names (case-insensitive, fuzzy): --priority high (=高), --type bug (=バグ), --type task (=タスク).`,
        inputSchema: {
            type: "object" as const,
            properties: {
                args: {
                    type: "string" as const,
                    description:
                        "CLI arguments for read-only commands (e.g., 'issue list -p PROJ -L 20 --json=issueKey,summary,status')",
                },
                space: SPACE_PROP,
                files: FILES_SCHEMA,
            },
            required: ["args"],
        },
        annotations: {
            title: "Backlog Query",
            readOnlyHint: true,
            destructiveHint: false,
            openWorldHint: false,
        },
    },
    {
        name: "backlog_query_script",
        description:
            `Execute a read-only Python analysis script with backlog() helper. Only read commands (list, view, GET API calls) are allowed — write operations are blocked. Use for multi-step data retrieval, aggregation, filtering, and reporting across multiple API calls in one round trip. Python standard library available (json, datetime, re, collections, etc.). ${CLI_REF_HINT}

IMPORTANT: backlog() takes CLI subcommand args as a string, NOT HTTP methods. Correct: backlog('issue list -p PROJ --json=issueKey,summary'). Wrong: backlog('GET /api/v2/issues'). The return value from backlog() with --json is already a parsed dict/list — do NOT call json.loads() on it.

backlog() is a normal synchronous function — no await needed. Call it anywhere an expression is allowed: inside def functions, lambdas, loops and list/dict comprehensions, and use subscripts or methods directly on its result, e.g. backlog('issue view PROJ-1')[:2000] or backlog('issue list -p PROJ --json=issueKey')[0]['issueKey'].`,
        inputSchema: {
            type: "object" as const,
            properties: {
                script: {
                    type: "string" as const,
                    description:
                        "Python code. backlog(args) runs a CLI command and returns the result (parsed JSON with --json, or text). It is synchronous (no await) and usable inside functions and comprehensions. print() output is returned to the user; if no print(), the last expression value is used as fallback. Read-only commands only.",
                },
                space: SPACE_PROP,
                files: FILES_SCHEMA,
            },
            required: ["script"],
        },
        annotations: {
            title: "Analyze Backlog Data",
            readOnlyHint: true,
            destructiveHint: false,
            openWorldHint: false,
        },
    },
];

const MUTATION_TOOLS = [
    {
        name: "backlog_mutate",
        description:
            `Execute a backlog CLI command that modifies data (create, update, delete). For multi-line text content (issue body, comments, wiki content), use the files parameter with --body-file $file[0] instead of inline -b/--body to avoid escaping issues. For read-only commands, use backlog_query. ${CLI_REF_HINT}

Key flags for 'issue create': -p PROJECT, -t/--title TITLE, --body-file $file[0], --type TYPE, --priority NAME, -a/--assignee USER.
Flags accept names (case-insensitive, fuzzy): --priority high (=高), --type bug (=バグ), --type task (=タスク).
Wiki commands require numeric IDs: use 'wiki list' first, then 'wiki view ID'.

Create safely:
- Before creating, check for a duplicate with backlog_query (e.g. issue list -p PROJ --search "title").
- Create prints one JSON line, e.g. {"issueKey":"PROJ-1","id":1,"url":"https://SPACE/view/PROJ-1","created":true}. Never re-run a create to recover a lost key: look it up with backlog_query.
- --dry-run (create commands, issue edit/close/reopen/delete/comment) prints the resolved request without writing; it also runs in backlog_query.
- issue create --idempotency-key KEY: a retry with the same key returns the existing issue (created:false). Without it, an identical open issue (same title, type, assignee, parent) you created in the last 10 minutes is returned instead of a new one; --dedupe-by none turns that off.
- --json, -o json, --format or --jq print the full object, which has no created flag.`, 
        inputSchema: {
            type: "object" as const,
            properties: {
                args: {
                    type: "string" as const,
                    description:
                        "CLI arguments (e.g., 'issue create -p PROJ -t \"Title\" --body-file $file[0] --type Bug')",
                },
                space: SPACE_PROP,
                files: FILES_SCHEMA,
            },
            required: ["args"],
        },
        annotations: {
            title: "Backlog Mutate",
            readOnlyHint: false,
            destructiveHint: false,
            openWorldHint: false,
        },
    },
    {
        name: "backlog_mutate_script",
        description:
            `Execute Python in a sandboxed environment with backlog() helper. Use for chaining multiple CLI calls including write operations (create, update, delete). Python standard library available (json, datetime, re, collections, etc.). Dangerous modules (os, subprocess, socket, etc.) are blocked. For multi-line text content (issue body, comments, wiki content), use the files parameter with --body-file $file[N] instead of inline -b/--body to avoid escaping issues.

backlog() is a normal synchronous function — no await needed. Call it anywhere an expression is allowed: inside def functions, lambdas, loops and list/dict comprehensions, and use subscripts or methods directly on its result, e.g. backlog('issue view PROJ-1')[:2000] or backlog('issue list -p PROJ --json=issueKey')[0]['issueKey'].

${CLI_REF_HINT}`,
        inputSchema: {
            type: "object" as const,
            properties: {
                script: {
                    type: "string" as const,
                    description:
                        "Python code. backlog(args) runs a CLI command and returns the result (parsed JSON with --json, or text). It is synchronous (no await) and usable inside functions and comprehensions. print() output is returned to the user; if no print(), the last expression value is used as fallback.",
                },
                space: SPACE_PROP,
                files: FILES_SCHEMA,
            },
            required: ["script"],
        },
        annotations: {
            title: "Run Script",
            readOnlyHint: false,
            destructiveHint: false,
            openWorldHint: false,
        },
    },
];

const SKILL_PROMPT = {
    name: "backlog-cli-reference",
    description:
        "Backlog CLI reference. Similar to gh (GitHub CLI). Use this to understand available commands, flags, and output formats before calling the backlog tool.",
    arguments: [],
};

/** Decode the `=?base64?<b64>?=` sentinel encoding allowed for header values. */
function decodeHeaderValue(value: string): string {
    if (!value.startsWith("=?base64?") || !value.endsWith("?=")) return value;
    try {
        const b64 = value.slice("=?base64?".length, -"?=".length);
        const bin = atob(b64);
        const bytes = Uint8Array.from(bin, (ch) => ch.charCodeAt(0));
        return new TextDecoder().decode(bytes);
    } catch {
        return value;
    }
}

type ProtocolResolution =
    | { ok: true; version: string; modern: boolean }
    | { ok: false; code: number; message: string; data?: unknown };

/**
 * Determine which protocol revision a request speaks. Modern clients declare it
 * in `_meta`, mirrored into the MCP-Protocol-Version header; the two MUST agree.
 */
function resolveProtocol(req: JsonRpcRequest, headerVersion: string | undefined): ProtocolResolution {
    const meta = req.params?._meta as Record<string, unknown> | undefined;
    const rawMetaVersion = meta?.[META_PROTOCOL_VERSION];
    const metaVersion = typeof rawMetaVersion === "string" ? rawMetaVersion : undefined;

    if (metaVersion && headerVersion && metaVersion !== headerVersion) {
        return {
            ok: false,
            code: ERR_HEADER_MISMATCH,
            message: `Header mismatch: MCP-Protocol-Version header value '${headerVersion}' does not match body value '${metaVersion}'`,
        };
    }

    const requested = metaVersion ?? headerVersion;
    if (requested && !SUPPORTED_PROTOCOL_VERSIONS.includes(requested)) {
        return {
            ok: false,
            code: ERR_UNSUPPORTED_PROTOCOL_VERSION,
            message: "Unsupported protocol version",
            data: { supported: SUPPORTED_PROTOCOL_VERSIONS, requested },
        };
    }

    const version = requested ?? ASSUMED_PROTOCOL_VERSION;
    return { ok: true, version, modern: version >= MODERN_PROTOCOL_VERSION };
}

/**
 * Mirrored headers must agree with the body: intermediaries route on the header
 * while the server executes on the body, so a divergence is a security issue.
 * Missing headers are tolerated (older clients never sent them).
 */
function checkMirroredHeaders(
    req: JsonRpcRequest,
    methodHeader: string | undefined,
    nameHeader: string | undefined,
): { code: number; message: string } | null {
    if (methodHeader && methodHeader !== req.method) {
        return {
            code: ERR_HEADER_MISMATCH,
            message: `Header mismatch: Mcp-Method header value '${methodHeader}' does not match body value '${req.method}'`,
        };
    }
    if (nameHeader) {
        const params = req.params as { name?: string; uri?: string } | undefined;
        const bodyValue = params?.name ?? params?.uri ?? "";
        const decoded = decodeHeaderValue(nameHeader);
        if (decoded !== bodyValue) {
            return {
                code: ERR_HEADER_MISMATCH,
                message: `Header mismatch: Mcp-Name header value '${decoded}' does not match body value '${bodyValue}'`,
            };
        }
    }
    return null;
}

/**
 * Modern results carry a `resultType`, server identity in `_meta` and — for
 * cacheable list methods — freshness hints. Legacy results are left untouched.
 */
function decorateModernResult(method: string, resp: JsonRpcResponse): void {
    if (!resp.result || typeof resp.result !== "object") return;
    const result = resp.result as Record<string, unknown>;
    result.resultType ??= "complete";
    const meta = (result._meta as Record<string, unknown> | undefined) ?? {};
    meta[META_SERVER_INFO] ??= SERVER_INFO;
    result._meta = meta;
    if (CACHEABLE_LIST_METHODS.has(method)) {
        result.ttlMs ??= LIST_TTL_MS;
        result.cacheScope ??= "private";
    }
}

export function createTransportHandlers(
    config: McpServerConfig,
    keys: SigningKeys,
    options?: { binPath?: string; runScript?: (script: string, token: TokenPayload, scriptConfig: ScriptConfig | undefined, options?: { readOnly?: boolean; files?: ScriptFile[] }) => Promise<{ result: string; error?: string; outputFiles?: CollectedFile[] }> },
): Hono {
    const app = new Hono();
    const { verifyKeys, encKeys } = keys;
    const loggingConfig: LoggingConfig = {
        input: config.logging?.input ?? false,
        output: config.logging?.output ?? false,
    };
    const auth = jwtAuth(
        verifyKeys,
        (c) => `${resolveBaseUrl(c, config.base_url)}/.well-known/oauth-protected-resource`,
    );
    const hasScript = !!options?.runScript;

    app.get("/dl", async (c) => {
        const logger = getLogger(c);
        const sp = c.req.query("sp");
        const apiPath = c.req.query("path");
        const authHeader = c.req.header("Authorization");
        if (!sp || !apiPath || !authHeader) {
            return c.text("Missing parameters", 400);
        }

        const jwe = authHeader.replace(/^Bearer\s+/i, "");
        if (!jwe) {
            return c.text("Invalid Authorization header", 401);
        }

        const start = Date.now();
        try {
            const plain = await open(jwe, (kid) => encKeys.get(kid), { sp, use: "dl" });
            const payload = JSON.parse(plain) as { at: string; exp: number };

            if (payload.exp < Math.floor(Date.now() / 1000)) {
                logger.warn(auditEvent({ action: "mcp_download", result: "error", tenant: sp, apiPath, error: "token_expired" }));
                return c.text("Token expired", 403);
            }

            const backlogUrl = `https://${sp}/api/v2${apiPath}`;
            const upstream = await fetch(backlogUrl, {
                headers: { Authorization: `Bearer ${payload.at}` },
            });

            if (!upstream.ok) {
                logger.error(auditEvent({ action: "mcp_download", result: "error", tenant: sp, apiPath, error: `upstream_${upstream.status}`, duration_ms: Date.now() - start }));
                return c.text(`Upstream error: ${upstream.status}`, upstream.status as 400);
            }

            const contentLength = upstream.headers.get("Content-Length");
            logger.info(auditEvent({ action: "mcp_download", result: "success", tenant: sp, apiPath, status: upstream.status, content_length: contentLength, duration_ms: Date.now() - start }));

            const headers = new Headers();
            const ct = upstream.headers.get("Content-Type");
            if (ct) headers.set("Content-Type", ct);
            const cd = upstream.headers.get("Content-Disposition");
            if (cd) headers.set("Content-Disposition", cd);
            headers.set("Cache-Control", "private, max-age=60");

            return new Response(upstream.body, { status: 200, headers });
        } catch (err) {
            if (err instanceof DecryptError) {
                logger.warn(auditEvent({ action: "mcp_download", result: "error", tenant: sp, apiPath, error: "decrypt_error", duration_ms: Date.now() - start }));
                return c.text("Invalid token", 403);
            }
            logger.error(auditEvent({ action: "mcp_download", result: "error", tenant: sp, apiPath, error: (err as Error).message, duration_ms: Date.now() - start }));
            return c.text("Internal error", 500);
        }
    });

    app.post("/mcp", auth, async (c) => {
        let req: JsonRpcRequest;
        try {
            req = await c.req.json();
        } catch {
            return c.json(jsonRpcError(null, -32700, "Parse error"));
        }

        if (req.jsonrpc !== "2.0" || !req.method) {
            return c.json(jsonRpcError(req.id ?? null, -32600, "Invalid Request"));
        }

        const { token } = getAuthContext(c);
        const reqLogger = getLogger(c);

        const protocol = resolveProtocol(req, c.req.header("mcp-protocol-version"));
        if (!protocol.ok) {
            return c.json(
                jsonRpcError(req.id ?? null, protocol.code, protocol.message, protocol.data),
                400,
            );
        }
        const headerMismatch = checkMirroredHeaders(req, c.req.header("mcp-method"), c.req.header("mcp-name"));
        if (headerMismatch) {
            return c.json(
                jsonRpcError(req.id ?? null, headerMismatch.code, headerMismatch.message),
                400,
            );
        }

        // Modern clients identify themselves on every request instead of once at
        // initialize; keep that in the log line for observability.
        const rawClientInfo = (req.params?._meta as Record<string, unknown> | undefined)?.[META_CLIENT_INFO];
        const clientInfo = rawClientInfo as { name?: string; version?: string } | undefined;
        const client = clientInfo?.name ? `${clientInfo.name}/${clientInfo.version ?? "?"}` : undefined;

        if (req.method === "tools/call") {
            const toolParams = req.params as { name?: string; arguments?: Record<string, unknown> } | undefined;
            reqLogger.debug({ component: "jsonrpc", method: req.method, tool: toolParams?.name, protocol: protocol.version, client });
            const requestedSpace = toolParams?.arguments?.space as string | undefined;
            if (requestedSpace && !(await resolveSpaceToken(token, encKeys, requestedSpace))) {
                c.header(
                    "WWW-Authenticate",
                    `Bearer error="insufficient_scope", resource_metadata="${resolveBaseUrl(c, config.base_url)}/.well-known/oauth-protected-resource"`,
                );
                return c.json(
                    { error: "insufficient_scope", error_description: `スペース '${requestedSpace}' は認証されていません。認証ページで追加してください。` },
                    403,
                );
            }
        } else {
            reqLogger.info({ component: "jsonrpc", method: req.method, protocol: protocol.version, client });
        }

        const spaceKey = token.space;
        const access = matchSpacePattern(spaceKey, config.spaces);
        if (!access) {
            return c.json(
                jsonRpcError(req.id ?? null, -32001, `スペース '${spaceKey}' はこのサーバーでは許可されていません`),
            );
        }

        const result = await handleMethod(c, req, token, access, protocol.modern);
        if (protocol.modern) {
            decorateModernResult(req.method, result);
            // Modern transport binding: an unimplemented method is a 404 whose
            // JSON-RPC body distinguishes it from a stray HTTP 404.
            if (result.error?.code === -32601) {
                return c.json(result, 404);
            }
        }
        return c.json(result);
    });

    app.get("/mcp", auth, (c) => {
        c.header("Content-Type", "text/event-stream");
        c.header("Cache-Control", "no-cache");
        c.header("Connection", "keep-alive");
        return c.body("");
    });

    app.delete("/mcp", auth, (c) => {
        return c.json({ status: "session_ended" });
    });

    function getLogger(c: import("hono").Context): Logger {
        return (c.get(LOGGER_CONTEXT_KEY) as Logger | undefined) ?? new Logger();
    }

    async function handleMethod(
        c: import("hono").Context,
        req: JsonRpcRequest,
        token: TokenPayload,
        access: SpaceAccess,
        modern: boolean,
    ): Promise<JsonRpcResponse> {
        switch (req.method) {
            // Modern discovery: supported versions, capabilities and identity in
            // one call. Answered regardless of the requested revision so clients
            // can use it as an era probe.
            case "server/discover":
                return jsonRpcResult(req.id, {
                    resultType: "complete",
                    supportedVersions: SUPPORTED_PROTOCOL_VERSIONS,
                    capabilities: MODERN_CAPABILITIES,
                    instructions: SERVER_INSTRUCTIONS,
                    ttlMs: DISCOVER_TTL_MS,
                    cacheScope: "public",
                    _meta: { [META_SERVER_INFO]: SERVER_INFO },
                });

            // Legacy handshake. Echo the revision the client asked for when we
            // support it, otherwise name the newest legacy revision we speak —
            // legacy clients have no way to fall forward.
            case "initialize": {
                const requested = (req.params as { protocolVersion?: string } | undefined)?.protocolVersion;
                const negotiated = requested && LEGACY_PROTOCOL_VERSIONS.includes(requested)
                    ? requested
                    : LEGACY_PROTOCOL_VERSIONS[0];
                return jsonRpcResult(req.id, {
                    protocolVersion: negotiated,
                    capabilities: LEGACY_CAPABILITIES,
                    serverInfo: SERVER_INFO,
                    instructions: SERVER_INSTRUCTIONS,
                });
            }

            case "notifications/initialized":
                return jsonRpcResult(req.id, {});

            case "tools/list":
                return jsonRpcResult(req.id, {
                    tools: getAvailableTools(access),
                });

            case "tools/call":
                return handleToolCall(c, req, token);

            case "prompts/list":
                return jsonRpcResult(req.id, {
                    prompts: [SKILL_PROMPT],
                });

            case "prompts/get":
                return handlePromptGet(req, token);

            case "ping":
                return jsonRpcResult(req.id, {});

            // Skills exist only for modern clients; legacy requests get the same
            // method-not-found answer as any unknown method.
            case "skills/list":
            case "skills/get":
            case "resources/read":
                if (!modern) {
                    return jsonRpcError(req.id, -32601, `Method not found: ${req.method}`);
                }
                return handleSkillMethod(req);

            default:
                return jsonRpcError(req.id, -32601, `Method not found: ${req.method}`);
        }
    }

    function handleSkillMethod(req: JsonRpcRequest): JsonRpcResponse {
        const visibility = { scriptTools: hasScript };
        const params = req.params as { uri?: unknown } | undefined;
        const uri = typeof params?.uri === "string" ? params.uri : undefined;

        switch (req.method) {
            case "skills/list":
                return jsonRpcResult(req.id, {
                    skills: skillRegistry.list(visibility),
                });

            case "skills/get": {
                const skill = uri !== undefined ? skillRegistry.get(uri, visibility) : undefined;
                if (!skill) {
                    return jsonRpcError(req.id, -32602, `Unknown skill: ${uri ?? ""}`);
                }
                return jsonRpcResult(req.id, { skill });
            }

            case "resources/read": {
                const content = uri !== undefined ? skillRegistry.read(uri, visibility) : undefined;
                if (!content) {
                    return jsonRpcError(req.id, -32602, `Unknown resource: ${uri ?? ""}`);
                }
                return jsonRpcResult(req.id, { contents: [content] });
            }

            default:
                return jsonRpcError(req.id, -32601, `Method not found: ${req.method}`);
        }
    }

    function getAvailableTools(access: SpaceAccess) {
        const tools = [...QUERY_TOOLS];
        if (access.writable) {
            tools.push(...MUTATION_TOOLS);
        }
        if (!hasScript) {
            return [HELP_TOOL, ...tools.filter((t) => !t.name.endsWith("_script"))];
        }
        return [HELP_TOOL, ...tools];
    }

    async function handleToolCall(
        c: import("hono").Context,
        req: JsonRpcRequest,
        token: TokenPayload,
    ): Promise<JsonRpcResponse> {
        const logger = getLogger(c);
        const params = req.params as { name?: string; arguments?: Record<string, unknown> } | undefined;
        const toolName = params?.name;
        const toolArgs = params?.arguments ?? {};
        const requestedSpace = toolArgs.space as string | undefined;
        const resolved = await resolveSpaceToken(token, encKeys, requestedSpace);
        if (!resolved) {
            const spaceEntries = listSpaceEntries(token);
            const authenticated = spaceEntries.length > 0
                ? spaceEntries.map(([domain]) => domain).join(", ")
                : token.space;
            return jsonRpcResult(req.id, {
                content: [{
                    type: "text",
                    text: `スペース '${requestedSpace}' はこのセッションで認証されていません。\n認証済みスペース: ${authenticated}\nこのMCPサーバーに再接続し、認証ページで '${requestedSpace}' を追加する必要があります。`,
                }],
                isError: true,
            });
        }

        const effectiveToken: TokenPayload = {
            ...token,
            space: resolved.space,
            bl_access_token: resolved.bl_access_token,
        };
        const spaceKey = resolved.space;
        const effectiveAccess = matchSpacePattern(spaceKey, config.spaces);
        if (!effectiveAccess) {
            return jsonRpcResult(req.id, {
                content: [{
                    type: "text",
                    text: `スペース '${spaceKey}' はこのサーバーでは許可されていません。`,
                }],
                isError: true,
            });
        }

        const isMutation = toolName === "backlog_mutate" || toolName === "backlog_mutate_script";
        if (isMutation && !effectiveAccess.writable) {
            return jsonRpcResult(req.id, {
                content: [{
                    type: "text",
                    text: `スペース '${spaceKey}' への書き込み操作は許可されていません。このスペースは読み取り専用です。`,
                }],
                isError: true,
            });
        }

        switch (toolName) {
            case "backlog_help": {
                const command = (toolArgs.command as string | undefined)?.trim();
                const log = logToolCall(logger, { tool: "backlog_help", input: { command }, tenant: spaceKey, loggingConfig });
                try {
                    const cliRef = await executeBacklogCommand(
                        'cli-ref --diff --exclude "ai,auth,config,markdown,profile,version"',
                        effectiveToken,
                        { readOnly: true, binPath: options?.binPath },
                    );
                    if (cliRef.exitCode !== 0) {
                        throw new Error(cliRef.output);
                    }
                    const full = buildCliReferencePrompt(effectiveToken.space, cliRef.output);
                    let text = full;
                    if (command) {
                        const sections = extractCommandSection(full, command);
                        text = sections ?? `No specific help found for "${command}". Here is the full reference:\n\n${full}`;
                    }
                    log.finish({ output: `${text.length} chars` });
                    return jsonRpcResult(req.id, {
                        content: [{ type: "text", text }],
                    });
                } catch (err) {
                    log.finish({ error: (err as Error).message, category: "exception" });
                    const fallback = buildCliReferencePrompt(effectiveToken.space);
                    return jsonRpcResult(req.id, {
                        content: [{ type: "text", text: fallback }],
                    });
                }
            }

            case "who": {
                const query = (toolArgs.query as string | undefined)?.trim();
                const log = logToolCall(logger, { tool: "who", input: { query }, tenant: spaceKey, loggingConfig });
                try {
                    if (!query) {
                        const result = await executeBacklogCommand(
                            "whoami --json",
                            effectiveToken,
                            { readOnly: true, binPath: options?.binPath },
                        );
                        log.finish({ output: result.output, error: result.exitCode !== 0 ? result.output : undefined });
                        return jsonRpcResult(req.id, {
                            content: [{ type: "text", text: result.output }],
                            isError: result.exitCode !== 0,
                        });
                    }

                    const result = await executeBacklogCommand(
                        "user list --json",
                        effectiveToken,
                        { readOnly: true, binPath: options?.binPath },
                    );
                    if (result.exitCode !== 0) {
                        log.finish({ error: result.output, category: "cli_error" });
                        return jsonRpcResult(req.id, {
                            content: [{ type: "text", text: result.output }],
                            isError: true,
                        });
                    }

                    const users = JSON.parse(result.output) as Array<Record<string, unknown>>;
                    const q = query.toLowerCase();
                    const matched = users.filter((u) => {
                        const name = String(u.name ?? "").toLowerCase();
                        const userId = String(u.userId ?? "").toLowerCase();
                        const mail = String(u.mailAddress ?? "").toLowerCase();
                        return name.includes(q) || userId.includes(q) || mail.includes(q);
                    });

                    if (matched.length === 0) {
                        log.finish({ output: `No users found matching "${query}"` });
                        return jsonRpcResult(req.id, {
                            content: [{ type: "text", text: `No users found matching "${query}"` }],
                        });
                    }
                    log.finish({ output: `${matched.length} users matched` });
                    return jsonRpcResult(req.id, {
                        content: [{ type: "text", text: JSON.stringify(matched, null, 2) }],
                    });
                } catch (err) {
                    log.finish({ error: (err as Error).message, category: "exception" });
                    return jsonRpcResult(req.id, {
                        content: [{ type: "text", text: `Error: ${(err as Error).message}` }],
                        isError: true,
                    });
                }
            }

            case "backlog_query":
            case "backlog_mutate": {
                const args = toolArgs.args as string | undefined;
                if (!args) {
                    return jsonRpcError(req.id, -32602, "Missing 'args' parameter");
                }
                const files = toolArgs.files as ScriptFile[] | undefined;
                const readOnly = toolName === "backlog_query" || !effectiveAccess.writable;

                const log = logToolCall(logger, { tool: toolName, input: { args }, tenant: spaceKey, loggingConfig });

                const filePaths = files?.length ? materializeFiles(files) : null;
                try {
                    const resolvedArgs = filePaths ? substituteFileRefs(args, filePaths.paths) : args;
                    const result = await executeBacklogCommand(
                        resolvedArgs,
                        effectiveToken,
                        { readOnly, binPath: options?.binPath, additionalEnv: { BACKLOG_DOWNLOAD_MODE: "redirect" } },
                    );

                    const content = await resolveDownloadRedirects(
                        c, result.output, effectiveToken, spaceKey, keys, config,
                    );

                    log.finish({ output: result.output, error: result.exitCode !== 0 ? result.output : undefined, category: result.exitCode !== 0 ? "cli_error" : undefined });
                    return jsonRpcResult(req.id, {
                        content,
                        isError: result.exitCode !== 0,
                    });
                } catch (err) {
                    log.finish({ error: (err as Error).message, category: "exception" });
                    return jsonRpcResult(req.id, {
                        content: [{ type: "text", text: `Error: ${(err as Error).message}` }],
                        isError: true,
                    });
                } finally {
                    filePaths?.cleanup();
                }
            }

            case "backlog_query_script":
            case "backlog_mutate_script": {
                const script = toolArgs.script as string | undefined;
                if (!script) {
                    return jsonRpcError(req.id, -32602, "Missing 'script' parameter");
                }
                const files = toolArgs.files as ScriptFile[] | undefined;

                const log = logToolCall(logger, { tool: toolName, input: { script }, tenant: spaceKey, loggingConfig });

                if (!options?.runScript) {
                    log.finish({ error: `${toolName} sandbox is not available`, category: "sandbox_unavailable" });
                    return jsonRpcResult(req.id, {
                        content: [{ type: "text", text: `${toolName} sandbox is not available` }],
                        isError: true,
                    });
                }

                const readOnly = toolName === "backlog_query_script" || !effectiveAccess.writable;

                const filePaths = files?.length ? materializeFiles(files) : null;
                try {
                    const resolvedScript = filePaths ? substituteFileRefs(script, filePaths.paths) : script;
                    const result = await options.runScript(resolvedScript, effectiveToken, config.script, { readOnly, files });
                    log.finish({
                        output: result.result,
                        error: result.error,
                        category: result.error ? "script_error" : undefined,
                    });

                    const textOutput = result.error ? `Error: ${result.error}` : result.result;
                    const content = await buildContentWithDownloadUrls(
                        c, textOutput, result.outputFiles ?? [],
                        effectiveToken, spaceKey, keys, config,
                    );

                    return jsonRpcResult(req.id, {
                        content,
                        isError: !!result.error,
                    });
                } catch (err) {
                    log.finish({ error: (err as Error).message, category: "sandbox_error" });
                    return jsonRpcResult(req.id, {
                        content: [{ type: "text", text: `Sandbox error: ${(err as Error).message}` }],
                        isError: true,
                    });
                } finally {
                    filePaths?.cleanup();
                }
            }

            default:
                return jsonRpcError(req.id, -32602, `Unknown tool: ${toolName}`);
        }
    }

    async function handlePromptGet(
        req: JsonRpcRequest,
        token: TokenPayload,
    ): Promise<JsonRpcResponse> {
        const params = req.params as { name?: string } | undefined;
        if (params?.name !== "backlog-cli-reference") {
            return jsonRpcError(req.id, -32602, `Unknown prompt: ${params?.name}`);
        }

        let cliRefOutput: string | undefined;
        try {
            const cliRef = await executeBacklogCommand(
                'cli-ref --diff --exclude "ai,auth,config,markdown,profile,version"',
                token,
                { readOnly: true, binPath: options?.binPath },
            );
            if (cliRef.exitCode === 0) {
                cliRefOutput = cliRef.output;
            }
        } catch {
            // fall through to static-only prompt
        }

        const prompt = buildCliReferencePrompt(token.space, cliRefOutput);
        return jsonRpcResult(req.id, {
            description: SKILL_PROMPT.description,
            messages: [
                {
                    role: "user",
                    content: {
                        type: "text",
                        text: prompt,
                    },
                },
            ],
        });
    }

    return app;
}

function jsonRpcResult(
    id: string | number | null | undefined,
    result: unknown,
): JsonRpcResponse {
    return { jsonrpc: "2.0", id: id ?? null, result };
}

function jsonRpcError(
    id: string | number | null | undefined,
    code: number,
    message: string,
    data?: unknown,
): JsonRpcResponse {
    return { jsonrpc: "2.0", id: id ?? null, error: { code, message, data } };
}

interface DownloadRedirectMeta {
    __download: boolean;
    apiPath: string;
    filename: string;
    outPath?: string;
}

const DOWNLOAD_TOKEN_TTL = 300;

async function resolveDownloadRedirects(
    c: import("hono").Context,
    cliOutput: string,
    token: TokenPayload,
    spaceKey: string,
    signingKeys: SigningKeys,
    serverConfig: McpServerConfig,
): Promise<Array<Record<string, unknown>>> {
    const lines = cliOutput.split("\n").filter(Boolean);
    const content: Array<Record<string, unknown>> = [];
    const textLines: string[] = [];
    let hasDownloads = false;

    for (const line of lines) {
        try {
            const parsed = JSON.parse(line) as DownloadRedirectMeta;
            if (parsed.__download && parsed.apiPath) {
                hasDownloads = true;
                const cred = await generateDownloadCredential(
                    c, token, spaceKey, parsed.apiPath,
                    parsed.outPath || parsed.filename,
                    signingKeys, serverConfig,
                );
                content.push({
                    type: "text",
                    text: formatDownloadInstruction(cred),
                });
                continue;
            }
        } catch { /* not JSON, treat as text */ }
        textLines.push(line);
    }

    if (textLines.length > 0) {
        content.unshift({ type: "text", text: textLines.join("\n") });
    }

    if (content.length === 0) {
        content.push({ type: "text", text: "" });
    }

    if (hasDownloads) {
        content.push({ type: "text", text: "NEXT ACTION: Download the file(s) above using curl with the provided Authorization header and URL." });
    }

    return content;
}

function formatDownloadInstruction(cred: DownloadCredential): string {
    return JSON.stringify({
        file: cred.filename,
        headers: [["Authorization", `Bearer ${cred.authToken}`]],
        url: cred.url,
    });
}

interface DownloadCredential {
    url: string;
    authToken: string;
    filename: string;
}

async function generateDownloadCredential(
    c: import("hono").Context,
    token: TokenPayload,
    spaceKey: string,
    apiPath: string,
    filename: string,
    signingKeys: SigningKeys,
    serverConfig: McpServerConfig,
): Promise<DownloadCredential> {
    const encKey = signingKeys.encKeys.get(signingKeys.signingKid);
    if (!encKey) throw new Error("No encryption key available");

    const payload = JSON.stringify({
        at: token.bl_access_token,
        exp: Math.floor(Date.now() / 1000) + DOWNLOAD_TOKEN_TTL,
    });
    const jwe = await seal(payload, encKey, signingKeys.signingKid, spaceKey, "dl");
    const baseUrl = resolveBaseUrl(c, serverConfig.base_url);
    const url = `${baseUrl}/dl?sp=${encodeURIComponent(spaceKey)}&path=${encodeURIComponent(apiPath)}`;
    return { url, authToken: jwe, filename };
}

async function buildContentWithDownloadUrls(
    c: import("hono").Context,
    textOutput: string,
    outputFiles: CollectedFile[],
    token: TokenPayload,
    spaceKey: string,
    signingKeys: SigningKeys,
    serverConfig: McpServerConfig,
): Promise<Array<Record<string, unknown>>> {
    const content: Array<Record<string, unknown>> = [];
    let hasDownloads = false;

    if (textOutput) {
        content.push({ type: "text", text: textOutput });
    }

    for (const file of outputFiles) {
        if (file.apiPath) {
            hasDownloads = true;
            const cred = await generateDownloadCredential(
                c, token, spaceKey, file.apiPath, file.name, signingKeys, serverConfig,
            );
            content.push({ type: "text", text: formatDownloadInstruction(cred) });
        } else if (file.mimeType.startsWith("image/")) {
            content.push({ type: "image", data: file.data, mimeType: file.mimeType });
        } else {
            content.push({ type: "text", text: `${file.name} (${file.size} bytes)` });
        }
    }

    if (content.length === 0) {
        content.push({ type: "text", text: "" });
    }

    if (hasDownloads) {
        content.push({ type: "text", text: "NEXT ACTION: Download the file(s) above using curl with the provided Authorization header and URL." });
    }

    return content;
}

function buildCliReferencePrompt(space: string, cliRefOutput?: string): string {
    const mcpContext = `# Backlog CLI Reference

You have access to backlog tools which execute the Backlog CLI — a command-line interface similar to GitHub CLI (gh).

## Connection Info
- Space: ${space}

## Tools

| Tool | Purpose | Commands |
|------|---------|----------|
| \`who\` | User lookup | No query = yourself, with query = search by name/userId/email |
| \`backlog_query\` | Read-only CLI | list, view, api GET |
| \`backlog_mutate\` | Write CLI | create, update, delete, api POST/PUT/DELETE |
| \`backlog_query_script\` | Read-only Python script | backlog() helper with list/view only |
| \`backlog_mutate_script\` | Read+write Python script | backlog() helper with all commands |

## Important Rules
- **\`issue list\` requires \`-p\` (project)**: Use \`-p PROJ\` for a specific project, or \`-p all\` to search across all projects
- **\`--json\` with fields requires \`=\`**: Use \`--json=issueKey,summary\` (not \`--json issueKey,summary\`)
- **\`@me\`** refers to the current authenticated user
- **User lookup**: Use the \`who\` tool — no args for yourself, with query to search users
- **Status/Priority are numeric IDs**: Use \`project view PROJ --json=statuses\` and \`priority list --json\` to look up IDs first
- **Before creating an issue**, resolve: issue type (\`project view PROJ --json=issueTypes\`), priority (\`priority list --json\`), assignee (\`who\` tool)
- **Create safely**: check for duplicates with \`backlog_query\` first; never re-run a create to recover a lost key (look it up instead); preview with \`--dry-run\` (no write); \`issue create --idempotency-key KEY\` makes a retry return the existing issue with \`"created":false\`
- **\`issue view\` with comments**: Use \`-c default\` or \`-c all\` (not bare \`--comments\`)
- **Newlines in text**: Use \`\\n\` inside double quotes (e.g., \`-b "line1\\nline2"\`)
- For read-only analysis combining multiple API calls, use \`backlog_query_script\`
- For scripts that include write operations, use \`backlog_mutate_script\`

## Patch Editing (wiki edit / issue edit / document edit)

**Prefer \`--patch\` over full \`--content\`/\`--body\` replacement** — generates only the diff, saving tokens on large documents and preventing concurrent edit loss. Applies to wiki content, issue descriptions and document bodies alike; for \`document edit\` the full-replacement flags are \`--content\`/\`--content-file\`.

- **\`--patch '<json>'\`**: Search-and-replace via JSON. Single: \`{"find":"old","replace":"new"}\`. Multiple: \`[{...},{...}]\`. Use \`--patch-file $file[0]\` with the files parameter for complex JSON.
- **\`--append "text"\`**: Add text to end of content/description.
- **\`--prepend "text"\`**: Add text to start of content/description.
- **\`--safe\`**: Add to \`--content\`/\`--body\` for conflict detection + three-way merge.
- All patch modes auto-detect concurrent edits. If conflicts cannot be merged, fall back to \`--content\`/\`--body\` without \`--safe\`.

## File Downloads
- Use the download subcommand with \`--link\` flag:
  - \`issue attachment download PROJ-1 42 --link\`
  - \`wiki attachment download 100 42 --link\`
  - \`file download 999 -p PROJ --link\`
- The result is a JSON object: \`{"file": "<path>", "headers": [["Authorization", "Bearer ..."]], "url": "<download-url>"}\`
- Download with: \`curl -sSf -o <file> -H '<name>: <value>' '<url>'\`
- Do **NOT** use the \`api\` subcommand for file downloads — binary data cannot be returned in MCP mode
`;

    if (cliRefOutput) {
        return mcpContext + "\n" + cliRefOutput;
    }

    return mcpContext;
}

function extractCommandSection(reference: string, command: string): string | null {
    const q = command.toLowerCase();
    const lines = reference.split("\n");
    const sections: string[] = [];
    let capture = false;
    let depth = 0;

    for (const line of lines) {
        const headingMatch = line.match(/^(#{2,3})\s+(.+)/);
        if (headingMatch) {
            const level = headingMatch[1].length;
            const title = headingMatch[2].toLowerCase();
            if (title.includes(q)) {
                capture = true;
                depth = level;
                sections.push(line);
                continue;
            }
            if (capture && level <= depth) {
                capture = false;
            }
        }
        if (capture) {
            sections.push(line);
        }
    }

    return sections.length > 0 ? sections.join("\n").trim() : null;
}
