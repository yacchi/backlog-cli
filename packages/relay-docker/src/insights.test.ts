import { describe, it, expect, vi } from "vitest";
import {
    InsightsQueryTimeoutError,
    createInsightsClient,
    quoteInsightsString,
    runInsightsQuery,
    type InsightsClient,
    type RunInsightsQueryParams,
} from "./insights.js";

function makeClient() {
    const startQuery = vi.fn<InsightsClient["startQuery"]>(async () => "q-1");
    const getQueryResults = vi.fn<InsightsClient["getQueryResults"]>(async () => ({ status: "Running", rows: [] }));
    const stopQuery = vi.fn<InsightsClient["stopQuery"]>(async () => {});
    const client: InsightsClient = { startQuery, getQueryResults, stopQuery };
    return { client, startQuery, getQueryResults, stopQuery };
}

function params(overrides: Partial<RunInsightsQueryParams> = {}): RunInsightsQueryParams {
    return {
        logGroupName: "/aws/lambda/relay",
        startTime: new Date(1_700_000_000_999),
        endTime: new Date(1_700_003_600_000),
        queryString: "fields @timestamp",
        limit: 10,
        deadline: Date.now() + 30,
        pollIntervalMs: 5,
        ...overrides,
    };
}

function never<T>(): Promise<T> {
    return new Promise<T>(() => {});
}

const LOOSE_BOUND_MS = 1000;

describe("runInsightsQuery", () => {
    it("returns rows once the query completes and does not stop it", async () => {
        const { client, getQueryResults, stopQuery } = makeClient();
        getQueryResults
            .mockResolvedValueOnce({ status: "Running", rows: [] })
            .mockResolvedValueOnce({ status: "Complete", rows: [{ action: "x" }] });

        await expect(runInsightsQuery(client, params())).resolves.toEqual([{ action: "x" }]);
        expect(stopQuery).not.toHaveBeenCalled();
    });

    it.each(["Failed", "Cancelled", "Timeout"])("rejects on %s status without stopping the query", async (status) => {
        const { client, stopQuery } = makeClient();
        client.getQueryResults = async () => ({ status, rows: [] });

        await expect(runInsightsQuery(client, params())).rejects.toThrow(`Insights query ${status}`);
        expect(stopQuery).not.toHaveBeenCalled();
    });

    it("passes epoch seconds and the log group to startQuery", async () => {
        const { client, startQuery, getQueryResults } = makeClient();
        getQueryResults.mockResolvedValueOnce({ status: "Complete", rows: [] });

        await runInsightsQuery(client, params());

        expect(startQuery).toHaveBeenCalledWith({
            logGroupName: "/aws/lambda/relay",
            startTime: 1_700_000_000,
            endTime: 1_700_003_600,
            queryString: "fields @timestamp",
            limit: 10,
        });
    });

    it("rejects with a timeout without calling startQuery when the deadline has passed", async () => {
        const { client, startQuery } = makeClient();

        await expect(runInsightsQuery(client, params({ deadline: Date.now() - 1 }))).rejects.toBeInstanceOf(
            InsightsQueryTimeoutError,
        );
        expect(startQuery).not.toHaveBeenCalled();
    });

    it("times out when startQuery never settles", async () => {
        const { client } = makeClient();
        client.startQuery = () => never<string>();

        const started = Date.now();
        await expect(runInsightsQuery(client, params())).rejects.toBeInstanceOf(InsightsQueryTimeoutError);
        expect(Date.now() - started).toBeLessThan(LOOSE_BOUND_MS);
    });

    it("times out when getQueryResults never settles and stops the query once", async () => {
        const { client, getQueryResults, stopQuery } = makeClient();
        getQueryResults.mockImplementation(() => never());

        await expect(runInsightsQuery(client, params())).rejects.toMatchObject({
            name: "InsightsQueryTimeoutError",
            message: "Insights query timed out",
        });
        expect(stopQuery).toHaveBeenCalledTimes(1);
        expect(stopQuery).toHaveBeenCalledWith("q-1");
    });

    it("still times out when getQueryResults and a stopQuery that never settles both hang", async () => {
        const { client, getQueryResults, stopQuery } = makeClient();
        getQueryResults.mockImplementation(() => never());
        stopQuery.mockImplementation(() => never());

        const started = Date.now();
        await expect(runInsightsQuery(client, params())).rejects.toBeInstanceOf(InsightsQueryTimeoutError);
        expect(Date.now() - started).toBeLessThan(LOOSE_BOUND_MS);
    });

    it("keeps the timeout error when stopQuery rejects", async () => {
        const { client, getQueryResults, stopQuery } = makeClient();
        getQueryResults.mockImplementation(() => never());
        stopQuery.mockRejectedValue(new Error("stop failed"));

        await expect(runInsightsQuery(client, params())).rejects.toBeInstanceOf(InsightsQueryTimeoutError);
    });

    it("keeps the timeout error when stopQuery throws synchronously", async () => {
        const { client, getQueryResults, stopQuery } = makeClient();
        getQueryResults.mockImplementation(() => never());
        stopQuery.mockImplementation(() => {
            throw new Error("stop threw");
        });

        await expect(runInsightsQuery(client, params())).rejects.toBeInstanceOf(InsightsQueryTimeoutError);
    });

    it("propagates a getQueryResults rejection and stops the query once", async () => {
        const { client, getQueryResults, stopQuery } = makeClient();
        getQueryResults.mockRejectedValue(new Error("boom"));

        await expect(runInsightsQuery(client, params())).rejects.toThrow("boom");
        expect(stopQuery).toHaveBeenCalledTimes(1);
        expect(stopQuery).toHaveBeenCalledWith("q-1");
    });

    it("does not stop the query after a terminal Complete status", async () => {
        const { client, stopQuery } = makeClient();
        client.getQueryResults = async () => ({ status: "Complete", rows: [] });

        await runInsightsQuery(client, params());
        expect(stopQuery).not.toHaveBeenCalled();
    });

    it("propagates a startQuery rejection unchanged and does not stop anything", async () => {
        const { client, stopQuery } = makeClient();
        const failure = new Error("denied");
        client.startQuery = async () => {
            throw failure;
        };

        await expect(runInsightsQuery(client, params())).rejects.toBe(failure);
        expect(stopQuery).not.toHaveBeenCalled();
    });

    it("propagates a synchronous startQuery throw without leaking the deadline timer", async () => {
        vi.useFakeTimers();
        try {
            const { client, stopQuery } = makeClient();
            const failure = new Error("sync denied");
            client.startQuery = () => {
                throw failure;
            };

            const run = runInsightsQuery(client, params({ deadline: Date.now() + 30_000 }));
            await expect(run).rejects.toBe(failure);
            expect(vi.getTimerCount()).toBe(0);
            expect(stopQuery).not.toHaveBeenCalled();
        } finally {
            vi.useRealTimers();
        }
    });

    it("stops a query whose startQuery resolves only after the deadline", async () => {
        const { client, stopQuery } = makeClient();
        client.startQuery = () => new Promise<string>((resolve) => setTimeout(() => resolve("late-id"), 60));

        await expect(runInsightsQuery(client, params())).rejects.toBeInstanceOf(InsightsQueryTimeoutError);
        await new Promise((resolve) => setTimeout(resolve, 100));
        expect(stopQuery).toHaveBeenCalledTimes(1);
        expect(stopQuery).toHaveBeenCalledWith("late-id");
    });

    it("handles a losing getQueryResults rejection that arrives after the runner settled", async () => {
        const { client, getQueryResults } = makeClient();
        getQueryResults.mockImplementation(
            () => new Promise((_, reject) => setTimeout(() => reject(new Error("late failure")), 30)),
        );

        await expect(runInsightsQuery(client, params({ deadline: Date.now() + 10 }))).rejects.toBeInstanceOf(
            InsightsQueryTimeoutError,
        );
        // Wait past the late rejection; vitest fails the run if it was left unhandled.
        await new Promise((resolve) => setTimeout(resolve, 60));
    });

    it("clears the deadline timer once the runner settles", async () => {
        vi.useFakeTimers();
        try {
            const { client } = makeClient();
            client.getQueryResults = async () => ({ status: "Complete", rows: [] });

            const run = runInsightsQuery(client, params({ deadline: Date.now() + 10_000, pollIntervalMs: 1 }));
            await vi.advanceTimersByTimeAsync(10);
            await expect(run).resolves.toEqual([]);
            expect(vi.getTimerCount()).toBe(0);
        } finally {
            vi.useRealTimers();
        }
    });
});

