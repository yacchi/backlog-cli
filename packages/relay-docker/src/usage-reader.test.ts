import { describe, it, expect, vi } from "vitest";
import type { UsageRangeDays } from "@yacchi/backlog-relay-core";
import { CloudWatchLogsUsageReader } from "./usage-reader.js";
import type { InsightsClient, InsightsRow } from "./insights.js";
import { USAGE_QUERIES, USAGE_QUERY_NAMES, type UsageQueryName } from "./usage-queries.js";
import { assembleUsageReport, usageWindow, type UsageQueryOutcome } from "./usage-report.js";

const NOW = new Date("2026-01-15T03:00:00.000Z");
const LOG_GROUP = "/aws/lambda/relay";
const RANGE_DAYS: UsageRangeDays = 7;

const ROWS: Record<UsageQueryName, InsightsRow[]> = {
    users: [
        {
            user: "a@example.com",
            calls: "10",
            errors: "1",
            activeDays: "2",
            firstSeenMs: "1767900000000",
            lastSeenMs: "1768400000000",
        },
    ],
    userTools: [{ user: "a@example.com", tool: "issue_list", calls: "6" }],
    tools: [{ tool: "issue_list", calls: "10", errors: "1", users: "1", p50: "120.4", p95: "480.6" }],
    daily: [{ jstDay: "20462", calls: "10", errors: "1", users: "1" }],
    errorKinds: [{ kind: "not_found", occurrences: "1", users: "1", lastSeenMs: "1768400000000" }],
    errorSamples: [
        {
            tsMs: "1768400000000",
            tool: "issue_view",
            kind: "not_found",
            user: "a@example.com",
            message: "issue not found",
            sample: "{}",
        },
    ],
};

type Behavior = "ok" | "fail" | "hang";

/** Fake client keyed by query text: each USAGE_QUERIES entry maps back to its name. */
function makeClient(behavior: Partial<Record<UsageQueryName, Behavior>> = {}) {
    const nameByQuery = new Map<string, UsageQueryName>(
        USAGE_QUERY_NAMES.map((name) => [USAGE_QUERIES[name].queryString, name]),
    );
    const startQuery = vi.fn<InsightsClient["startQuery"]>(async (input) => {
        const name = nameByQuery.get(input.queryString);
        if (name === undefined) {
            throw new Error("unknown query");
        }
        const mode = behavior[name] ?? "ok";
        if (mode === "fail") {
            throw new Error("AccessDeniedException: secret-detail");
        }
        if (mode === "hang") {
            return new Promise<string>(() => {});
        }
        return `q-${name}`;
    });
    const getQueryResults = vi.fn<InsightsClient["getQueryResults"]>(async (queryId) => {
        const name = queryId.slice(2) as UsageQueryName;
        return { status: "Complete", rows: ROWS[name] };
    });
    const stopQuery = vi.fn<InsightsClient["stopQuery"]>(async () => {});
    const client: InsightsClient = { startQuery, getQueryResults, stopQuery };
    return { client, startQuery };
}

function makeLogger() {
    return { warn: vi.fn<(obj: Record<string, unknown>) => void>() };
}

