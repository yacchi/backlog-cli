import { describe, it, expect, beforeAll, afterAll } from "vitest";
import { createHash } from "node:crypto";
import { mkdtemp, writeFile, chmod, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createMcpApp } from "../index.js";
import { loadSigningKeys, signToken } from "../crypto/jwt.js";
import { seal } from "../crypto/secret.js";
import { generateKeyPair, exportJWK } from "jose";
import type { McpServerConfig } from "../config/schema.js";
import { readJson } from "../test-support/http.js";

/**
 * Loose shape of a JSON-RPC response body as read back in these tests.
 * `result` and `error` are both typed as always-present so call sites don't
 * need `!` on every access — at runtime only one of the two is ever set,
 * and each test only ever reads the one that applies to its scenario.
 */
interface JsonRpcTestResponse<T = Record<string, unknown>> {
    result: T;
    error: {
        code: number;
        message: string;
        data: { supported?: string[]; requested?: string };
    };
}

interface InitializeResult {
    protocolVersion: string;
    serverInfo: { name: string };
    capabilities: { tools?: unknown; prompts?: unknown };
    instructions: string;
}

interface ToolsListResult {
    tools: Array<{ name: string; description?: string }>;
}

interface PromptsListResult {
    prompts: Array<{ name: string }>;
}

interface PromptsGetResult {
    messages: Array<{ content: { text: string } }>;
}

interface ToolCallResult {
    content: Array<{ text: string }>;
    isError?: boolean;
}

interface DiscoverResult {
    resultType: string;
    supportedVersions: string[];
    capabilities: { tools?: unknown };
    instructions: string;
    _meta: Record<string, { name: string }>;
    cacheScope: string;
    ttlMs: number;
}

interface ModernListResult {
    resultType: string;
    ttlMs: number;
    cacheScope: string;
    _meta: Record<string, { name: string }>;
    tools: unknown[];
}

let testJwksJson: string;
let testKid: string;

async function initTestKeys() {
    if (testJwksJson) return;
    const { privateKey } = await generateKeyPair("EdDSA", { crv: "Ed25519", extractable: true });
    const privJwk = await exportJWK(privateKey);
    testKid = "test-key-1";
    const jwks = { keys: [{ ...privJwk, kid: testKid, kty: "OKP", crv: "Ed25519" }] };
    testJwksJson = JSON.stringify(jwks);
}

function makeConfig(): McpServerConfig {
    return {
        base_url: "https://mcp.example.com",
        relay_url: "https://relay.example.com",
        jwks: testJwksJson,
        backlog_app: { client_id: "test-client-id" },
        spaces: [
            { pattern: "mycompany\\.backlog\\.jp", writable: true },
        ],
        default_spaces: ["mycompany.backlog.jp"],
    };
}

/** Seal a raw Backlog access token the way the server does before issuing it. */
async function sealAt(domain: string, value: string): Promise<string> {
    const keys = await loadSigningKeys(testJwksJson);
    const sealKey = keys.encKeys.get(keys.signingKid)!;
    return seal(value, sealKey, keys.signingKid, domain, "at");
}

async function makeAccessToken(): Promise<string> {
    const keys = await loadSigningKeys(testJwksJson);
    const now = Math.floor(Date.now() / 1000);
    return signToken(
        {
            bl_access_token: await sealAt("mycompany.backlog.jp", "test-backlog-token"),
            bl_expires_at: now + 3600,
            space: "mycompany.backlog.jp",
            iat: now,
            exp: now + 3600,
        },
        keys.signingKey,
        keys.signingKid,
    );
}

async function jsonRpcRequest<T = Record<string, unknown>>(
    app: Awaited<ReturnType<typeof createMcpApp>>,
    method: string,
    params?: Record<string, unknown>,
    token?: string,
): Promise<JsonRpcTestResponse<T>> {
    const accessToken = token ?? (await makeAccessToken());
    const res = await app.request("/mcp", {
        method: "POST",
        headers: {
            "Content-Type": "application/json",
            Authorization: `Bearer ${accessToken}`,
        },
        body: JSON.stringify({
            jsonrpc: "2.0",
            id: 1,
            method,
            params,
        }),
    });
    return readJson<JsonRpcTestResponse<T>>(res);
}

