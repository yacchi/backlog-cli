import { describe, it, expect, vi } from "vitest";
import { createPortalAdminHandlers } from "./portal-admin.js";
import { createRelayApp } from "../index.js";
import type { AuditEvent, AuditLogger, RelayConfig } from "../config/types.js";
import type { AuditLogReader, UsageReader, UsageReport } from "../admin/types.js";
import { createPortalSessionToken } from "../utils/portal-session.js";
import { base64UrlEncode, deriveEd25519PublicKey } from "../utils/crypto.js";

async function makeTestJWKS(): Promise<string> {
    const seed = crypto.getRandomValues(new Uint8Array(32));
    const pubBytes = await deriveEd25519PublicKey(seed);
    const jwks = {
        keys: [
            {
                kty: "OKP",
                crv: "Ed25519",
                kid: "test-kid-1",
                d: base64UrlEncode(seed),
                x: base64UrlEncode(pubBytes),
            },
        ],
    };
    return JSON.stringify(jwks);
}

const SPACE = "space.backlog.jp";
const USAGE_PATH = "/api/v1/portal/acme/admin/usage";
const AUDIT_PATH = "/api/v1/portal/acme/admin/audit";

const REPORT: UsageReport = {
    rangeDays: 30,
    from: "2026-11-05T00:00:00.000Z",
    to: "2026-12-05T00:00:00.000Z",
    totals: { calls: 0, errors: 0, users: 0 },
    users: { rows: [] },
    tools: { rows: [] },
    daily: { rows: [] },
    errorKinds: { rows: [] },
    partial: false,
};

function setup(jwks: string, readers: { auditLogReader?: AuditLogReader; usageReader?: UsageReader } = {}) {
    const events: AuditEvent[] = [];
    const logger: AuditLogger = {
        log: (e) => {
            events.push(e);
        },
    };
    const app = createPortalAdminHandlers(
        { jwks } as RelayConfig,
        logger,
        readers.auditLogReader,
        undefined,
        readers.usageReader,
    );
    return { app, events };
}

async function sessionCookie(jwks: string, roleType: number, tenant = "acme", authTime?: number): Promise<string> {
    const token = await createPortalSessionToken(
        { userId: "u1", name: "Admin", email: "admin@example.com", roleType },
        tenant,
        SPACE,
        jwks,
        authTime,
    );
    return `portal_session=${token}`;
}

