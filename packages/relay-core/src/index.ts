/**
 * @yacchi/backlog-relay-core
 *
 * Core library for the Backlog CLI OAuth relay server.
 * This package provides platform-agnostic handlers and utilities
 * that can be used with Cloudflare Workers, AWS Lambda, or Docker.
 */

import { Hono } from "hono";
import type { RelayConfig, AuditLogger, TenantConfig } from "./config/types.js";
import type { IssuedByInfo } from "./utils/bundle.js";
import { ConsoleAuditLogger } from "./middleware/audit.js";
import { createAuthHandlers } from "./handlers/auth.js";
import { createTokenHandlers } from "./handlers/token.js";
import { createWellKnownHandlers } from "./handlers/wellknown.js";
import { createPortalHandlers, type PortalAssets } from "./handlers/portal.js";
import { createCertsHandlers } from "./handlers/certs.js";
import { createInfoHandlers } from "./handlers/info.js";
import { createBundleHandlers } from "./handlers/bundle.js";
import { createInstallHandlers } from "./handlers/install.js";
import { createPortalAuthHandlers, handlePortalCallback as handlePortalCallbackImpl } from "./handlers/portal-auth.js";
import type { PortalCallbackHandler } from "./handlers/portal-auth.js";
import { createPortalAdminHandlers } from "./handlers/portal-admin.js";
import type { AuditLogReader, PassphraseManager, UsageReader } from "./admin/types.js";

// Re-export types
export type {
  RelayConfig,
  RelayConfigInput,
  BacklogAppConfig,
  TenantConfig,
  ServerConfig,
  ServerConfigInput,
  AccessControlConfig,
  RateLimitConfig,
  CacheConfig,
  ConfigProvider,
  CacheProvider,
  AuditEvent,
  AuditLogger,
} from "./config/types.js";

// Re-export config validation
export {
  parseConfig,
  safeParseConfig,
  RelayConfigSchema,
  BacklogAppConfigSchema,
  TenantConfigSchema,
  ServerConfigSchema,
  DEFAULT_SERVER_PORT,
} from "./config/schema.js";

// Re-export utilities
export { encodeState, decodeState, extractSessionId, parseRawState, encodePortalState, decodePortalState } from "./utils/state.js";
export type { EncodedStateClaims, PortalStateClaims } from "./utils/state.js";
export { extractRequestContext } from "./utils/request.js";
export type { RequestContext } from "./utils/request.js";
export { createBundle, generateProvisioningToken } from "./utils/bundle.js";
export type { IssuedByInfo } from "./utils/bundle.js";
export { verifyPassphrase } from "./utils/passphrase.js";
export { deriveEncKey, seal, open, DecryptError } from "./utils/crypto.js";
export type { TokenUse } from "./utils/crypto.js";
export { createPortalSessionToken, verifyPortalSessionToken, encryptRefreshToken, decryptRefreshToken, refreshPortalSession } from "./utils/portal-session.js";
export type { PortalSessionClaims, RefreshResult } from "./utils/portal-session.js";

// Re-export middleware
export { AccessControl } from "./middleware/access-control.js";
export { RateLimiter } from "./middleware/rate-limit.js";
export {
  ConsoleAuditLogger,
  NoopAuditLogger,
  AuditActions,
  createAuditEvent,
} from "./middleware/audit.js";
export { createBundleAuthMiddleware } from "./middleware/bundle-auth.js";
export type { BundleAuthOptions, BundleAuthTenantConfig } from "./middleware/bundle-auth.js";

// Re-export handlers
export { createAuthHandlers } from "./handlers/auth.js";
export { createTokenHandlers } from "./handlers/token.js";
export { createWellKnownHandlers } from "./handlers/wellknown.js";
export { createPortalHandlers } from "./handlers/portal.js";
export type { PortalAssets } from "./handlers/portal.js";
export { createCertsHandlers } from "./handlers/certs.js";
export { createInfoHandlers } from "./handlers/info.js";
export { createBundleHandlers } from "./handlers/bundle.js";
export { createInstallHandlers } from "./handlers/install.js";
export { createPortalAuthHandlers, handlePortalCallback } from "./handlers/portal-auth.js";
export type { PortalCallbackHandler } from "./handlers/portal-auth.js";
export { createPortalAdminHandlers } from "./handlers/portal-admin.js";

// Re-export admin types
export type { AuditLogReader, AuditLogQuery, AuditLogEntry, PassphraseManager, PassphraseInfo, UsageRangeDays, UsageQuery, UsageSectionError, UsageSection, UsageTotals, UsageToolCount, UsageUserRow, UsageToolRow, UsageDailyRow, UsageErrorSample, UsageErrorKindRow, UsageReport, UsageReader } from "./admin/types.js";

