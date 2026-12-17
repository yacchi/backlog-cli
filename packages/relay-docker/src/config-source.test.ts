import { describe, it, expect, vi, afterEach } from "vitest";
import { SSMClient, GetParameterCommand } from "@aws-sdk/client-ssm";
import {
  SecretsManagerClient,
  GetSecretValueCommand,
  DescribeSecretCommand,
} from "@aws-sdk/client-secrets-manager";
import {
  EnvConfigSource,
  AwsConfigSource,
  selectConfigSource,
  mergeSecrets,
  sameConfigVersions,
  CONFIG_ENV_VARS,
  type RelaySecrets,
} from "./config-source.js";

describe("EnvConfigSource", () => {
  it("parses inline JSON config", async () => {
    const source = new EnvConfigSource(
      JSON.stringify({ server: { port: 9000 }, foo: "bar" }),
    );
    const raw = await source.loadRawConfig();
    expect(raw).toEqual({ server: { port: 9000 }, foo: "bar" });
  });

  it("throws on invalid JSON", async () => {
    const source = new EnvConfigSource("{ not json");
    await expect(source.loadRawConfig()).rejects.toThrow();
  });
});

interface AwsMockOptions {
  parameterVersion?: number;
  secretVersionId?: string;
  stages?: Record<string, string[]>;
}

function mockAwsClients(options: AwsMockOptions = {}) {
  const ssmSend = vi
    .spyOn(SSMClient.prototype, "send")
    .mockImplementation((command: unknown) => {
      if (command instanceof GetParameterCommand) {
        return Promise.resolve({
          Parameter: {
            Value: JSON.stringify({ server: { port: 9000 } }),
            Version: options.parameterVersion,
          },
        }) as never;
      }
      throw new Error("unexpected SSM command");
    });
  const smSend = vi
    .spyOn(SecretsManagerClient.prototype, "send")
    .mockImplementation((command: unknown) => {
      if (command instanceof GetSecretValueCommand) {
        return Promise.resolve({
          SecretString: JSON.stringify({ app: { client_secret: "shhh" } }),
          VersionId: options.secretVersionId,
        }) as never;
      }
      if (command instanceof DescribeSecretCommand) {
        return Promise.resolve({
          VersionIdsToStages: options.stages,
        }) as never;
      }
      throw new Error("unexpected Secrets Manager command");
    });
  return { ssmSend, smSend };
}

describe("AwsConfigSource versions", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("loadedVersions is null before first load", () => {
    mockAwsClients({ parameterVersion: 3, secretVersionId: "v-1" });
    const source = new AwsConfigSource("/p", "s");
    expect(source.loadedVersions()).toBeNull();
  });

  it("records parameter and secret versions on load", async () => {
    const { ssmSend, smSend } = mockAwsClients({
      parameterVersion: 3,
      secretVersionId: "v-1",
    });
    const source = new AwsConfigSource("/p", "s");
    await source.loadRawConfig();
    expect(source.loadedVersions()).toEqual({
      parameterVersion: 3,
      secretVersionId: "v-1",
    });
    expect(ssmSend).toHaveBeenCalledTimes(1);
    expect(smSend).toHaveBeenCalledTimes(1);
  });

  it("keeps parameter version 0 instead of treating it as missing", async () => {
    mockAwsClients({ parameterVersion: 0 });
    const source = new AwsConfigSource("/p");
    await source.loadRawConfig();
    expect(source.loadedVersions()).toEqual({
      parameterVersion: 0,
      secretVersionId: undefined,
    });
  });

  it("clears loaded versions on invalidateCache", async () => {
    mockAwsClients({ parameterVersion: 1, secretVersionId: "v-1" });
    const source = new AwsConfigSource("/p", "s");
    await source.loadRawConfig();
    source.invalidateCache();
    expect(source.loadedVersions()).toBeNull();
  });

  it("fetchVersions reads current versions without touching the cache", async () => {
    mockAwsClients({
      parameterVersion: 5,
      stages: {
        "old-id": ["AWSPREVIOUS"],
        "cur-id": ["AWSCURRENT"],
      },
    });
    const source = new AwsConfigSource("/p", "s");
    const versions = await source.fetchVersions();
    expect(versions).toEqual({
      parameterVersion: 5,
      secretVersionId: "cur-id",
    });
    expect(source.loadedVersions()).toBeNull();
  });

  it("fetchVersions leaves secretVersionId undefined without secretName", async () => {
    const { smSend } = mockAwsClients({ parameterVersion: 2 });
    const source = new AwsConfigSource("/p");
    const versions = await source.fetchVersions();
    expect(versions).toEqual({
      parameterVersion: 2,
      secretVersionId: undefined,
    });
    expect(smSend).not.toHaveBeenCalled();
  });

  it("fetchVersions throws when SSM Version is missing", async () => {
    mockAwsClients({});
    const source = new AwsConfigSource("/p");
    await expect(source.fetchVersions()).rejects.toThrow();
  });
});

