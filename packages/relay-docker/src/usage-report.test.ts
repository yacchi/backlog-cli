import { describe, it, expect } from "vitest";
import { assembleUsageReport, usageWindow } from "./usage-report.js";
import type { UsageQueryOutcome } from "./usage-report.js";
import type { UsageQueryName } from "./usage-queries.js";

const EMPTY: UsageQueryOutcome = { rows: [] };

function results(overrides: Partial<Record<UsageQueryName, UsageQueryOutcome>> = {}): Record<UsageQueryName, UsageQueryOutcome> {
    return {
        users: EMPTY,
        userTools: EMPTY,
        tools: EMPTY,
        daily: EMPTY,
        errorKinds: EMPTY,
        errorSamples: EMPTY,
        ...overrides,
    };
}

function report(overrides: Partial<Record<UsageQueryName, UsageQueryOutcome>> = {}, to = new Date("2026-12-05T03:00:00.000Z"), rangeDays: 7 | 30 = 7) {
    const { from } = usageWindow(rangeDays, to);
    return assembleUsageReport({ rangeDays, from, to, results: results(overrides) });
}

describe("usageWindow", () => {
    it("starts at 00:00 JST of the day rangeDays-1 days before today's JST date", () => {
        const { from, to } = usageWindow(7, new Date("2026-12-05T03:00:00Z"));
        expect(from.toISOString()).toBe("2026-11-28T15:00:00.000Z");
        expect(to.toISOString()).toBe("2026-12-05T03:00:00.000Z");
    });

    it("uses the JST date, not the UTC date, near midnight", () => {
        expect(usageWindow(7, new Date("2026-12-04T15:00:00Z")).from.toISOString()).toBe("2026-11-28T15:00:00.000Z");
        expect(usageWindow(7, new Date("2026-12-04T14:59:59.999Z")).from.toISOString()).toBe("2026-11-27T15:00:00.000Z");
    });

    it("covers exactly 30 JST dates for 30 days", () => {
        const now = new Date("2026-12-05T03:00:00Z");
        const r = report({}, now, 30);
        expect(usageWindow(30, now).from.toISOString()).toBe("2026-11-05T15:00:00.000Z");
        expect(r.daily.rows).toHaveLength(30);
    });
});