describe("MCP transport — initialize", () => {
    it("returns server info and capabilities", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest<InitializeResult>(app, "initialize", {
            protocolVersion: "2025-03-26",
            capabilities: {},
            clientInfo: { name: "test", version: "1.0" },
        });
        expect(res.result.protocolVersion).toBe("2025-03-26");
        expect(res.result.serverInfo.name).toBe("backlog-mcp-server");
        expect(res.result.capabilities.tools).toBeDefined();
        expect(res.result.capabilities.prompts).toBeDefined();
    });

    it("includes instructions in initialize", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest<InitializeResult>(app, "initialize", {
            protocolVersion: "2025-03-26",
            capabilities: {},
            clientInfo: { name: "test", version: "1.0" },
        });
        expect(res.result.instructions).toBeTypeOf("string");
        expect(res.result.instructions).toContain("Prefer local CLI");
    });
});

describe("MCP transport — tools/list", () => {
    it("lists query and mutation tools (no script tools without sandbox)", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest<ToolsListResult>(app, "tools/list");
        const tools = res.result.tools;
        const names = tools.map((t: { name: string }) => t.name);
        expect(names).toContain("backlog_help");
        expect(names).toContain("who");
        expect(names).toContain("backlog_query");
        expect(names).toContain("backlog_mutate");
        const mutationTool = tools.find((tool: { name: string }) => tool.name === "backlog_mutate");
        expect(mutationTool?.description).toMatch(/--dry-run[\s\S]*--idempotency-key/);
        expect(names).not.toContain("backlog_query_script");
        expect(names).not.toContain("backlog_mutate_script");
    });
});

describe("MCP transport — auth", () => {
    it("rejects request without Bearer token", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await app.request("/mcp", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
                jsonrpc: "2.0",
                id: 1,
                method: "ping",
            }),
        });
        expect(res.status).toBe(401);
    });

    it("rejects expired token", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const keys = await loadSigningKeys(testJwksJson);
        const now = Math.floor(Date.now() / 1000);
        const expired = await signToken(
            {
                bl_access_token: "expired",
                space: "mycompany.backlog.jp",
                iat: now - 7200,
                exp: now - 3600,
            },
            keys.signingKey,
            keys.signingKid,
        );
        const res = await app.request("/mcp", {
            method: "POST",
            headers: {
                "Content-Type": "application/json",
                Authorization: `Bearer ${expired}`,
            },
            body: JSON.stringify({
                jsonrpc: "2.0",
                id: 1,
                method: "ping",
            }),
        });
        expect(res.status).toBe(401);
    });
});

describe("MCP transport — tools/call backlog", () => {
    it("rejects missing args", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest(app, "tools/call", {
            name: "backlog",
            arguments: {},
        });
        expect(res.error).toBeDefined();
        expect(res.error.code).toBe(-32602);
    });

    it("rejects unknown tool", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest(app, "tools/call", {
            name: "nonexistent",
            arguments: {},
        });
        expect(res.error).toBeDefined();
    });
});

describe("MCP transport — prompts", () => {
    it("lists prompts", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest<PromptsListResult>(app, "prompts/list");
        expect(res.result.prompts).toHaveLength(1);
        expect(res.result.prompts[0].name).toBe("backlog-cli-reference");
    });

    it("gets prompt content", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest<PromptsGetResult>(app, "prompts/get", {
            name: "backlog-cli-reference",
        });
        expect(res.result.messages).toHaveLength(1);
        expect(res.result.messages[0].content.text).toContain("Backlog CLI Reference");
        expect(res.result.messages[0].content.text).toContain("mycompany");
    });

    it("rejects unknown prompt", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest(app, "prompts/get", {
            name: "nonexistent",
        });
        expect(res.error).toBeDefined();
    });
});

describe("MCP transport — tools/call backlog_help", () => {
    it("returns full CLI reference without command arg", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest<ToolCallResult>(app, "tools/call", {
            name: "backlog_help",
            arguments: {},
        });
        expect(res.result.content[0].text).toContain("Backlog CLI Reference");
        expect(res.result.content[0].text).toContain("mycompany");
        expect(res.result.content[0].text).toContain("backlog.jp");
    });

    it("returns filtered section for specific command", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest<ToolCallResult>(app, "tools/call", {
            name: "backlog_help",
            arguments: { command: "issue" },
        });
        expect(res.result.content[0].text).toContain("issue");
        expect(res.result.isError).toBeUndefined();
    });

    it("falls back to full reference for unknown command", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest<ToolCallResult>(app, "tools/call", {
            name: "backlog_help",
            arguments: { command: "nonexistent_command" },
        });
        expect(res.result.content[0].text).toContain("Backlog CLI Reference");
    });
});

