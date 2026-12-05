/**
 * Deadline-bounded CloudWatch Logs Insights runner.
 *
 * Shared by the audit reader and the usage reader. Every StartQuery /
 * GetQueryResults call and every poll wait is raced against one deadline, so a
 * client call that never settles cannot hang the caller. A query that is still
 * running when the runner gives up is stopped fire-and-forget.
 */

import {
    CloudWatchLogsClient,
    StartQueryCommand,
    GetQueryResultsCommand,
    StopQueryCommand,
    type ResultField,
} from "@aws-sdk/client-cloudwatch-logs";

/** One result row: field name -> value. The "@ptr" field is dropped. */
export type InsightsRow = Record<string, string>;

/** Minimal client surface; tests pass a fake. Times are epoch SECONDS. */
export interface InsightsClient {
    startQuery(input: {
        logGroupName: string;
        startTime: number;
        endTime: number;
        queryString: string;
        limit?: number;
    }): Promise<string>;
    getQueryResults(queryId: string): Promise<{ status: string; rows: InsightsRow[] }>;
    stopQuery(queryId: string): Promise<void>;
}

/**
 * Wraps StartQuery / GetQueryResults / StopQuery of the SDK client (a new CloudWatchLogsClient({}) when omitted).
 * startQuery throws Error("Failed to start CloudWatch Logs Insights query") when the response has no queryId;
 * getQueryResults reports a missing status as "Unknown" and missing results as [].
 */
export function createInsightsClient(client: CloudWatchLogsClient = new CloudWatchLogsClient({})): InsightsClient {
    return {
        async startQuery(input) {
            const response = await client.send(
                new StartQueryCommand({
                    logGroupName: input.logGroupName,
                    startTime: input.startTime,
                    endTime: input.endTime,
                    queryString: input.queryString,
                    limit: input.limit,
                }),
            );
            if (!response.queryId) {
                throw new Error("Failed to start CloudWatch Logs Insights query");
            }
            return response.queryId;
        },
        async getQueryResults(queryId) {
            const response = await client.send(new GetQueryResultsCommand({ queryId }));
            return {
                status: response.status ?? "Unknown",
                rows: (response.results ?? []).map(toRow),
            };
        },
        async stopQuery(queryId) {
            await client.send(new StopQueryCommand({ queryId }));
        },
    };
}

export interface RunInsightsQueryParams {
    logGroupName: string;
    startTime: Date;
    endTime: Date;
    queryString: string;
    limit?: number;
    /** Absolute deadline, epoch ms on the Date.now() clock. Default: Date.now() + 30_000 at call time. */
    deadline?: number;
    /** Default 500. */
    pollIntervalMs?: number;
}

/** name "InsightsQueryTimeoutError", message "Insights query timed out". */
export class InsightsQueryTimeoutError extends Error {
    constructor() {
        super("Insights query timed out");
        this.name = "InsightsQueryTimeoutError";
    }
}

export async function runInsightsQuery(client: InsightsClient, params: RunInsightsQueryParams): Promise<InsightsRow[]> {
    const deadline = params.deadline ?? Date.now() + 30_000;
    const pollIntervalMs = params.pollIntervalMs ?? 500;
    if (Date.now() >= deadline) {
        throw new InsightsQueryTimeoutError();
    }

    let timedOut = false;
    let terminal = false;
    let queryId: string | undefined;
    let sleepTimer: ReturnType<typeof setTimeout> | undefined;

    let rejectTimeout: (reason: Error) => void = () => {};
    const timeout = new Promise<never>((_, reject) => {
        rejectTimeout = reject;
    });
    timeout.catch(() => {});
    const deadlineTimer = setTimeout(() => {
        timedOut = true;
        rejectTimeout(new InsightsQueryTimeoutError());
    }, deadline - Date.now());

    // A losing client promise may reject after the runner has settled; keep it handled.
    const race = <T>(p: Promise<T>): Promise<T> => {
        p.catch(() => {});
        return Promise.race([p, timeout]);
    };

    const sleep = (ms: number): Promise<void> =>
        race(
            new Promise<void>((resolve) => {
                sleepTimer = setTimeout(resolve, ms);
            }),
        );

    // The async wrapper turns a synchronous throw into a rejection, so the deadline timer is always cleared.
    const startPromise = (async () =>
        client.startQuery({
            logGroupName: params.logGroupName,
            startTime: Math.floor(params.startTime.getTime() / 1000),
            endTime: Math.floor(params.endTime.getTime() / 1000),
            queryString: params.queryString,
            limit: params.limit,
        }))();
    // A start that resolves only after the timeout has fired leaves a query running; stop it.
    startPromise.then(
        (id) => {
            if (timedOut) {
                stopQuietly(client, id);
            }
        },
        () => {},
    );

    try {
        const id = await race(startPromise);
        queryId = id;

        for (;;) {
            await sleep(Math.min(pollIntervalMs, Math.max(0, deadline - Date.now())));

            const results = await race(client.getQueryResults(id));
            if (results.status === "Complete") {
                terminal = true;
                return results.rows;
            }
            if (results.status === "Failed" || results.status === "Cancelled" || results.status === "Timeout") {
                terminal = true;
                throw new Error(`Insights query ${results.status}`);
            }
        }
    } catch (e) {
        if (queryId !== undefined && !terminal) {
            stopQuietly(client, queryId);
        }
        throw e;
    } finally {
        clearTimeout(deadlineTimer);
        clearTimeout(sleepTimer);
    }
}

/** Matches the values allowed inside a quoted Insights string; no quotes, backslashes or pipes. */
const SAFE_INSIGHTS_VALUE = /^[A-Za-z0-9._%+@:-]{1,256}$/;

/** Returns `"value"`; throws Error("unsafe value for Insights query") unless value matches /^[A-Za-z0-9._%+@:-]{1,256}$/. */
export function quoteInsightsString(value: string): string {
    if (!SAFE_INSIGHTS_VALUE.test(value)) {
        throw new Error("unsafe value for Insights query");
    }
    return `"${value}"`;
}

function stopQuietly(client: InsightsClient, queryId: string): void {
    try {
        client.stopQuery(queryId).catch(() => {});
    } catch {
        // Stopping is best effort; it must never replace the caller's error.
    }
}

function toRow(fields: ResultField[]): InsightsRow {
    const row: InsightsRow = {};
    for (const field of fields) {
        if (field.field && field.field !== "@ptr" && field.value !== undefined) {
            row[field.field] = field.value;
        }
    }
    return row;
}