describe("assembleUsageReport", () => {
    const to = new Date("2026-12-05T03:00:00.000Z");

    it("keeps daily rows covering exactly 7 JST dates ending today", () => {
        const r = report({ daily: { rows: [{ jstDay: "20792", calls: "5", errors: "1", users: "2" }] } }, to);
        expect(r.daily.rows).toHaveLength(7);
        expect(r.daily.rows[0]?.date).toBe("2026-11-29");
        expect(r.daily.rows[6]).toEqual({ date: "2026-12-05", calls: 5, errors: 1, users: 2 });
        expect(r.daily.rows[5]).toEqual({ date: "2026-12-04", calls: 0, errors: 0, users: 0 });
    });

    it("places a daily row at 2026-12-04T15:00Z on JST date 2026-12-05", () => {
        const at = new Date("2026-12-04T15:00:00Z");
        const r = report({ daily: { rows: [{ jstDay: "20792", calls: "3", errors: "0", users: "1" }] } }, at);
        expect(r.daily.rows[6]).toEqual({ date: "2026-12-05", calls: 3, errors: 0, users: 1 });
    });

    it("ignores daily rows with absent, non-numeric, fractional or out-of-window jstDay", () => {
        const r = report({
            daily: {
                rows: [
                    { calls: "1" },
                    { jstDay: "x", calls: "1" },
                    { jstDay: "20792.5", calls: "1" },
                    { jstDay: "20785", calls: "1" },
                    { jstDay: "20793", calls: "1" },
                ],
            },
        }, to);
        expect(r.daily.rows).toHaveLength(7);
        expect(r.daily.rows.every(row => row.calls === 0)).toBe(true);
    });

    it("returns no daily rows (not zero-filled days) when the daily query failed", () => {
        const r = report({ daily: { error: "timeout" } }, to);
        expect(r.daily).toEqual({ rows: [], error: "timeout" });
        expect(r.partial).toBe(true);
    });

    it("omits error keys and sets partial=false when every query succeeded", () => {
        const r = report({}, to);
        expect(r.partial).toBe(false);
        expect("error" in r.users).toBe(false);
        expect("error" in r.tools).toBe(false);
        expect("error" in r.daily).toBe(false);
        expect("error" in r.errorKinds).toBe(false);
    });

    it("maps user rows, nulls the '-' user, and sorts topTools by calls desc with max 3", () => {
        const r = report({
            users: {
                rows: [
                    { user: "a@x.jp", calls: "10", errors: "2", activeDays: "3", firstSeenMs: "1796086800000", lastSeenMs: "1796436000000" },
                    { user: "-", calls: "4", errors: "0", activeDays: "1" },
                ],
            },
            userTools: {
                rows: [
                    { user: "a@x.jp", tool: "wiki", calls: "2" },
                    { user: "a@x.jp", tool: "issue_list", calls: "5" },
                    { user: "-", tool: "script", calls: "9" },
                    { user: "a@x.jp", tool: "script", calls: "3" },
                    { user: "a@x.jp", tool: "issue_view", calls: "1" },
                ],
            },
        }, to);
        expect(r.users.rows[0]).toEqual({
            userEmail: "a@x.jp",
            calls: 10,
            errors: 2,
            errorRate: 0.2,
            activeDays: 3,
            firstSeen: "2026-12-01T01:00:00.000Z",
            lastSeen: "2026-12-05T02:00:00.000Z",
            topTools: [
                { tool: "issue_list", calls: 5 },
                { tool: "script", calls: 3 },
                { tool: "wiki", calls: 2 },
            ],
        });
        expect(r.users.rows[1]).toEqual({
            userEmail: null,
            calls: 4,
            errors: 0,
            errorRate: 0,
            activeDays: 1,
            firstSeen: "",
            lastSeen: "",
            topTools: [{ tool: "script", calls: 9 }],
        });
        expect(r.totals.users).toBe(1);
    });

    it("keeps user rows with topTools [] and marks users unavailable when userTools failed", () => {
        const r = report({
            users: { rows: [{ user: "a@x.jp", calls: "3", errors: "0", activeDays: "1" }] },
            userTools: { error: "timeout" },
        }, to);
        expect(r.users.rows).toHaveLength(1);
        expect(r.users.rows[0]?.topTools).toEqual([]);
        expect(r.users.error).toBe("timeout");
        expect(r.totals.users).toBeNull();
        expect(r.partial).toBe(true);
    });

    it("reports the first failed query in section order", () => {
        const r = report({
            users: { error: "query_failed" },
            userTools: { error: "timeout" },
        }, to);
        expect(r.users).toEqual({ rows: [], error: "query_failed" });
    });

    it("never produces NaN error rates when calls is 0 or absent", () => {
        const r = report({
            users: { rows: [{ user: "a@x.jp", calls: "0", errors: "0" }] },
            tools: { rows: [{ tool: "issue_list", calls: "0", errors: "0", users: "0" }, { tool: "script" }] },
        }, to);
        expect(r.users.rows[0]?.errorRate).toBe(0);
        expect(r.tools.rows.map(row => row.errorRate)).toEqual([0, 0]);
    });

    it("turns non-numeric counts into 0", () => {
        const r = report({
            tools: { rows: [{ tool: "issue_list", calls: "n/a", errors: "abc", users: "x", p50: "y", p95: "z" }] },
        }, to);
        expect(r.tools.rows[0]).toEqual({
            tool: "issue_list",
            calls: 0,
            errors: 0,
            errorRate: 0,
            users: 0,
            p50Ms: null,
            p95Ms: null,
        });
    });

    it("maps tool rows, rounds percentiles and derives totals from tools", () => {
        const r = report({
            tools: {
                rows: [
                    { tool: "issue_list", calls: "8", errors: "1", users: "2", p50: "120.4", p95: "980.6" },
                    { tool: "script", calls: "6", errors: "1", users: "1" },
                ],
            },
        }, to);
        expect(r.tools.rows[0]).toMatchObject({ p50Ms: 120, p95Ms: 981, errorRate: 0.125 });
        expect(r.tools.rows[1]).toMatchObject({ p50Ms: null, p95Ms: null });
        expect(r.totals).toEqual({ calls: 14, errors: 2, users: 0 });
    });

    it("sets totals.calls and totals.errors to null when tools failed", () => {
        const r = report({ tools: { error: "query_failed" } }, to);
        expect(r.totals.calls).toBeNull();
        expect(r.totals.errors).toBeNull();
        expect(typeof r.totals.users).toBe("number");
        expect(r.tools).toEqual({ rows: [], error: "query_failed" });
    });

    it("gives empty samples but keeps kind rows when errorSamples failed", () => {
        const r = report({
            errorKinds: { rows: [{ kind: "rate_limited", occurrences: "3", users: "1", lastSeenMs: "1796436000000" }] },
            errorSamples: { error: "query_failed" },
        }, to);
        expect(r.errorKinds.rows[0]).toMatchObject({ kind: "rate_limited", count: 3, samples: [] });
        expect(r.errorKinds.error).toBe("query_failed");
    });

    it("returns no errorKinds rows when errorKinds timed out", () => {
        const r = report({ errorKinds: { error: "timeout" } }, to);
        expect(r.errorKinds).toEqual({ rows: [], error: "timeout" });
    });

    it("takes the first 3 samples of the same kind, with '-' and sentinel handling and 300-char cut", () => {
        const long = "e".repeat(400);
        const r = report({
            errorKinds: { rows: [{ kind: "rate_limited", occurrences: "5", users: "2", lastSeenMs: "1796436000000" }] },
            errorSamples: {
                rows: [
                    { tsMs: "1796436000000", tool: "issue_list", kind: "rate_limited", user: "a@x.jp", message: "m1", sample: "{}" },
                    { tsMs: "1796435000000", tool: "issue_list", kind: "other", user: "a@x.jp", message: "other" },
                    { tsMs: "1796434000000", tool: "script", kind: "rate_limited", user: "-", message: long, sample: "-" },
                    { tsMs: "1796433000000", tool: "wiki", kind: "rate_limited", user: "b@x.jp", message: "m3" },
                    { tsMs: "1796432000000", tool: "wiki", kind: "rate_limited", user: "c@x.jp", message: "m4" },
                ],
            },
        }, to);
        const samples = r.errorKinds.rows[0]?.samples ?? [];
        expect(samples).toHaveLength(3);
        expect(samples.map(s => s.message)).toEqual(["m1", long.slice(0, 300), "m3"]);
        expect(samples[0]).toEqual({
            timestamp: "2026-12-05T02:00:00.000Z",
            tool: "issue_list",
            userEmail: "a@x.jp",
            message: "m1",
            input: "{}",
        });
        expect(samples[1]).toMatchObject({ userEmail: null, input: "" });
        expect(samples[1]?.message).toHaveLength(300);
    });

    it("gives empty timestamps for absent, non-numeric or out-of-range ms values without throwing", () => {
        const r = report({
            users: {
                rows: [
                    { user: "a@x.jp", calls: "1", errors: "0", firstSeenMs: "abc", lastSeenMs: "1e30" },
                    { user: "b@x.jp", calls: "1", errors: "0" },
                ],
            },
            errorKinds: { rows: [{ kind: "k", occurrences: "1", users: "1", lastSeenMs: "1e30" }] },
            errorSamples: { rows: [{ tsMs: "1e30", tool: "t", kind: "k", user: "a@x.jp", message: "m" }] },
        }, to);
        expect(r.users.rows[0]).toMatchObject({ firstSeen: "", lastSeen: "" });
        expect(r.users.rows[1]).toMatchObject({ firstSeen: "", lastSeen: "" });
        expect(r.errorKinds.rows[0]?.lastSeen).toBe("");
        expect(r.errorKinds.rows[0]?.samples[0]?.timestamp).toBe("");
    });
});