describe("createInsightsClient", () => {
    it("reports a StartQuery response without queryId as a start failure", async () => {
        const send = vi.fn(async () => ({}));
        const client = createInsightsClient({ send } as unknown as Parameters<typeof createInsightsClient>[0]);

        await expect(
            client.startQuery({ logGroupName: "g", startTime: 1, endTime: 2, queryString: "q" }),
        ).rejects.toThrow("Failed to start CloudWatch Logs Insights query");
    });

    it("drops @ptr and reports a missing status as Unknown", async () => {
        const send = vi.fn(async () => ({
            results: [
                [
                    { field: "@ptr", value: "p" },
                    { field: "n", value: "1" },
                ],
            ],
        }));
        const client = createInsightsClient({ send } as unknown as Parameters<typeof createInsightsClient>[0]);

        await expect(client.getQueryResults("q-1")).resolves.toEqual({ status: "Unknown", rows: [{ n: "1" }] });
    });
});

describe("quoteInsightsString", () => {
    it.each(["token_exchange", "admin_audit_query", "john_doe@example.com", "x".repeat(256)])(
        "quotes safe value %s",
        (value) => {
            expect(quoteInsightsString(value)).toBe(`"${value}"`);
        },
    );

    it.each(['a"b', "a\\b", "a|b", "a\nb", "", "x".repeat(257)])("rejects unsafe value %j", (value) => {
        expect(() => quoteInsightsString(value)).toThrow("unsafe value for Insights query");
    });
});