describe("MCP transport — tools/call who", () => {
    const CODE5_LINE = "Error: failed to get users: API error (status 403): You do not have permission. (code: 5)";
    const USERS = [
        { id: 1, userId: "alice", name: "Alice Smith", roleType: 2, lang: "ja", mailAddress: "alice@example.com" },
        { id: 2, userId: "bob", name: "山田 太郎", roleType: 2, lang: "ja", mailAddress: "yamada@example.jp" },
    ];
    const SEARCH_CASES: Array<[string, number[]]> = [
        ["ALICE", [0]],
        ["BoB", [1]],
        ["example.JP", [1]],
        ["山田", [1]],
        ["example", [0, 1]],
    ];

    let fakeDir: string;
    let okBin: string;
    let failBin: string;

    beforeAll(async () => {
        fakeDir = await mkdtemp(join(tmpdir(), "backlog-who-"));
        okBin = join(fakeDir, "ok");
        failBin = join(fakeDir, "fail");

        // Fake CLI: only `user list --json` and `whoami --json` succeed. Anything else
        // (including the old `api /api/v2/users`) fails with the logged code-5 error.
        const okSrc = [
            `#!${process.execPath}`,
            `const args = process.argv.slice(2).join(" ");`,
            `if (args === "user list --json") {`,
            `    process.stdout.write(${JSON.stringify(JSON.stringify(USERS))});`,
            `} else if (args === "whoami --json") {`,
            `    process.stdout.write(${JSON.stringify(JSON.stringify({ id: 1, userId: "alice", name: "Alice Smith" }))});`,
            `} else {`,
            `    process.stderr.write(${JSON.stringify(CODE5_LINE + "\n")});`,
            `    process.exitCode = 1;`,
            `}`,
            ``,
        ].join("\n");
        const failSrc = [
            `#!${process.execPath}`,
            `process.stderr.write(${JSON.stringify(CODE5_LINE + "\n")});`,
            `process.exitCode = 1;`,
            ``,
        ].join("\n");

        await writeFile(okBin, okSrc, { mode: 0o755 });
        await chmod(okBin, 0o755);
        await writeFile(failBin, failSrc, { mode: 0o755 });
        await chmod(failBin, 0o755);
    });

    afterAll(async () => {
        await rm(fakeDir, { recursive: true, force: true });
    });

    it.each(SEARCH_CASES)("matches name, userId or mailAddress case-insensitively: %s", async (query, indexes) => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig(), binPath: okBin });
        const res = await jsonRpcRequest<ToolCallResult>(app, "tools/call", {
            name: "who",
            arguments: { query },
        });
        expect(res.result.isError).toBeUndefined();
        expect(JSON.parse(res.result.content[0].text)).toEqual(indexes.map((i) => USERS[i]));
    });

    it("reports no match as plain text, not an error", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig(), binPath: okBin });
        const res = await jsonRpcRequest<ToolCallResult>(app, "tools/call", {
            name: "who",
            arguments: { query: "nobody" },
        });
        expect(res.result.isError).toBeUndefined();
        expect(res.result.content[0].text).toBe('No users found matching "nobody"');
    });

    it("returns the whoami result when no query is given", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig(), binPath: okBin });
        const res = await jsonRpcRequest<ToolCallResult>(app, "tools/call", {
            name: "who",
            arguments: {},
        });
        expect(res.result.isError).toBe(false);
        expect(JSON.parse(res.result.content[0].text)).toEqual({ id: 1, userId: "alice", name: "Alice Smith" });
    });

    it("surfaces a non-zero CLI exit as an error with the CLI output", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig(), binPath: failBin });
        const res = await jsonRpcRequest<ToolCallResult>(app, "tools/call", {
            name: "who",
            arguments: { query: "alice" },
        });
        expect(res.result.isError).toBe(true);
        expect(res.result.content[0].text).toBe(CODE5_LINE + "\n");
    });
});

describe("MCP transport — ping", () => {
    it("responds to ping", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest(app, "ping");
        expect(res.result).toEqual({});
    });
});

