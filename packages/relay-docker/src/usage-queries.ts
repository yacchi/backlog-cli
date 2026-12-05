export type UsageQueryName = "users" | "userTools" | "tools" | "daily" | "errorKinds" | "errorSamples";

/** 順序を含めて固定。 */
export const USAGE_QUERY_NAMES: readonly UsageQueryName[] = [
    "users",
    "userTools",
    "tools",
    "daily",
    "errorKinds",
    "errorSamples",
];

export interface UsageQuerySpec {
    /**
     * 返す行数はクエリ末尾の `limit` コマンドで決める。StartQuery の limit パラメーターは
     * 渡さない（dedup を含むクエリに渡すと MalformedQueryException になるため）。
     */
    queryString: string;
}

/** 文字列はすべて定数。入力値から組み立てる箇所はない。 */
export const USAGE_QUERIES: Readonly<Record<UsageQueryName, UsageQuerySpec>> = {
    users: {
        queryString: [
            "filter component = \"tool\"",
            "fields coalesce(userEmail, \"-\") as user, strcontains(level, \"error\") as isError, floor((toMillis(@timestamp) + 32400000) / 86400000) as jstDay, toMillis(@timestamp) as tsMs",
            "stats count(*) as calls, sum(isError) as errors, count_distinct(jstDay) as activeDays, min(tsMs) as firstSeenMs, max(tsMs) as lastSeenMs by user",
            "sort calls desc",
            "limit 500",
        ].join("\n| "),
    },
    userTools: {
        queryString: [
            "filter component = \"tool\"",
            "fields coalesce(userEmail, \"-\") as user, tool",
            "stats count(*) as calls by user, tool",
            "sort calls desc",
            "limit 5000",
        ].join("\n| "),
    },
    tools: {
        queryString: [
            "filter component = \"tool\"",
            "fields tool, userEmail, duration_ms, strcontains(level, \"error\") as isError",
            "stats count(*) as calls, sum(isError) as errors, count_distinct(userEmail) as users, pct(duration_ms, 50) as p50, pct(duration_ms, 95) as p95 by tool",
            "sort calls desc",
            "limit 100",
        ].join("\n| "),
    },
    daily: {
        queryString: [
            "filter component = \"tool\"",
            "fields userEmail, strcontains(level, \"error\") as isError, floor((toMillis(@timestamp) + 32400000) / 86400000) as jstDay",
            "stats count(*) as calls, sum(isError) as errors, count_distinct(userEmail) as users by jstDay",
            "sort jstDay asc",
            "limit 100",
        ].join("\n| "),
    },
    errorKinds: {
        queryString: [
            "filter component = \"tool\" and level = \"error\"",
            "fields coalesce(error_kind, \"unclassified\") as kind, userEmail, toMillis(@timestamp) as tsMs",
            "stats count(*) as occurrences, count_distinct(userEmail) as users, max(tsMs) as lastSeenMs by kind",
            "sort occurrences desc",
            "limit 50",
        ].join("\n| "),
    },
    errorSamples: {
        queryString: [
            "filter component = \"tool\" and level = \"error\"",
            "fields toMillis(@timestamp) as tsMs, tool, coalesce(error_kind, \"unclassified\") as kind, coalesce(userEmail, \"-\") as user, substr(error, 0, 300) as message, substr(coalesce(input.args, input.script, input.command, input.query, \"-\"), 0, 300) as sample, substr(error, 0, 60) as messageHead",
            "sort tsMs desc",
            "dedup kind, tool, messageHead",
            "limit 300",
        ].join("\n| "),
    },
};