describe("sameConfigVersions", () => {
  it("is true when both fields are equal", () => {
    expect(
      sameConfigVersions(
        { parameterVersion: 1, secretVersionId: "a" },
        { parameterVersion: 1, secretVersionId: "a" },
      ),
    ).toBe(true);
  });

  it("treats undefined secretVersionId as equal to undefined", () => {
    expect(
      sameConfigVersions(
        { parameterVersion: 0 },
        { parameterVersion: 0, secretVersionId: undefined },
      ),
    ).toBe(true);
  });

  it("is false when either field differs", () => {
    expect(
      sameConfigVersions(
        { parameterVersion: 1, secretVersionId: "a" },
        { parameterVersion: 2, secretVersionId: "a" },
      ),
    ).toBe(false);
    expect(
      sameConfigVersions(
        { parameterVersion: 1, secretVersionId: "a" },
        { parameterVersion: 1, secretVersionId: "b" },
      ),
    ).toBe(false);
  });
});

describe("mergeSecrets", () => {
  it("injects client_secret into backlog_app", () => {
    const raw: Record<string, unknown> = {
      backlog_app: { client_id: "cid" },
    };
    const secrets: RelaySecrets = { app: { client_secret: "shhh" } };
    mergeSecrets(raw, secrets);
    expect(raw.backlog_app).toEqual({
      client_id: "cid",
      client_secret: "shhh",
    });
  });

  it("uses server.jwks when present", () => {
    const raw: Record<string, unknown> = {};
    mergeSecrets(raw, { server: { jwks: "SERVER_JWKS" } });
    expect(raw.jwks).toBe("SERVER_JWKS");
  });

  it("falls back to first tenant jwks for legacy configs", () => {
    const raw: Record<string, unknown> = {};
    mergeSecrets(raw, {
      tenants: {
        "a.backlog.jp": {},
        "b.backlog.jp": { jwks: "TENANT_JWKS" },
      },
    });
    expect(raw.jwks).toBe("TENANT_JWKS");
  });

  it("merges per-tenant passphrase_hash by name", () => {
    const raw: Record<string, unknown> = {
      tenants: [
        { name: "a.backlog.jp", default_space: "a.backlog.jp" },
        { name: "b.backlog.jp" },
      ],
    };
    mergeSecrets(raw, {
      tenants: {
        "a.backlog.jp": { passphrase_hash: "$2a$hashA" },
        "b.backlog.jp": { passphrase_hash: "$2a$hashB" },
      },
    });
    expect(raw.tenants).toEqual([
      {
        name: "a.backlog.jp",
        default_space: "a.backlog.jp",
        passphrase_hash: "$2a$hashA",
      },
      { name: "b.backlog.jp", passphrase_hash: "$2a$hashB" },
    ]);
  });

  it("does nothing when no matching secrets", () => {
    const raw: Record<string, unknown> = { backlog_app: { client_id: "cid" } };
    mergeSecrets(raw, {});
    expect(raw).toEqual({ backlog_app: { client_id: "cid" } });
  });
});

describe("selectConfigSource", () => {
  it("selects EnvConfigSource when RELAY_CONFIG is set", () => {
    const source = selectConfigSource({
      [CONFIG_ENV_VARS.RELAY_CONFIG]: "{}",
    } as NodeJS.ProcessEnv);
    expect(source).toBeInstanceOf(EnvConfigSource);
  });

  it("selects AwsConfigSource when CONFIG_PARAMETER_NAME is set", () => {
    const source = selectConfigSource({
      [CONFIG_ENV_VARS.CONFIG_PARAMETER_NAME]: "/backlog-relay/config",
    } as NodeJS.ProcessEnv);
    expect(source).toBeInstanceOf(AwsConfigSource);
  });

  it("prefers RELAY_CONFIG over CONFIG_PARAMETER_NAME", () => {
    const source = selectConfigSource({
      [CONFIG_ENV_VARS.RELAY_CONFIG]: "{}",
      [CONFIG_ENV_VARS.CONFIG_PARAMETER_NAME]: "/x",
    } as NodeJS.ProcessEnv);
    expect(source).toBeInstanceOf(EnvConfigSource);
  });

  it("throws when neither is set", () => {
    expect(() => selectConfigSource({} as NodeJS.ProcessEnv)).toThrow();
  });
});
