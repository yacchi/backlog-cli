/**
 * CloudWatch Logs Insights implementation of UsageReader.
 *
 * Runs the six usage queries in parallel under one shared deadline. A query that
 * fails or hangs becomes a per-section error in the report; it never fails the
 * whole getUsage call.
 */

import type { UsageQuery, UsageReader, UsageReport } from "@yacchi/backlog-relay-core";
import {
    createInsightsClient,
    InsightsQueryTimeoutError,
    runInsightsQuery,
    type InsightsClient,
} from "./insights.js";
import { USAGE_QUERIES, USAGE_QUERY_NAMES, type UsageQueryName } from "./usage-queries.js";
import { assembleUsageReport, usageWindow, type UsageQueryOutcome } from "./usage-report.js";

export interface CloudWatchLogsUsageReaderOptions {
    /** Default: createInsightsClient(). */
    client?: InsightsClient;
    /** Overall budget for all queries of one getUsage call, ms. Default 20_000. */
    timeoutMs?: number;
    /** Passed to runInsightsQuery. Default 1000: six queries poll at once, so GetQueryResults calls stay low. */
    pollIntervalMs?: number;
    /** Clock for the report window only, default () => new Date(). */
    now?: () => Date;
    /** Receives one warn record per failed query: { component: "usage_reader", query, error_type, error }. */
    logger?: { warn(obj: Record<string, unknown>): void };
}

export class CloudWatchLogsUsageReader implements UsageReader {
    private readonly logGroupName: string;
    private readonly client: InsightsClient;
    private readonly timeoutMs: number;
    private readonly pollIntervalMs: number;
    private readonly now: () => Date;
    private readonly logger: { warn(obj: Record<string, unknown>): void };

    constructor(logGroupName: string, options: CloudWatchLogsUsageReaderOptions = {}) {
        this.logGroupName = logGroupName;
        this.client = options.client ?? createInsightsClient();
        this.timeoutMs = options.timeoutMs ?? 20_000;
        this.pollIntervalMs = options.pollIntervalMs ?? 1000;
        this.now = options.now ?? (() => new Date());
        this.logger = options.logger ?? { warn: (obj) => console.warn(JSON.stringify(obj)) };
    }

    async getUsage(params: UsageQuery): Promise<UsageReport> {
        const { from, to } = usageWindow(params.rangeDays, this.now());
        const deadline = Date.now() + this.timeoutMs;

        const settled = await Promise.allSettled(
            USAGE_QUERY_NAMES.map((name) =>
                runInsightsQuery(this.client, {
                    logGroupName: this.logGroupName,
                    startTime: from,
                    endTime: to,
                    queryString: USAGE_QUERIES[name].queryString,
                    limit: USAGE_QUERIES[name].limit,
                    deadline,
                    pollIntervalMs: this.pollIntervalMs,
                }),
            ),
        );

        const results = {} as Record<UsageQueryName, UsageQueryOutcome>;
        USAGE_QUERY_NAMES.forEach((name, index) => {
            const outcome = settled[index];
            if (outcome.status === "fulfilled") {
                results[name] = { rows: outcome.value };
                return;
            }
            const reason: unknown = outcome.reason;
            const errorType = reason instanceof InsightsQueryTimeoutError ? "timeout" : "query_failed";
            results[name] = { error: errorType };
            this.logger.warn({
                component: "usage_reader",
                query: name,
                error_type: errorType,
                error: reason instanceof Error ? reason.message : String(reason),
            });
        });

        return assembleUsageReport({ rangeDays: params.rangeDays, from, to, results });
    }
}
