import type { UsageErrorKindRow, UsageToolRow, UsageUserRow } from "./usage-model";
import { errorKindLabel, formatCount, formatDateTime, formatMs, formatPercent, userLabel } from "./usage-model";

const EMPTY_TEXT = <p className="py-4 text-center text-sm text-ink/50">データがありません</p>;

/** Users by calls desc: user, calls (inline bar), active days, errors + rate, last seen, top tools. */
export function UsersTable({ rows }: { rows: UsageUserRow[] }) {
    if (rows.length === 0) {
        return EMPTY_TEXT;
    }
    const sorted = [...rows].sort((a, b) => b.calls - a.calls);
    const maxCalls = Math.max(0, ...rows.map((r) => r.calls));
    return (
        <div className="overflow-x-auto rounded-2xl border border-outline/60">
            <table className="w-full text-left text-sm">
                <thead>
                    <tr className="border-b border-outline/40 bg-ink/5">
                        <th className="whitespace-nowrap px-3 py-2 font-medium text-ink/70">ユーザー</th>
                        <th className="whitespace-nowrap px-3 py-2 font-medium text-ink/70">呼び出し</th>
                        <th className="whitespace-nowrap px-3 py-2 font-medium text-ink/70">利用日数</th>
                        <th className="whitespace-nowrap px-3 py-2 font-medium text-ink/70">エラー</th>
                        <th className="whitespace-nowrap px-3 py-2 font-medium text-ink/70">最終利用</th>
                        <th className="whitespace-nowrap px-3 py-2 font-medium text-ink/70">よく使うツール</th>
                    </tr>
                </thead>
                <tbody>
                    {sorted.map((row, i) => {
                        const pct = maxCalls > 0 ? (row.calls / maxCalls) * 100 : 0;
                        return (
                            <tr key={i} className="border-b border-outline/20 last:border-0">
                                <td className="whitespace-nowrap px-3 py-2">{userLabel(row.userEmail)}</td>
                                <td className="px-3 py-2">
                                    <div className="flex items-center gap-2">
                                        <span className="w-12 text-right tabular-nums">{formatCount(row.calls)}</span>
                                        <div className="h-2 w-24 rounded-full bg-ink/10">
                                            <div className="h-2 rounded-full bg-brand" style={{ width: `${pct}%` }} />
                                        </div>
                                    </div>
                                </td>
                                <td className="whitespace-nowrap px-3 py-2">{formatCount(row.activeDays)}</td>
                                <td className="whitespace-nowrap px-3 py-2">{`${formatCount(row.errors)} (${formatPercent(row.errorRate)})`}</td>
                                <td className="whitespace-nowrap px-3 py-2 text-xs text-ink/70">{formatDateTime(row.lastSeen) || "-"}</td>
                                <td className="whitespace-nowrap px-3 py-2 text-xs text-ink/70">
                                    {row.topTools.length === 0
                                        ? "-"
                                        : row.topTools.map((t) => `${t.tool} (${formatCount(t.calls)})`).join(", ")}
                                </td>
                            </tr>
                        );
                    })}
                </tbody>
            </table>
        </div>
    );
}

/** Tools by calls desc: tool, calls (inline bar), error rate, users, p50, p95. */
export function ToolsTable({ rows }: { rows: UsageToolRow[] }) {
    if (rows.length === 0) {
        return EMPTY_TEXT;
    }
    const sorted = [...rows].sort((a, b) => b.calls - a.calls);
    const maxCalls = Math.max(0, ...rows.map((r) => r.calls));
    return (
        <div className="overflow-x-auto rounded-2xl border border-outline/60">
            <table className="w-full text-left text-sm">
                <thead>
                    <tr className="border-b border-outline/40 bg-ink/5">
                        <th className="whitespace-nowrap px-3 py-2 font-medium text-ink/70">ツール</th>
                        <th className="whitespace-nowrap px-3 py-2 font-medium text-ink/70">呼び出し</th>
                        <th className="whitespace-nowrap px-3 py-2 font-medium text-ink/70">エラー率</th>
                        <th className="whitespace-nowrap px-3 py-2 font-medium text-ink/70">ユーザー数</th>
                        <th className="whitespace-nowrap px-3 py-2 font-medium text-ink/70">p50</th>
                        <th className="whitespace-nowrap px-3 py-2 font-medium text-ink/70">p95</th>
                    </tr>
                </thead>
                <tbody>
                    {sorted.map((row, i) => {
                        const pct = maxCalls > 0 ? (row.calls / maxCalls) * 100 : 0;
                        return (
                            <tr key={i} className="border-b border-outline/20 last:border-0">
                                <td className="whitespace-nowrap px-3 py-2 font-mono text-xs">{row.tool}</td>
                                <td className="px-3 py-2">
                                    <div className="flex items-center gap-2">
                                        <span className="w-12 text-right tabular-nums">{formatCount(row.calls)}</span>
                                        <div className="h-2 w-24 rounded-full bg-ink/10">
                                            <div className="h-2 rounded-full bg-brand" style={{ width: `${pct}%` }} />
                                        </div>
                                    </div>
                                </td>
                                <td className="whitespace-nowrap px-3 py-2">{formatPercent(row.errorRate)}</td>
                                <td className="whitespace-nowrap px-3 py-2">{formatCount(row.users)}</td>
                                <td className="whitespace-nowrap px-3 py-2">{formatMs(row.p50Ms)}</td>
                                <td className="whitespace-nowrap px-3 py-2">{formatMs(row.p95Ms)}</td>
                            </tr>
                        );
                    })}
                </tbody>
            </table>
        </div>
    );
}

/** Error kinds by count desc: label, count, users, last seen; each kind expands to its samples. */
export function ErrorKindsList({ rows }: { rows: UsageErrorKindRow[] }) {
    if (rows.length === 0) {
        return EMPTY_TEXT;
    }
    const sorted = [...rows].sort((a, b) => b.count - a.count);
    return (
        <div className="space-y-2">
            {sorted.map((row, i) => (
                <details key={i} className="min-w-0 rounded-2xl border border-outline/60 bg-white/50 px-4 py-3">
                    <summary className="cursor-pointer text-sm">
                        <span className="font-medium">{errorKindLabel(row.kind)}</span>
                        <span className="ml-2 font-mono text-xs text-ink/40">{row.kind}</span>
                        <span className="ml-3 text-xs text-ink/60">{formatCount(row.count)} 件 / ユーザー {formatCount(row.users)} / 最終 {formatDateTime(row.lastSeen) || "-"}</span>
                    </summary>
                    {row.samples.length === 0 ? (
                        <p className="mt-3 text-xs text-ink/50">サンプルがありません</p>
                    ) : (
                        row.samples.map((s, j) => (
                            <div key={j} className="mt-3 min-w-0 space-y-1 border-t border-outline/40 pt-3">
                                <p className="text-xs text-ink/60">{formatDateTime(s.timestamp) || "-"} · <span className="font-mono">{s.tool}</span> · {userLabel(s.userEmail)}</p>
                                <div className="font-mono text-xs whitespace-pre-wrap break-all text-rose-700">{s.message}</div>
                                {s.input !== "" && (
                                    <div className="font-mono text-xs whitespace-pre-wrap break-all rounded-lg bg-ink/5 p-2 text-ink/70">{s.input}</div>
                                )}
                            </div>
                        ))
                    )}
                </details>
            ))}
        </div>
    );
}