describe("MCP transport — space access control", () => {
    it("rejects requests from disallowed primary space", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const keys = await loadSigningKeys(testJwksJson);
        const now = Math.floor(Date.now() / 1000);
        const token = await signToken(
            {
                bl_access_token: "token-for-unknown",
                bl_expires_at: now + 3600,
                space: "unknown.backlog.jp",
                iat: now,
                exp: now + 3600,
            },
            keys.signingKey,
            keys.signingKid,
        );
        const res = await jsonRpcRequest(app, "initialize", {
            protocolVersion: "2025-03-26",
            capabilities: {},
            clientInfo: { name: "test", version: "1.0" },
        }, token);
        expect(res.error).toBeDefined();
        expect(res.error.message).toContain("unknown.backlog.jp");
    });

    it("rejects tool calls targeting disallowed space", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const keys = await loadSigningKeys(testJwksJson);
        const now = Math.floor(Date.now() / 1000);
        const token = await signToken(
            {
                bl_access_token: await sealAt("mycompany.backlog.jp", "primary-token"),
                bl_expires_at: now + 3600,
                space: "mycompany.backlog.jp",
                spaces: [
                    { space: "mycompany.backlog.jp", bl_access_token: await sealAt("mycompany.backlog.jp", "primary-token"), bl_refresh_token: "r1", bl_expires_at: now + 3600 },
                    { space: "rogue.backlog.jp", bl_access_token: await sealAt("rogue.backlog.jp", "rogue-token"), bl_refresh_token: "r2", bl_expires_at: now + 3600 },
                ],
                iat: now,
                exp: now + 3600,
            },
            keys.signingKey,
            keys.signingKid,
        );
        const res = await jsonRpcRequest<ToolCallResult>(app, "tools/call", {
            name: "backlog_query",
            arguments: { args: "issue list -p ALL", space: "rogue.backlog.jp" },
        }, token);
        expect(res.result.isError).toBe(true);
        expect(res.result.content[0].text).toContain("rogue.backlog.jp");
        expect(res.result.content[0].text).toContain("許可されていません");
    });

    it("rejects mutation on read-only space", async () => {
        await initTestKeys();
        const config = makeConfig();
        config.spaces = [
            { pattern: "mycompany\\.backlog\\.jp", writable: false },
        ];
        const app = await createMcpApp({ config });
        const res = await jsonRpcRequest<ToolCallResult>(app, "tools/call", {
            name: "backlog_mutate",
            arguments: { args: "issue create -p PROJ -t test" },
        });
        expect(res.result.isError).toBe(true);
        expect(res.result.content[0].text).toContain("読み取り専用");
    });
});

/** POST /mcp with explicit control over headers and body (protocol-version tests). */
async function rawRequest<T = Record<string, unknown>>(
    app: Awaited<ReturnType<typeof createMcpApp>>,
    body: Record<string, unknown>,
    headers: Record<string, string> = {},
): Promise<{ status: number; body: JsonRpcTestResponse<T> }> {
    const accessToken = await makeAccessToken();
    const res = await app.request("/mcp", {
        method: "POST",
        headers: {
            "Content-Type": "application/json",
            Authorization: `Bearer ${accessToken}`,
            ...headers,
        },
        body: JSON.stringify({ jsonrpc: "2.0", id: 1, ...body }),
    });
    return { status: res.status, body: await readJson<JsonRpcTestResponse<T>>(res) };
}

const MODERN = "2026-07-28";