describe("CloudWatchLogsUsageReader.getUsage", () => {
    it("runs all six queries with the report window and assembles the rows", async () => {
        const { client, startQuery } = makeClient();
        const logger = makeLogger();
        const reader = new CloudWatchLogsUsageReader(LOG_GROUP, {
            client,
            timeoutMs: 2000,
            pollIntervalMs: 5,
            now: () => NOW,
            logger,
        });

        const report = await reader.getUsage({ rangeDays: RANGE_DAYS });

        const { from, to } = usageWindow(RANGE_DAYS, NOW);
        const results = {} as Record<UsageQueryName, UsageQueryOutcome>;
        for (const name of USAGE_QUERY_NAMES) {
            results[name] = { rows: ROWS[name] };
        }
        expect(report).toEqual(assembleUsageReport({ rangeDays: RANGE_DAYS, from, to, results }));
        expect(report.from).toBe("2026-01-08T15:00:00.000Z");
        expect(report.to).toBe("2026-01-15T03:00:00.000Z");
        expect(report.partial).toBe(false);
        expect(report.users.error).toBeUndefined();
        expect(report.tools.error).toBeUndefined();
        expect(report.daily.error).toBeUndefined();
        expect(report.errorKinds.error).toBeUndefined();

        expect(startQuery).toHaveBeenCalledTimes(USAGE_QUERY_NAMES.length);
        for (const name of USAGE_QUERY_NAMES) {
            expect(startQuery).toHaveBeenCalledWith(
                expect.objectContaining({
                    logGroupName: LOG_GROUP,
                    startTime: 1767884400,
                    endTime: 1768446000,
                    queryString: USAGE_QUERIES[name].queryString,
                }),
            );
        }
        // dedup を含むクエリに StartQuery の limit を渡すと MalformedQueryException になる
        for (const [input] of startQuery.mock.calls) {
            expect(input.limit).toBeUndefined();
        }
        expect(logger.warn).not.toHaveBeenCalled();
    }, 5000);

    it("reports a failed query as a section error without rejecting or leaking its message", async () => {
        const { client } = makeClient({ tools: "fail" });
        const logger = makeLogger();
        const reader = new CloudWatchLogsUsageReader(LOG_GROUP, {
            client,
            timeoutMs: 2000,
            pollIntervalMs: 5,
            now: () => NOW,
            logger,
        });

        const report = await reader.getUsage({ rangeDays: RANGE_DAYS });

        expect(report.tools.error).toBe("query_failed");
        expect(report.tools.rows).toEqual([]);
        expect(report.totals.calls).toBeNull();
        expect(report.totals.errors).toBeNull();
        expect(report.partial).toBe(true);
        expect(report.users.error).toBeUndefined();
        expect(report.daily.error).toBeUndefined();
        expect(report.errorKinds.error).toBeUndefined();
        expect(report.totals.users).toBe(1);

        expect(logger.warn).toHaveBeenCalledTimes(1);
        expect(logger.warn).toHaveBeenCalledWith({
            component: "usage_reader",
            query: "tools",
            error_type: "query_failed",
            error: "AccessDeniedException: secret-detail",
        });
        expect(JSON.stringify(report)).not.toContain("secret-detail");
    }, 5000);

    it("reports a hanging query as a timeout section error", async () => {
        const { client } = makeClient({ daily: "hang" });
        const logger = makeLogger();
        const reader = new CloudWatchLogsUsageReader(LOG_GROUP, {
            client,
            timeoutMs: 100,
            pollIntervalMs: 5,
            now: () => NOW,
            logger,
        });

        const report = await reader.getUsage({ rangeDays: RANGE_DAYS });

        expect(report.daily.error).toBe("timeout");
        expect(report.daily.rows).toEqual([]);
        expect(report.users.error).toBeUndefined();
        expect(report.tools.error).toBeUndefined();
        expect(report.errorKinds.error).toBeUndefined();
        expect(report.partial).toBe(true);

        expect(logger.warn).toHaveBeenCalledTimes(1);
        expect(logger.warn).toHaveBeenCalledWith({
            component: "usage_reader",
            query: "daily",
            error_type: "timeout",
            error: "Insights query timed out",
        });
    }, 5000);

    it("shares one deadline across all queries when every query hangs", async () => {
        const { client } = makeClient(
            Object.fromEntries(USAGE_QUERY_NAMES.map((name) => [name, "hang"])) as Record<UsageQueryName, Behavior>,
        );
        const logger = makeLogger();
        const reader = new CloudWatchLogsUsageReader(LOG_GROUP, {
            client,
            timeoutMs: 200,
            pollIntervalMs: 5,
            now: () => NOW,
            logger,
        });

        const started = Date.now();
        const report = await reader.getUsage({ rangeDays: RANGE_DAYS });
        const elapsed = Date.now() - started;

        expect(elapsed).toBeLessThan(1000);
        expect(report.users.error).toBe("timeout");
        expect(report.tools.error).toBe("timeout");
        expect(report.daily.error).toBe("timeout");
        expect(report.errorKinds.error).toBe("timeout");
        expect(report.totals).toEqual({ calls: null, errors: null, users: null });
        expect(report.partial).toBe(true);

        expect(logger.warn).toHaveBeenCalledTimes(USAGE_QUERY_NAMES.length);
        for (const call of logger.warn.mock.calls) {
            expect(call[0]).toMatchObject({ component: "usage_reader", error_type: "timeout" });
        }
    }, 5000);
});
