import { describe, it, expect, vi } from "vitest";
import { CloudWatchLogsAuditReader, buildAuditQueryString } from "./audit-reader.js";
import type { InsightsClient, InsightsRow } from "./insights.js";
import type { AuditLogQuery } from "@yacchi/backlog-relay-core";

function makeClient(rows: InsightsRow[] = []) {
    const startQuery = vi.fn<InsightsClient["startQuery"]>(async () => "q1");
    const getQueryResults = vi.fn<InsightsClient["getQueryResults"]>(async () => ({ status: "Complete", rows }));
    const stopQuery = vi.fn<InsightsClient["stopQuery"]>(async () => {});
    const client: InsightsClient = { startQuery, getQueryResults, stopQuery };
    return { client, startQuery };
}

const range = {
    startTime: new Date("2026-01-01T00:00:00Z"),
    endTime: new Date("2026-01-02T00:00:00Z"),
};

describe("CloudWatchLogsAuditReader.query injection guard", () => {
    const invalidFilters: [string, Partial<AuditLogQuery>][] = [
        ['action with quote and boolean', { action: 'x" or 1=1' }],
        ['userEmail with pipe and field', { userEmail: 'a@b.c" | fields @message' }],
        // Deliberately out of range: the reader must reject it at runtime.
        ['result outside success|error', { result: "all" as unknown as AuditLogQuery["result"] }],
    ];

    it.each(invalidFilters)("rejects %s before starting a query", async (_label, filter) => {
        const { client, startQuery } = makeClient();
        const reader = new CloudWatchLogsAuditReader("/aws/lambda/relay", client);

        await expect(reader.query({ ...range, ...filter })).rejects.toThrow();
        expect(startQuery).not.toHaveBeenCalled();
    });
});

describe("buildAuditQueryString", () => {
    it("quotes all filters and keeps the fixed field, sort and limit parts", () => {
        const query = buildAuditQueryString({
            ...range,
            action: "admin_audit_query",
            userEmail: "a@example.com",
            result: "error",
            limit: 5,
        });

        expect(query).toContain(
            'filter component = "audit" and action = "admin_audit_query" and userEmail = "a@example.com" and result = "error"',
        );
        expect(query).toContain("tool, category, error_kind");
        expect(query.endsWith("| sort @timestamp desc | limit 5")).toBe(true);
    });

    it("defaults the limit to 100", () => {
        expect(buildAuditQueryString(range).endsWith("| sort @timestamp desc | limit 100")).toBe(true);
    });
});

describe("CloudWatchLogsAuditReader.query row mapping", () => {
    it("maps tool, category, error_kind and a fractional durationMs", async () => {
        const { client } = makeClient([
            {
                "@timestamp": "2026-01-01 00:00:00.000",
                action: "mcp_tool_call",
                error: "boom",
                tool: "issue_list",
                category: "mcp",
                error_kind: "auth",
                durationMs: "12.5",
            },
        ]);
        const reader = new CloudWatchLogsAuditReader("/aws/lambda/relay", client);

        const [entry] = await reader.query(range);
        expect(entry).toMatchObject({
            result: "error",
            tool: "issue_list",
            category: "mcp",
            errorKind: "auth",
            durationMs: 12.5,
            error: "boom",
        });
    });

    it("falls back to duration_ms when durationMs is absent", async () => {
        const { client } = makeClient([{ "@timestamp": "t", action: "a", duration_ms: "7" }]);
        const reader = new CloudWatchLogsAuditReader("/aws/lambda/relay", client);

        const [entry] = await reader.query(range);
        expect(entry.durationMs).toBe(7);
    });

    it("yields undefined durationMs for an unparsable or missing duration", async () => {
        const { client } = makeClient([
            { "@timestamp": "t", action: "a", durationMs: "abc" },
            { "@timestamp": "t", action: "b" },
        ]);
        const reader = new CloudWatchLogsAuditReader("/aws/lambda/relay", client);

        const [unparsable, missing] = await reader.query(range);
        expect(unparsable.durationMs).toBeUndefined();
        expect(missing.durationMs).toBeUndefined();
    });

    it("passes the built query string and default limit 100 to startQuery", async () => {
        const { client, startQuery } = makeClient();
        const reader = new CloudWatchLogsAuditReader("/aws/lambda/relay", client);

        await reader.query(range);
        expect(startQuery).toHaveBeenCalledWith(
            expect.objectContaining({
                logGroupName: "/aws/lambda/relay",
                queryString: buildAuditQueryString(range),
                limit: 100,
            }),
        );
    });
});
