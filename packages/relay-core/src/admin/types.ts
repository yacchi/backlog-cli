/**
 * Admin feature interfaces.
 *
 * Pluggable abstractions for audit log reading and passphrase management.
 * Platform-specific implementations (CloudWatch Logs, Secrets Manager, etc.)
 * are provided by relay-docker or relay-aws.
 */

export interface AuditLogQuery {
    startTime: Date;
    endTime: Date;
    action?: string;
    userEmail?: string;
    result?: "success" | "error";
    limit?: number;
}

export interface AuditLogEntry {
    timestamp: string;
    action: string;
    result: string;
    userId?: string;
    userName?: string;
    userEmail?: string;
    clientIp?: string;
    userAgent?: string;
    space?: string;
    error?: string;
    requestId?: string;
    durationMs?: number;
    tool?: string;
    category?: string;
    errorKind?: string;
}

export interface AuditLogReader {
    query(params: AuditLogQuery): Promise<AuditLogEntry[]>;
}

export type UsageRangeDays = 7 | 30;
export interface UsageQuery { rangeDays: UsageRangeDays; }
export type UsageSectionError = "timeout" | "query_failed";
export interface UsageSection<T> { rows: T[]; error?: UsageSectionError; }
export interface UsageTotals { calls: number | null; errors: number | null; users: number | null; }
export interface UsageToolCount { tool: string; calls: number; }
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
export interface UsageDailyRow { date: string; calls: number; errors: number; users: number; }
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
export interface UsageReader { getUsage(params: UsageQuery): Promise<UsageReport>; }

export interface PassphraseInfo {
    hasPassphrase: boolean;
    passphrase?: string;
}

export interface PassphraseManager {
    getPassphrase(tenantName: string): Promise<PassphraseInfo>;
    setPassphrase(tenantName: string, passphrase: string): Promise<void>;
    generatePassphrase(tenantName: string): Promise<{ passphrase: string }>;
    clearPassphrase(tenantName: string): Promise<void>;
}
