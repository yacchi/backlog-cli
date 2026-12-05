import type { UsageRangeDays, UsageReport, UsageSectionError } from "@yacchi/backlog-relay-core";
import type { InsightsRow } from "./insights.js";
import type { UsageQueryName } from "./usage-queries.js";

export type UsageQueryOutcome = { rows: InsightsRow[] } | { error: UsageSectionError };

const DAY_MS = 86_400_000;
const JST_OFFSET_MS = 32_400_000;
const TOP_TOOLS_LIMIT = 3;
const SAMPLES_LIMIT = 3;
const TEXT_LIMIT = 300;

function dayIndex(t: Date): number {
    return Math.floor((t.getTime() + JST_OFFSET_MS) / DAY_MS);
}

function dayLabel(day: number): string {
    return new Date(day * DAY_MS).toISOString().slice(0, 10);
}

/** from = 00:00 JST of the day (rangeDays - 1) days before now's JST date; to = now. */
export function usageWindow(rangeDays: UsageRangeDays, now: Date): { from: Date; to: Date } {
    const nowIdx = dayIndex(now);
    return {
        from: new Date((nowIdx - (rangeDays - 1)) * DAY_MS - JST_OFFSET_MS),
        to: now,
    };
}

function count(v?: string): number {
    const n = Number(v);
    return Number.isFinite(n) ? n : 0;
}

function pct(v?: string): number | null {
    const n = Number(v);
    return Number.isFinite(n) ? Math.round(n) : null;
}

function iso(v?: string): string {
    if (v === undefined) {
        return "";
    }
    const date = new Date(Number(v));
    return Number.isNaN(date.getTime()) ? "" : date.toISOString();
}

function email(v?: string): string | null {
    return v === undefined || v === "-" ? null : v;
}

function cut(v: string, limit: number): string {
    return Array.from(v).slice(0, limit).join("");
}

function sampleInput(v?: string): string {
    return v === undefined || v === "-" ? "" : cut(v, TEXT_LIMIT);
}

function rate(errors: number, calls: number): number {
    return calls === 0 ? 0 : errors / calls;
}

function rowsOf(outcome: UsageQueryOutcome): InsightsRow[] {
    return "error" in outcome ? [] : outcome.rows;
}

function firstError(...outcomes: UsageQueryOutcome[]): UsageSectionError | undefined {
    for (const outcome of outcomes) {
        if ("error" in outcome) {
            return outcome.error;
        }
    }
    return undefined;
}

function section<T>(rows: T[], error: UsageSectionError | undefined): { rows: T[]; error?: UsageSectionError } {
    return error === undefined ? { rows } : { rows, error };
}

function topTools(
    userToolRows: InsightsRow[],
    user: string | undefined,
): { tool: string; calls: number }[] {
    return userToolRows
        .filter(row => row["user"] === user)
        .map(row => ({ tool: row["tool"] ?? "", calls: count(row["calls"]) }))
        .sort((a, b) => b.calls - a.calls)
        .slice(0, TOP_TOOLS_LIMIT);
}

/** Pure; never throws, whatever the row values. */
export function assembleUsageReport(input: {
    rangeDays: UsageRangeDays;
    from: Date;
    to: Date;
    results: Record<UsageQueryName, UsageQueryOutcome>;
}): UsageReport {
    const { results } = input;

    const userToolRows = rowsOf(results.userTools);
    const usersError = firstError(results.users, results.userTools);
    const users = rowsOf(results.users).map(row => {
        const calls = count(row["calls"]);
        const errors = count(row["errors"]);
        return {
            userEmail: email(row["user"]),
            calls,
            errors,
            errorRate: rate(errors, calls),
            activeDays: count(row["activeDays"]),
            firstSeen: iso(row["firstSeenMs"]),
            lastSeen: iso(row["lastSeenMs"]),
            topTools: topTools(userToolRows, row["user"]),
        };
    });

    const toolsError = firstError(results.tools);
    const tools = rowsOf(results.tools).map(row => {
        const calls = count(row["calls"]);
        const errors = count(row["errors"]);
        return {
            tool: row["tool"] ?? "",
            calls,
            errors,
            errorRate: rate(errors, calls),
            users: count(row["users"]),
            p50Ms: pct(row["p50"]),
            p95Ms: pct(row["p95"]),
        };
    });

    const fromIdx = dayIndex(input.from);
    const toIdx = dayIndex(input.to);
    const dailyError = firstError(results.daily);
    const dailyByDay = new Map<number, InsightsRow>();
    if (dailyError === undefined) {
        for (const row of rowsOf(results.daily)) {
            const day = Number(row["jstDay"]);
            if (Number.isInteger(day) && day >= fromIdx && day <= toIdx) {
                dailyByDay.set(day, row);
            }
        }
    }
    const daily: { date: string; calls: number; errors: number; users: number }[] = [];
    if (dailyError === undefined) {
        for (let day = fromIdx; day <= toIdx; day++) {
            const row = dailyByDay.get(day);
            daily.push({
                date: dayLabel(day),
                calls: count(row?.["calls"]),
                errors: count(row?.["errors"]),
                users: count(row?.["users"]),
            });
        }
    }

    const errorKindsError = firstError(results.errorKinds, results.errorSamples);
    const sampleRows = rowsOf(results.errorSamples);
    const errorKinds = rowsOf(results.errorKinds).map(kindRow => ({
        kind: kindRow["kind"] ?? "",
        count: count(kindRow["occurrences"]),
        users: count(kindRow["users"]),
        lastSeen: iso(kindRow["lastSeenMs"]),
        samples: sampleRows
            .filter(row => row["kind"] === kindRow["kind"])
            .slice(0, SAMPLES_LIMIT)
            .map(row => ({
                timestamp: iso(row["tsMs"]),
                tool: row["tool"] ?? "",
                userEmail: email(row["user"]),
                message: cut(row["message"] ?? "", TEXT_LIMIT),
                input: sampleInput(row["sample"]),
            })),
    }));

    const userCount = users.filter(user => user.userEmail !== null).length;
    const callsTotal = tools.reduce((sum, row) => sum + row.calls, 0);
    const errorsTotal = tools.reduce((sum, row) => sum + row.errors, 0);

    return {
        rangeDays: input.rangeDays,
        from: input.from.toISOString(),
        to: input.to.toISOString(),
        totals: {
            calls: toolsError === undefined ? callsTotal : null,
            errors: toolsError === undefined ? errorsTotal : null,
            users: usersError === undefined ? userCount : null,
        },
        users: section(users, usersError),
        tools: section(tools, toolsError),
        daily: section(daily, dailyError),
        errorKinds: section(errorKinds, errorKindsError),
        partial: [usersError, toolsError, dailyError, errorKindsError].some(error => error !== undefined),
    };
}
