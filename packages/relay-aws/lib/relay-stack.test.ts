import * as cdk from "aws-cdk-lib";
import { Match, Template } from "aws-cdk-lib/assertions";
import { describe, expect, it } from "vitest";
import { RelayStack } from "./relay-stack.js";
import type { RelayConfig } from "./types.js";

const env = { account: "123456789012", region: "ap-northeast-1" };

/** MCP 有効（mcpEnabled = true）の最小構成。image.tag を明示して ECR 解決のネットワークアクセスを避ける。 */
const baseConfig: RelayConfig = {
  image: { tag: "1.0.0" },
  mcp: { spaces: [{ pattern: "*", writable: true }] },
};

function synth(config: RelayConfig): Template {
  const app = new cdk.App();
  const stack = new RelayStack(app, "TestRelayStack", { env, config });
  return Template.fromStack(stack);
}

describe("RelayStack SnapStart", () => {
  it("enabled: SnapStart on published versions, 1024MB, live alias, Function URL on the alias", () => {
    const template = synth({ ...baseConfig, snapStart: { enabled: true } });

    template.hasResourceProperties("AWS::Lambda::Function", {
      SnapStart: { ApplyOn: "PublishedVersions" },
      MemorySize: 1024,
    });
    template.hasResourceProperties("AWS::Lambda::Alias", { Name: "live" });
    template.hasResourceProperties("AWS::Lambda::Url", { Qualifier: "live" });
    template.hasResource("AWS::Lambda::Version", { DeletionPolicy: "Delete" });

    template.hasResourceProperties("AWS::Lambda::Function", {
      Environment: {
        Variables: Match.objectLike({
          AWS_LWA_SNAPSTART_BEFORE_CHECKPOINT_PATH: "/_lwa/snapstart/before",
          AWS_LWA_SNAPSTART_AFTER_RESTORE_PATH: "/_lwa/snapstart/after",
        }),
      },
    });

    // CloudFront OAC の invoke 権限は alias 側の Function URL を指す（関数本体を直接指さない）
    template.hasResourceProperties("AWS::Lambda::Permission", {
      Action: "lambda:InvokeFunctionUrl",
      FunctionName: {
        "Fn::GetAtt": [Match.stringLikeRegexp("^LiveAliasFunctionUrl"), "FunctionArn"],
      },
    });
  });

  it("disabled (omitted): no SnapStart, 1769MB, no alias, Function URL on the function", () => {
    const template = synth(baseConfig);

    const functions = template.findResources("AWS::Lambda::Function", {
      Properties: { MemorySize: 1769 },
    });
    expect(Object.keys(functions)).toHaveLength(1);
    const [fn] = Object.values(functions);
    expect(fn.Properties).not.toHaveProperty("SnapStart");
    expect(fn.Properties.Environment.Variables).not.toHaveProperty("AWS_LWA_SNAPSTART_BEFORE_CHECKPOINT_PATH");
    expect(fn.Properties.Environment.Variables).not.toHaveProperty("AWS_LWA_SNAPSTART_AFTER_RESTORE_PATH");

    template.resourceCountIs("AWS::Lambda::Alias", 0);

    const urls = Object.values(template.findResources("AWS::Lambda::Url"));
    expect(urls).toHaveLength(1);
    expect(urls[0].Properties).not.toHaveProperty("Qualifier");
  });

  it("explicit enabled: false behaves like omitted", () => {
    const template = synth({ ...baseConfig, snapStart: { enabled: false } });

    template.resourceCountIs("AWS::Lambda::Alias", 0);
    const urls = Object.values(template.findResources("AWS::Lambda::Url"));
    expect(urls[0].Properties).not.toHaveProperty("Qualifier");
  });
});
