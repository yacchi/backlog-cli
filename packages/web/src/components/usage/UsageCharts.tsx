import type { UsageDailyRow, UsageRangeDays, UsageTotals } from "./usage-model";
import { formatCount, formatPercent, formatShortDate } from "./usage-model";

export function SummaryCards({ totals, rangeDays }: { totals: UsageTotals; rangeDays: UsageRangeDays }) {
    const showRate = typeof totals.calls === "number" && totals.calls > 0 && typeof totals.errors === "number";
    const hasErrors = typeof totals.errors === "number" && totals.errors > 0;
    const caption = `直近 ${rangeDays} 日`;

    return (
        <div className="grid gap-3 sm:grid-cols-3">
            <div className="rounded-2xl border border-outline/60 bg-white/50 p-4">
                <p className="text-xs font-medium text-ink/60">呼び出し数</p>
                <p className="text-2xl font-semibold text-ink">{formatCount(totals.calls)}</p>
                <p className="text-xs text-ink/50">{caption}</p>
            </div>
            <div className="rounded-2xl border border-outline/60 bg-white/50 p-4">
                <p className="text-xs font-medium text-ink/60">エラー数</p>
                <p className={`text-2xl font-semibold ${hasErrors ? "text-rose-600" : "text-ink"}`}>
                    {formatCount(totals.errors)}
                </p>
                {showRate && (
                    <p className="text-xs text-ink/60">
                        エラー率 {formatPercent((totals.errors as number) / (totals.calls as number))}
                    </p>
                )}
                <p className="text-xs text-ink/50">{caption}</p>
            </div>
            <div className="rounded-2xl border border-outline/60 bg-white/50 p-4">
                <p className="text-xs font-medium text-ink/60">利用ユーザー数</p>
                <p className="text-2xl font-semibold text-ink">{formatCount(totals.users)}</p>
                <p className="text-xs text-ink/50">{caption}</p>
            </div>
        </div>
    );
}

export function DailyTrendChart({ rows }: { rows: UsageDailyRow[] }) {
    if (rows.length === 0) {
        return <p className="py-4 text-center text-sm text-ink/50">データがありません</p>;
    }

    const max = Math.max(0, ...rows.map((r) => r.calls));
    const showAllLabels = rows.length <= 10;

    return (
        <div className="rounded-2xl border border-outline/60 bg-white/50 p-4">
            <div className="mb-2 flex items-center gap-4 text-xs text-ink/60">
                <span className="inline-flex items-center gap-1">
                    <span className="inline-block h-2.5 w-2.5 rounded-sm bg-brand" />
                    成功
                </span>
                <span className="inline-flex items-center gap-1">
                    <span className="inline-block h-2.5 w-2.5 rounded-sm bg-rose-400" />
                    エラー
                </span>
            </div>
            <div className="flex h-40 items-end gap-0.5 sm:gap-1">
                {rows.map((row) => {
                    const pct = max > 0 ? (row.calls / max) * 100 : 0;
                    let errorPct = 0;
                    let successPct = 0;
                    if (row.calls > 0) {
                        const errors = Math.min(Math.max(row.errors, 0), row.calls);
                        const successes = row.calls - errors;
                        errorPct = (errors / row.calls) * 100;
                        successPct = (successes / row.calls) * 100;
                    }
                    return (
                        <div
                            key={row.date}
                            className="flex h-full min-w-0 flex-1 flex-col justify-end"
                            title={`${row.date}: ${formatCount(row.calls)} 回（エラー ${formatCount(row.errors)}）/ ${formatCount(row.users)} 人`}
                        >
                            <div
                                className="flex flex-col overflow-hidden rounded-t"
                                style={{ height: `${pct}%` }}
                            >
                                {errorPct > 0 && (
                                    <div className="bg-rose-400" style={{ height: `${errorPct}%` }} />
                                )}
                                {successPct > 0 && (
                                    <div className="bg-brand" style={{ height: `${successPct}%` }} />
                                )}
                            </div>
                        </div>
                    );
                })}
            </div>
            <div className="mt-1 flex gap-0.5 sm:gap-1">
                {rows.map((row, index) => (
                    <div key={row.date} className="min-w-0 flex-1 truncate text-center text-[10px] text-ink/50">
                        {showAllLabels || index % 5 === 0 ? formatShortDate(row.date) : ""}
                    </div>
                ))}
            </div>
        </div>
    );
}