describe("GET /api/v1/portal/:name/admin/usage", () => {
    it("rejects unauthenticated requests before validating range", async () => {
        const jwks = await makeTestJWKS();
        const usageReader = { getUsage: vi.fn(async () => REPORT) };
        const { app, events } = setup(jwks, { usageReader });

        const res = await app.request(`${USAGE_PATH}?range=90`);

        expect(res.status).toBe(401);
        expect(await res.json()).toEqual({ error: "authentication_required" });
        expect(usageReader.getUsage).not.toHaveBeenCalled();
        expect(events).toHaveLength(0);
    });

    it("rejects non-admin, other-tenant and stale sessions without calling the reader", async () => {
        const jwks = await makeTestJWKS();
        const usageReader = { getUsage: vi.fn(async () => REPORT) };
        const { app } = setup(jwks, { usageReader });
        const now = Math.floor(Date.now() / 1000);

        const nonAdmin = await app.request(USAGE_PATH, {
            headers: { Cookie: await sessionCookie(jwks, 2) },
        });
        expect(nonAdmin.status).toBe(403);
        expect(await nonAdmin.json()).toEqual({ error: "admin_required" });

        const otherTenant = await app.request(USAGE_PATH, {
            headers: { Cookie: await sessionCookie(jwks, 1, "other") },
        });
        expect(otherTenant.status).toBe(403);
        expect(await otherTenant.json()).toEqual({ error: "forbidden" });

        const stale = await app.request(USAGE_PATH, {
            headers: { Cookie: await sessionCookie(jwks, 1, "acme", now - 3600) },
        });
        expect(stale.status).toBe(401);
        expect(await stale.json()).toEqual({ error: "reauth_required" });

        expect(usageReader.getUsage).not.toHaveBeenCalled();
    });

    it("defaults to 7 days when range is absent or empty", async () => {
        const jwks = await makeTestJWKS();
        const usageReader = { getUsage: vi.fn(async () => REPORT) };
        const { app } = setup(jwks, { usageReader });
        const cookie = await sessionCookie(jwks, 1);

        const noRange = await app.request(USAGE_PATH, { headers: { Cookie: cookie } });
        expect(noRange.status).toBe(200);
        const emptyRange = await app.request(`${USAGE_PATH}?range=`, { headers: { Cookie: cookie } });
        expect(emptyRange.status).toBe(200);

        expect(usageReader.getUsage).toHaveBeenNthCalledWith(1, { rangeDays: 7 });
        expect(usageReader.getUsage).toHaveBeenNthCalledWith(2, { rangeDays: 7 });
    });

    it("returns the report for range=30 and logs a success event", async () => {
        const jwks = await makeTestJWKS();
        const partial: UsageReport = {
            ...REPORT,
            partial: true,
            tools: { rows: [], error: "timeout" },
        };
        const usageReader = { getUsage: vi.fn(async () => partial) };
        const { app, events } = setup(jwks, { usageReader });

        const res = await app.request(`${USAGE_PATH}?range=30`, {
            headers: { Cookie: await sessionCookie(jwks, 1) },
        });

        expect(res.status).toBe(200);
        expect(await res.json()).toEqual(partial);
        expect(usageReader.getUsage).toHaveBeenCalledWith({ rangeDays: 30 });
        expect(events).toHaveLength(1);
        expect(events[0]).toMatchObject({
            action: "admin_usage_query",
            result: "success",
            domain: "acme",
            userId: "u1",
            userName: "Admin",
            userEmail: "admin@example.com",
        });
    });

    it.each(["07", "7.0", " 7", "90", "1"])("rejects range=%j with invalid_range", async (range) => {
        const jwks = await makeTestJWKS();
        const usageReader = { getUsage: vi.fn(async () => REPORT) };
        const { app, events } = setup(jwks, { usageReader });

        const res = await app.request(`${USAGE_PATH}?range=${encodeURIComponent(range)}`, {
            headers: { Cookie: await sessionCookie(jwks, 1) },
        });

        expect(res.status).toBe(400);
        expect(await res.json()).toEqual({ error: "invalid_range" });
        expect(usageReader.getUsage).not.toHaveBeenCalled();
        expect(events).toHaveLength(0);
    });

    it("returns query_failed and an error event when the reader rejects", async () => {
        const jwks = await makeTestJWKS();
        const usageReader = {
            getUsage: vi.fn(async () => {
                throw new Error("boom");
            }),
        };
        const { app, events } = setup(jwks, { usageReader });

        const res = await app.request(USAGE_PATH, {
            headers: { Cookie: await sessionCookie(jwks, 1) },
        });

        expect(res.status).toBe(500);
        expect(await res.json()).toEqual({ error: "query_failed" });
        expect(events).toHaveLength(1);
        expect(events[0]).toMatchObject({ action: "admin_usage_query", result: "error", error: "boom" });
    });

    it("is not routed when no usage reader is given", async () => {
        const jwks = await makeTestJWKS();
        const { app } = setup(jwks);

        const res = await app.request(USAGE_PATH, {
            headers: { Cookie: await sessionCookie(jwks, 1) },
        });

        expect(res.status).toBe(404);
    });

    it("is mounted by createRelayApp when usageReader is the only admin option", async () => {
        const jwks = await makeTestJWKS();
        const usageReader = { getUsage: vi.fn(async () => REPORT) };
        const logger: AuditLogger = { log: () => {} };
        const app = createRelayApp({
            config: { jwks, server: { port: 8787 } } as unknown as RelayConfig,
            auditLogger: logger,
            usageReader,
        });

        const unauthenticated = await app.request(USAGE_PATH);
        expect(unauthenticated.status).toBe(401);

        const authenticated = await app.request(USAGE_PATH, {
            headers: { Cookie: await sessionCookie(jwks, 1) },
        });
        expect(authenticated.status).toBe(200);
    });
});

describe("GET /api/v1/portal/:name/admin/audit filter validation", () => {
    const auditReader = (): AuditLogReader => ({ query: vi.fn(async () => []) });

    it("passes valid filters through to the reader", async () => {
        const jwks = await makeTestJWKS();
        const reader = auditReader();
        const { app } = setup(jwks, { auditLogReader: reader });

        const res = await app.request(
            `${AUDIT_PATH}?action=admin_audit_query&user_email=a.b%2Bc%40example.com&result=error`,
            { headers: { Cookie: await sessionCookie(jwks, 1) } },
        );

        expect(res.status).toBe(200);
        expect(reader.query).toHaveBeenCalledWith(
            expect.objectContaining({
                action: "admin_audit_query",
                userEmail: "a.b+c@example.com",
                result: "error",
            }),
        );
    });

    it("treats empty filter values as absent", async () => {
        const jwks = await makeTestJWKS();
        const reader = auditReader();
        const { app } = setup(jwks, { auditLogReader: reader });

        const res = await app.request(`${AUDIT_PATH}?action=&user_email=&result=`, {
            headers: { Cookie: await sessionCookie(jwks, 1) },
        });

        expect(res.status).toBe(200);
        expect(reader.query).toHaveBeenCalledWith(
            expect.objectContaining({ action: undefined, userEmail: undefined, result: undefined }),
        );
    });

    it.each([
        ["action=Admin"],
        ["action=x%22%20%7C%20filter%201"],
        ["user_email=a%40b.com%22%20or%201"],
        ["user_email=" + "a".repeat(249) + "%40b.com"],
        ["result=maybe"],
    ])("rejects %s with invalid_filter without calling the reader", async (query) => {
        const jwks = await makeTestJWKS();
        const reader = auditReader();
        const { app, events } = setup(jwks, { auditLogReader: reader });

        const res = await app.request(`${AUDIT_PATH}?${query}`, {
            headers: { Cookie: await sessionCookie(jwks, 1) },
        });

        expect(res.status).toBe(400);
        expect(await res.json()).toEqual({ error: "invalid_filter" });
        expect(reader.query).not.toHaveBeenCalled();
        expect(events).toHaveLength(0);
    });
});
