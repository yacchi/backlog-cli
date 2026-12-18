export type UsageRangeDays = 7 | 30;
export type UsageSectionError = "timeout" | "query_failed";
export interface UsageSection<T> {
    rows: T[];
    error?: UsageSectionError;
}
export interface UsageTotals {
    calls: number | null;
    errors: number | null;
    users: number | null;
}
export interface UsageToolCount {
    tool: string;
    calls: number;
}
export interface UsageUserRow {
    userEmail: string | null;
    calls: number;
    errors: number;
    errorRate: number;
    activeDays: number;
    firstSeen: string;
    lastSeen: string;
    topTools: UsageToolCount[];
}
export interface UsageToolRow {
    tool: string;
    calls: number;
    errors: number;
    errorRate: number;
    users: number;
    p50Ms: number | null;
    p95Ms: number | null;
}
export interface UsageDailyRow {
    date: string;
    calls: number;
    errors: number;
    users: number;
}
export interface UsageErrorSample {
    timestamp: string;
    tool: string;
    userEmail: string | null;
    message: string;
    input: string;
}
export interface UsageErrorKindRow {
    kind: string;
    count: number;
    users: number;
    lastSeen: string;
    samples: UsageErrorSample[];
}
export interface UsageReport {
    rangeDays: UsageRangeDays;
    from: string;
    to: string;
    totals: UsageTotals;
    users: UsageSection<UsageUserRow>;
    tools: UsageSection<UsageToolRow>;
    daily: UsageSection<UsageDailyRow>;
    errorKinds: UsageSection<UsageErrorKindRow>;
    partial: boolean;
}

/** Every row of the Labels table of interfaces/error-kind.md (16 kinds plus "unclassified"), copied verbatim. */
export const ERROR_KIND_LABELS: Readonly<Record<string, string>> = {
    script_syntax: "スクリプト構文エラー",
    script_cli_limit: "スクリプトの CLI 呼び出し上限",
    timeout: "タイムアウト",
    output_limit: "出力サイズ超過",
    cli_usage: "CLI の引数・フラグ誤り",
    project_required: "プロジェクト未指定",
    read_only: "読み取り専用モードでの書き込み",
    auth: "認証エラー",
    permission: "権限不足",
    rate_limited: "レート制限",
    not_found: "対象が見つからない",
    invalid_request: "不正なリクエスト",
    decode_error: "レスポンス解析エラー",
    script_runtime: "スクリプト実行時エラー",
    sandbox: "サンドボックス障害",
    other: "その他",
    unclassified: "未分類（error_kind 導入前のログ）",
};

/** Label for a kind; the kind itself when unknown. */
export function errorKindLabel(kind: string): string {
    return Object.hasOwn(ERROR_KIND_LABELS, kind) ? ERROR_KIND_LABELS[kind] : kind;
}

/** null → "不明なユーザー"; otherwise the email. */
export function userLabel(email: string | null): string {
    return email === null ? "不明なユーザー" : email;
}

/** Percent with one decimal, a trailing ".0" dropped: 0.1234 → "12.3%", 0.5 → "50%", 0 → "0%", 1 → "100%". */
export function formatPercent(rate: number): string {
    return `${(rate * 100).toFixed(1).replace(/\.0$/, "")}%`;
}

/** null → "-"; otherwise n.toLocaleString("ja-JP"). */
export function formatCount(n: number | null): string {
    return n === null ? "-" : n.toLocaleString("ja-JP");
}

/** null → "-"; under 1000 → "850ms" (rounded); otherwise seconds with one decimal, "1.2s". */
export function formatMs(ms: number | null): string {
    if (ms === null) return "-";
    if (ms < 1000) return `${Math.round(ms)}ms`;
    return `${(ms / 1000).toFixed(1)}s`;
}

/** ISO → new Date(iso).toLocaleString("ja-JP"); "" or an unparsable input is returned unchanged. */
export function formatDateTime(iso: string): string {
    if (iso === "") return "";
    const d = new Date(iso);
    if (isNaN(d.getTime())) return iso;
    return d.toLocaleString("ja-JP");
}

/** "2026-12-05" → "12/05". */
export function formatShortDate(date: string): string {
    const m = /^\d{4}-(\d{2})-(\d{2})$/.exec(date);
    return m ? `${m[1]}/${m[2]}` : date;
}

/** Japanese note for a section error. */
export function sectionErrorText(error: UsageSectionError): string {
    return error === "timeout"
        ? "タイムアウトのため一部のみ表示しています"
        : "集計クエリに失敗したため一部のみ表示しています";
}