describe("MCP transport — protocol version negotiation", () => {
    it("echoes the legacy version requested by the client", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        for (const version of ["2025-03-26", "2025-06-18", "2025-11-25"]) {
            const res = await jsonRpcRequest<InitializeResult>(app, "initialize", {
                protocolVersion: version,
                capabilities: {},
                clientInfo: { name: "test", version: "1.0" },
            });
            expect(res.result.protocolVersion).toBe(version);
        }
    });

    it("falls back to the newest legacy version for an unknown initialize version", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest<InitializeResult>(app, "initialize", {
            protocolVersion: "1900-01-01",
            capabilities: {},
            clientInfo: { name: "test", version: "1.0" },
        });
        expect(res.result.protocolVersion).toBe("2025-11-25");
    });

    it("rejects an unsupported protocol version with UnsupportedProtocolVersionError", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { status, body } = await rawRequest(
            app,
            { method: "tools/list", params: {} },
            { "MCP-Protocol-Version": "1900-01-01", "Mcp-Method": "tools/list" },
        );
        expect(status).toBe(400);
        expect(body.error.code).toBe(-32022);
        expect(body.error.data.supported).toContain(MODERN);
        expect(body.error.data.requested).toBe("1900-01-01");
    });

    it("rejects a header/_meta protocol version mismatch with HeaderMismatch", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { status, body } = await rawRequest(
            app,
            {
                method: "tools/list",
                params: { _meta: { "io.modelcontextprotocol/protocolVersion": MODERN } },
            },
            { "MCP-Protocol-Version": "2025-11-25", "Mcp-Method": "tools/list" },
        );
        expect(status).toBe(400);
        expect(body.error.code).toBe(-32020);
    });

    it("rejects an Mcp-Method header that does not match the body", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { status, body } = await rawRequest(
            app,
            { method: "tools/list", params: {} },
            { "MCP-Protocol-Version": MODERN, "Mcp-Method": "prompts/list" },
        );
        expect(status).toBe(400);
        expect(body.error.code).toBe(-32020);
    });

    it("rejects an Mcp-Name header that does not match the body", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { status, body } = await rawRequest(
            app,
            { method: "prompts/get", params: { name: "unknown-prompt" } },
            { "MCP-Protocol-Version": MODERN, "Mcp-Method": "prompts/get", "Mcp-Name": "other" },
        );
        expect(status).toBe(400);
        expect(body.error.code).toBe(-32020);
    });

    it("accepts a base64-encoded Mcp-Name matching the body", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const encoded = `=?base64?${btoa("unknown-prompt")}?=`;
        const { status, body } = await rawRequest(
            app,
            { method: "prompts/get", params: { name: "unknown-prompt" } },
            { "MCP-Protocol-Version": MODERN, "Mcp-Method": "prompts/get", "Mcp-Name": encoded },
        );
        // Header validation passed, so the request reached dispatch (which then
        // rejects the unknown prompt name with -32602, not a header error).
        expect(status).toBe(200);
        expect(body.error.code).toBe(-32602);
    });

    it("returns 404 with -32601 for an unknown method on a modern request", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { status, body } = await rawRequest(
            app,
            { method: "resources/list", params: {} },
            { "MCP-Protocol-Version": MODERN, "Mcp-Method": "resources/list" },
        );
        expect(status).toBe(404);
        expect(body.error.code).toBe(-32601);
    });
});

describe("MCP transport — server/discover", () => {
    it("advertises supported versions, capabilities and identity", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { status, body } = await rawRequest<DiscoverResult>(
            app,
            {
                method: "server/discover",
                params: { _meta: { "io.modelcontextprotocol/protocolVersion": MODERN } },
            },
            { "MCP-Protocol-Version": MODERN, "Mcp-Method": "server/discover" },
        );
        expect(status).toBe(200);
        expect(body.result.resultType).toBe("complete");
        expect(body.result.supportedVersions).toContain(MODERN);
        expect(body.result.supportedVersions).toContain("2025-03-26");
        expect(body.result.capabilities.tools).toBeDefined();
        expect(body.result.instructions).toContain("Prefer local CLI");
        expect(body.result._meta["io.modelcontextprotocol/serverInfo"].name).toBe("backlog-mcp-server");
        expect(body.result.cacheScope).toBe("public");
        expect(body.result.ttlMs).toBeGreaterThan(0);
    });

    it("is reachable without a protocol version declaration", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { status, body } = await rawRequest<DiscoverResult>(app, { method: "server/discover" });
        expect(status).toBe(200);
        expect(body.result.supportedVersions).toContain(MODERN);
    });
});

describe("MCP transport — modern result envelope", () => {
    it("adds resultType, cache hints and serverInfo to modern list results", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { body } = await rawRequest<ModernListResult>(
            app,
            { method: "tools/list", params: {} },
            { "MCP-Protocol-Version": MODERN, "Mcp-Method": "tools/list" },
        );
        expect(body.result.resultType).toBe("complete");
        expect(body.result.ttlMs).toBeGreaterThan(0);
        expect(body.result.cacheScope).toBe("private");
        expect(body.result._meta["io.modelcontextprotocol/serverInfo"].name).toBe("backlog-mcp-server");
        expect(body.result.tools.length).toBeGreaterThan(0);
    });

    it("leaves legacy results untouched", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest(app, "tools/list");
        expect(res.result.resultType).toBeUndefined();
        expect(res.result.ttlMs).toBeUndefined();
        expect(res.result._meta).toBeUndefined();
    });
});

