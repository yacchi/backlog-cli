/**
 * CloudWatch Logs Insights implementation of AuditLogReader.
 *
 * Queries structured audit JSON logs emitted by the relay's AuditLogger.
 * Audit events are identified by `component = "audit"` in the log line.
 */

import {
    createInsightsClient,
    runInsightsQuery,
    quoteInsightsString,
    type InsightsClient,
    type InsightsRow,
} from "./insights.js";
import type { AuditLogReader, AuditLogQuery, AuditLogEntry } from "@yacchi/backlog-relay-core";

const AUDIT_FIELDS = [
    "@timestamp",
    "action",
    "result",
    "userId",
    "userName",
    "userEmail",
    "clientIp",
    "userAgent",
    "space",
    "error",
    "requestId",
    "durationMs",
    "duration_ms",
    "tool",
    "category",
    "error_kind",
];

export class CloudWatchLogsAuditReader implements AuditLogReader {
    private readonly client: InsightsClient;
    private readonly logGroupName: string;

    constructor(logGroupName: string, client?: InsightsClient) {
        this.client = client ?? createInsightsClient();
        this.logGroupName = logGroupName;
    }

    async query(params: AuditLogQuery): Promise<AuditLogEntry[]> {
        // Build first so a rejected filter throws before any client call.
        const limit = params.limit ?? 100;
        const queryString = buildAuditQueryString(params);

        const rows = await runInsightsQuery(this.client, {
            logGroupName: this.logGroupName,
            startTime: params.startTime,
            endTime: params.endTime,
            queryString,
            limit,
        });
        return rows.map(parseRow);
    }
}

/** Pure query builder. Throws on values that could alter the query. */
export function buildAuditQueryString(params: AuditLogQuery): string {
    const filters = ['filter component = "audit"'];
    if (params.action) {
        filters.push(`and action = ${quoteInsightsString(params.action)}`);
    }
    if (params.userEmail) {
        filters.push(`and userEmail = ${quoteInsightsString(params.userEmail)}`);
    }
    if (params.result) {
        if (params.result !== "success" && params.result !== "error") {
            throw new Error("invalid result filter");
        }
        filters.push(`and result = "${params.result}"`);
    }

    const limit = params.limit ?? 100;
    return [
        `fields ${AUDIT_FIELDS.join(", ")}`,
        filters.join(" "),
        "sort @timestamp desc",
        `limit ${limit}`,
    ].join(" | ");
}

function parseRow(row: InsightsRow): AuditLogEntry {
    const rawDuration = row["durationMs"] || row["duration_ms"];
    const durationMs = rawDuration ? Number.parseFloat(rawDuration) : undefined;
    return {
        timestamp: row["@timestamp"] ?? "",
        action: row["action"] ?? "",
        result: row["result"] || (row["error"] ? "error" : "success"),
        userId: row["userId"] || undefined,
        userName: row["userName"] || undefined,
        userEmail: row["userEmail"] || undefined,
        clientIp: row["clientIp"] || undefined,
        userAgent: row["userAgent"] || undefined,
        space: row["space"] || undefined,
        error: row["error"] || undefined,
        requestId: row["requestId"] || undefined,
        durationMs: durationMs === undefined || Number.isNaN(durationMs) ? undefined : durationMs,
        tool: row["tool"] || undefined,
        category: row["category"] || undefined,
        errorKind: row["error_kind"] || undefined,
    };
}