/**
 * Options for creating the relay app.
 */
export interface CreateRelayAppOptions {
  /** Relay server configuration */
  config: RelayConfig;
  /** Audit logger (defaults to console logger) */
  auditLogger?: AuditLogger;
  /** Passphrase verification function for portal (required for portal features) */
  verifyPassphrase?: (hash: string, passphrase: string) => Promise<boolean>;
  /** Bundle creation function (required for bundle and portal features) */
  createBundle?: (
    tenant: TenantConfig,
    domain: string,
    relayUrl: string,
    issuedBy?: IssuedByInfo,
  ) => Promise<Uint8Array>;
  /** Provisioning token generation function (required for provisioning key feature) */
  generateProvisionToken?: (
    tenant: TenantConfig,
    domain: string,
    relayUrl: string,
    issuedBy?: IssuedByInfo,
  ) => Promise<string>;
  /** Portal SPA assets (required for portal SPA serving) */
  portalAssets?: PortalAssets;
  /** Enable portal OAuth authentication (requires server-level JWKS) */
  enablePortalOAuth?: boolean;
  /** Audit log reader for admin audit log viewing (pluggable) */
  auditLogReader?: AuditLogReader;
  /** Passphrase manager for admin passphrase management (pluggable) */
  passphraseManager?: PassphraseManager;
  /** Usage reader for the admin portal usage view (pluggable) */
  usageReader?: UsageReader;
}

/**
 * Create the relay Hono application.
 *
 * This creates a Hono app with all the relay endpoints:
 * - GET /health - Health check
 * - GET /.well-known/backlog-oauth-relay - Server discovery
 * - GET /auth/start - Start OAuth flow
 * - GET /auth/callback - OAuth callback
 * - POST /auth/token - Token exchange/refresh
 * - GET /v1/relay/tenants/:domain/certs - Get public JWKS
 * - GET /v1/relay/tenants/:domain/info - Get signed relay info
 * - GET /v1/relay/tenants/:domain/bundle - Download config bundle (no auth)
 * - GET /install.sh - Install script with relay URL injected
 * - POST /portal/verify - Verify portal passphrase (optional)
 * - POST /portal/bundle/:domain - Download config bundle with auth (optional)
 */
export function createRelayApp(options: CreateRelayAppOptions): Hono {
  const { config, auditLogger = new ConsoleAuditLogger() } = options;

  const app = new Hono();

  // Mount well-known handlers
  app.route("/", createWellKnownHandlers(config));

  // Mount auth handlers (with optional portal callback dispatch)
  const portalCallback: PortalCallbackHandler | undefined =
    options.enablePortalOAuth && config.jwks
      ? handlePortalCallbackImpl
      : undefined;
  app.route("/", createAuthHandlers(config, auditLogger, portalCallback));

  // Mount token handlers
  app.route("/", createTokenHandlers(config, auditLogger));

  // Mount certs handlers (for JWKS distribution)
  app.route("/", createCertsHandlers(config));

  // Mount info handlers (for signed relay info)
  app.route("/", createInfoHandlers(config));

  // Mount bundle handlers if createBundle function is provided
  if (options.createBundle) {
    app.route(
      "/",
      createBundleHandlers(config, auditLogger, options.createBundle)
    );
  }

  // Mount install script handler
  app.route("/", createInstallHandlers(config));

  // Mount portal OAuth handlers if enabled
  if (options.enablePortalOAuth && config.jwks) {
    app.route("/", createPortalAuthHandlers(config, auditLogger));
  }

  // Mount portal admin handlers if admin features are provided
  if (options.auditLogReader || options.passphraseManager || options.usageReader) {
    app.route(
      "/",
      createPortalAdminHandlers(
        config,
        auditLogger,
        options.auditLogReader,
        options.passphraseManager,
        options.usageReader,
      ),
    );
  }

  // Mount portal handlers when bundle creation is available or portal OAuth is enabled
  if (options.createBundle || options.enablePortalOAuth) {
    const noopVerify = async () => false;
    const noopBundle = async () => { throw new Error("bundle not configured"); };
    const noopProvision = async () => { throw new Error("provisioning not configured"); };
    app.route(
      "/",
      createPortalHandlers(
        config,
        auditLogger,
        options.verifyPassphrase ?? noopVerify,
        options.createBundle ?? noopBundle,
        options.generateProvisionToken ?? noopProvision,
        options.portalAssets,
      ),
    );
  }

  return app;
}