const SKILLS_EXTENSION = "io.modelcontextprotocol/skills";
const SKILL_URIS = [
    "skill://backlog-analysis/SKILL.md",
    "skill://backlog-content/SKILL.md",
    "skill://backlog-issues/SKILL.md",
];

interface SkillsListResult {
    resultType: string;
    ttlMs: number;
    cacheScope: string;
    skills: Array<{ uri: string; frontmatter: { name: string }; resources: Array<{ uri: string; digest: string; size: number }> }>;
}

interface SkillsGetResult {
    resultType: string;
    ttlMs: number;
    cacheScope: string;
    skill: { uri: string; resources: unknown[] };
}

interface ResourcesReadResult {
    contents: Array<{ uri: string; mimeType: string; text: string }>;
}

/** Modern request helper: declares the revision in both `_meta` and the mirrored header. */
function modernRequest<T>(
    app: Awaited<ReturnType<typeof createMcpApp>>,
    method: string,
    params: Record<string, unknown> = {},
    headers: Record<string, string> = {},
) {
    return rawRequest<T>(
        app,
        { method, params: { ...params, _meta: { "io.modelcontextprotocol/protocolVersion": MODERN } } },
        { "MCP-Protocol-Version": MODERN, "Mcp-Method": method, ...headers },
    );
}

function makeScriptApp() {
    return createMcpApp({ config: makeConfig(), runScript: async () => ({ result: "" }) });
}

describe("MCP transport — skills capability declaration", () => {
    it("declares the skills extension and resources only in modern server/discover", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { body } = await modernRequest<{ capabilities: unknown }>(app, "server/discover");
        expect(body.result.capabilities).toEqual({
            tools: { listChanged: false },
            prompts: { listChanged: false },
            resources: {},
            extensions: { [SKILLS_EXTENSION]: {} },
        });
    });

    it("keeps legacy initialize capabilities limited to tools and prompts", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const res = await jsonRpcRequest<{ capabilities: unknown }>(app, "initialize", {
            protocolVersion: "2025-11-25",
            capabilities: {},
            clientInfo: { name: "test", version: "1.0" },
        });
        expect(res.result.capabilities).toEqual({
            tools: { listChanged: false },
            prompts: { listChanged: false },
        });
    });
});

describe("MCP transport — skills for legacy clients", () => {
    it.each(["skills/list", "skills/get", "resources/read"])("answers legacy %s with -32601 over HTTP 200", async (method) => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { status, body } = await rawRequest(app, { method, params: { uri: SKILL_URIS[0] } });
        expect(status).toBe(200);
        expect(body.error.code).toBe(-32601);
    });
});

describe("MCP transport — skills/list", () => {
    it("lists the three skills with freshness hints when script tools are enabled", async () => {
        await initTestKeys();
        const app = await makeScriptApp();
        const { status, body } = await modernRequest<SkillsListResult>(app, "skills/list");
        expect(status).toBe(200);
        expect(body.result.resultType).toBe("complete");
        expect(body.result.ttlMs).toBe(300_000);
        expect(body.result.cacheScope).toBe("private");
        expect(body.result.skills.map((s) => s.uri)).toEqual(SKILL_URIS);
        for (const skill of body.result.skills) {
            expect(skill.uri.split("/")[2]).toBe(skill.frontmatter.name);
        }
    });

    it("hides backlog-analysis when script tools are disabled", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { body } = await modernRequest<SkillsListResult>(app, "skills/list");
        expect(body.result.skills.map((s) => s.uri)).toEqual(SKILL_URIS.slice(1));
    });

    it("never returns a pagination cursor", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { body } = await modernRequest<SkillsListResult & { nextCursor?: string }>(app, "skills/list", { cursor: "x" });
        expect(body.result.nextCursor).toBeUndefined();
        expect(body.result.skills.length).toBe(2);
    });

    it("reports a digest and size for each resource that match the bytes resources/read serves", async () => {
        await initTestKeys();
        const app = await makeScriptApp();
        const { body } = await modernRequest<SkillsListResult>(app, "skills/list");
        for (const skill of body.result.skills) {
            expect(skill.resources.map((r) => r.uri)).toContain(skill.uri);
            for (const resource of skill.resources) {
                const { body: read } = await modernRequest<ResourcesReadResult>(app, "resources/read", { uri: resource.uri });
                const bytes = Buffer.from(read.result.contents[0].text, "utf8");
                expect(resource.size).toBe(bytes.length);
                expect(resource.digest).toBe(`sha256:${createHash("sha256").update(bytes).digest("hex")}`);
            }
        }
    });
});

