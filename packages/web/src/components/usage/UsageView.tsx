import { useEffect, useState } from "react";
import Button from "../Button";
import { SummaryCards, DailyTrendChart } from "./UsageCharts";
import { UsersTable, ToolsTable, ErrorKindsList } from "./UsageTables";
import { formatDateTime, sectionErrorText } from "./usage-model";
import type { UsageRangeDays, UsageReport, UsageSectionError } from "./usage-model";

interface Props {
    tenantName: string;
    onApiError: (status: number, data: { error?: string }) => boolean;
}

const RANGE_OPTIONS: { days: UsageRangeDays; label: string }[] = [
    { days: 7, label: "過去7日" },
    { days: 30, label: "過去30日" },
];

function SectionNote({ error }: { error?: UsageSectionError }) {
    if (!error) return null;
    return (
        <p className="rounded-xl border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-700">
            {sectionErrorText(error)}
        </p>
    );
}

export default function UsageView({ tenantName, onApiError }: Props) {
    const [rangeDays, setRangeDays] = useState<UsageRangeDays>(7);
    const [reloadKey, setReloadKey] = useState(0);
    const [report, setReport] = useState<UsageReport | null>(null);
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [notAvailable, setNotAvailable] = useState(false);

    useEffect(() => {
        const controller = new AbortController();
        let active = true;

        setLoading(true);
        setError(null);
        setNotAvailable(false);
        setReport(null);

        void (async () => {
            try {
                const resp = await fetch(
                    `/api/v1/portal/${encodeURIComponent(tenantName)}/admin/usage?range=${rangeDays}`,
                    { credentials: "same-origin", signal: controller.signal },
                );
                if (!active) return;

                if (resp.status === 404) {
                    setNotAvailable(true);
                    return;
                }

                if (!resp.ok) {
                    const data: { error?: string } = await resp.json().catch(() => ({}));
                    if (!active) return;
                    if (onApiError(resp.status, data)) return;
                    setError(
                        typeof data.error === "string" && data.error !== ""
                            ? `利用状況の取得に失敗しました（${data.error}）`
                            : "利用状況の取得に失敗しました",
                    );
                    return;
                }

                const body = (await resp.json()) as UsageReport;
                if (!active) return;
                setReport(body);
            } catch {
                if (!active) return;
                setError("利用状況の取得に失敗しました");
            } finally {
                if (active) setLoading(false);
            }
        })();

        return () => {
            active = false;
            controller.abort();
        };
    }, [tenantName, rangeDays, reloadKey, onApiError]);

    return (
        <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="inline-flex rounded-2xl border border-outline/60 bg-white/50 p-1">
                    {RANGE_OPTIONS.map((option) => (
                        <button
                            key={option.days}
                            type="button"
                            className={`rounded-xl px-3 py-2 text-sm font-medium transition-colors ${
                                rangeDays === option.days
                                    ? "bg-white text-ink shadow-sm"
                                    : "text-ink/60 hover:text-ink/80"
                            }`}
                            onClick={() => setRangeDays(option.days)}
                        >
                            {option.label}
                        </button>
                    ))}
                </div>
                <Button
                    variant="secondary"
                    onClick={() => setReloadKey((k) => k + 1)}
                    disabled={loading}
                >
                    {loading ? "読み込み中..." : "再読み込み"}
                </Button>
            </div>

            {notAvailable && (
                <div className="rounded-2xl border border-outline/60 bg-white/70 px-4 py-3 text-sm text-ink/70">
                    この環境では利用状況を表示できません（MCP が無効、またはログの参照が設定されていません）
                </div>
            )}

            {error && (
                <div className="rounded-2xl border border-rose-200 bg-rose-50 px-4 py-3 text-sm text-rose-700">
                    {error}
                </div>
            )}

            {loading && !report && (
                <p className="py-4 text-center text-sm text-ink/50">読み込み中...</p>
            )}

            {report && (
                <>
                    <p className="text-xs text-ink/50">
                        期間: {formatDateTime(report.from)} 〜 {formatDateTime(report.to)}
                    </p>

                    {report.partial && (
                        <div className="rounded-2xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-700">
                            一部の集計を取得できなかったため、部分的な結果を表示しています
                        </div>
                    )}

                    <SummaryCards totals={report.totals} rangeDays={report.rangeDays} />

                    <section className="space-y-2">
                        <h2 className="text-sm font-semibold text-ink">日別推移</h2>
                        <SectionNote error={report.daily.error} />
                        <DailyTrendChart rows={report.daily.rows} />
                    </section>

                    <section className="space-y-2">
                        <h2 className="text-sm font-semibold text-ink">ユーザー別</h2>
                        <SectionNote error={report.users.error} />
                        <UsersTable rows={report.users.rows} />
                    </section>

                    <section className="space-y-2">
                        <h2 className="text-sm font-semibold text-ink">ツール別</h2>
                        <SectionNote error={report.tools.error} />
                        <ToolsTable rows={report.tools.rows} />
                    </section>

                    <section className="space-y-2">
                        <h2 className="text-sm font-semibold text-ink">エラー種別</h2>
                        <SectionNote error={report.errorKinds.error} />
                        <ErrorKindsList rows={report.errorKinds.rows} />
                    </section>
                </>
            )}
        </div>
    );
}