describe("MCP transport — skills/get", () => {
    it("returns the skill for a visible SKILL.md URI", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { status, body } = await modernRequest<SkillsGetResult>(
            app,
            "skills/get",
            { uri: SKILL_URIS[2] },
            { "Mcp-Name": SKILL_URIS[2] },
        );
        expect(status).toBe(200);
        expect(body.result.skill.uri).toBe(SKILL_URIS[2]);
        expect(body.result.skill.resources.length).toBeGreaterThan(0);
        expect(body.result.ttlMs).toBe(300_000);
        expect(body.result.cacheScope).toBe("private");
    });

    it("rejects an unknown skill URI with -32602", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { body } = await modernRequest(app, "skills/get", { uri: "skill://nope/SKILL.md" });
        expect(body.error.code).toBe(-32602);
    });

    it("rejects the URI of a hidden skill with -32602 when script tools are disabled", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { body } = await modernRequest(app, "skills/get", { uri: SKILL_URIS[0] });
        expect(body.error.code).toBe(-32602);
    });

    it("rejects a Mcp-Name header that does not match the requested URI with -32020", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { status, body } = await modernRequest(
            app,
            "skills/get",
            { uri: SKILL_URIS[2] },
            { "Mcp-Name": SKILL_URIS[1] },
        );
        expect(status).toBe(400);
        expect(body.error.code).toBe(-32020);
    });
});

describe("MCP transport — resources/read", () => {
    it("serves a file of a visible skill", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { body } = await modernRequest<ResourcesReadResult>(app, "resources/read", { uri: SKILL_URIS[2] });
        expect(body.result.contents).toHaveLength(1);
        expect(body.result.contents[0].uri).toBe(SKILL_URIS[2]);
        expect(body.result.contents[0].mimeType).toBe("text/markdown");
        expect(body.result.contents[0].text).toContain("name: backlog-issues");
    });

    it("rejects a non-skill URI with -32602", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { body } = await modernRequest(app, "resources/read", { uri: "https://example.com/SKILL.md" });
        expect(body.error.code).toBe(-32602);
    });

    it("rejects a hidden skill's file with -32602 when script tools are disabled", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig() });
        const { body } = await modernRequest(app, "resources/read", { uri: SKILL_URIS[0] });
        expect(body.error.code).toBe(-32602);
    });
});

describe("MCP transport — cli-ref failure fallback", () => {
    const LEAKED = "LEAKED-CLI-REF-OUTPUT";
    let failRefDir: string;
    let failRef: string;

    beforeAll(async () => {
        failRefDir = await mkdtemp(join(tmpdir(), "backlog-cliref-"));
        failRef = join(failRefDir, "failRef");

        // Fake CLI: prints a marker to stdout and exits non-zero, like a failing cli-ref.
        const src = [
            `#!${process.execPath}`,
            `process.stdout.write("${LEAKED}\\n");`,
            `process.exitCode = 3;`,
            ``,
        ].join("\n");

        await writeFile(failRef, src, { mode: 0o755 });
        await chmod(failRef, 0o755);
    });

    afterAll(async () => {
        await rm(failRefDir, { recursive: true, force: true });
    });

    it("backlog_help falls back to the static reference when cli-ref exits non-zero", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig(), binPath: failRef });
        const res = await jsonRpcRequest<ToolCallResult>(app, "tools/call", {
            name: "backlog_help",
            arguments: {},
        });
        expect(res.result.content[0].text).toContain("Backlog CLI Reference");
        expect(res.result.content[0].text).toContain("mycompany");
        expect(res.result.content[0].text).not.toContain(LEAKED);
        expect(res.result.isError).toBeUndefined();
    });

    it("prompts/get falls back to the static reference when cli-ref exits non-zero", async () => {
        await initTestKeys();
        const app = await createMcpApp({ config: makeConfig(), binPath: failRef });
        const res = await jsonRpcRequest<PromptsGetResult>(app, "prompts/get", {
            name: "backlog-cli-reference",
        });
        expect(res.result.messages[0].content.text).toContain("Backlog CLI Reference");
        expect(res.result.messages[0].content.text).not.toContain(LEAKED);
    });
});
