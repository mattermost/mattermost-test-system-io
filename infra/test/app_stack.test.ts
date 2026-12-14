/// <reference types="vitest" />
import * as cdk from "aws-cdk-lib";
import { Template } from "aws-cdk-lib/assertions";
import { NetworkingStack } from "../lib/stacks/networking_stack";
import { ProductionDataStack } from "../lib/stacks/production_data_stack";
import { StagingAppStack } from "../lib/stacks/staging_app_stack";
import { ProductionAppStack } from "../lib/stacks/production_app_stack";
import { APP_CONFIG, AppConfig } from "../lib/config";

const testConfig: AppConfig = {
  ...APP_CONFIG,
  route53ZoneId: "Z1234567890",
  certificateArn:
    "arn:aws:acm:us-east-1:123456789012:certificate/00000000-0000-0000-0000-000000000000",
};

const testEnv = { account: "123456789012", region: "us-east-1" };

function createTemplates(cfg: AppConfig = testConfig) {
  const app = new cdk.App({ context: { imageTag: "0.1.0-test123.beta" } });

  const networkingStack = new NetworkingStack(app, "TestNetworkingStack", {
    config: cfg,
    env: testEnv,
  });

  const productionDataStack = new ProductionDataStack(app, "TestProductionDataStack", {
    env: testEnv,
    projectName: cfg.projectName,
    vpc: networkingStack.vpc,
    appSecurityGroup: networkingStack.appSecurityGroup,
    production: cfg.production,
  });

  const stagingAppStack = new StagingAppStack(app, "TestStagingAppStack", {
    config: cfg,
    env: testEnv,
    vpc: networkingStack.vpc,
    alb: networkingStack.alb,
    httpsListener: networkingStack.httpsListener,
    appSecurityGroup: networkingStack.appSecurityGroup,
    hostedZone: networkingStack.hostedZone,
  });

  const productionAppStack = new ProductionAppStack(app, "TestProductionAppStack", {
    config: cfg,
    env: testEnv,
    vpc: networkingStack.vpc,
    alb: networkingStack.alb,
    httpsListener: networkingStack.httpsListener,
    appSecurityGroup: networkingStack.appSecurityGroup,
    hostedZone: networkingStack.hostedZone,
    rdsInstance: productionDataStack.rdsInstance,
    rdsSecret: productionDataStack.rdsSecret,
    rdsEndpoint: productionDataStack.rdsEndpoint,
    rdsDbName: productionDataStack.rdsDbName,
    rdsDbUsername: productionDataStack.rdsDbUsername,
    bucket: productionDataStack.bucket,
  });

  return {
    networking: Template.fromStack(networkingStack),
    productionData: Template.fromStack(productionDataStack),
    stagingApp: Template.fromStack(stagingAppStack),
    productionApp: Template.fromStack(productionAppStack),
  };
}

describe("Infrastructure", () => {
  let templates: ReturnType<typeof createTemplates>;

  beforeAll(() => {
    templates = createTemplates();
  });

  describe("NetworkingStack", () => {
    test("creates 1 VPC", () => {
      templates.networking.resourceCountIs("AWS::EC2::VPC", 1);
    });

    test("creates 1 ALB", () => {
      templates.networking.resourceCountIs("AWS::ElasticLoadBalancingV2::LoadBalancer", 1);
    });

    test("imports ACM certificate by ARN (no in-stack cert resource)", () => {
      // Re-introducing an in-stack Certificate would re-expose us to
      // CDK-version-drift forced replacements that stall in PENDING_VALIDATION.
      templates.networking.resourceCountIs("AWS::CertificateManager::Certificate", 0);
      templates.networking.hasResourceProperties("AWS::ElasticLoadBalancingV2::Listener", {
        Certificates: [{ CertificateArn: testConfig.certificateArn }],
      });
    });
  });

  describe("ProductionDataStack", () => {
    test("creates RDS PostgreSQL instance", () => {
      templates.productionData.hasResourceProperties("AWS::RDS::DBInstance", {
        Engine: "postgres",
      });
    });

    test("RDS uses gp3 storage", () => {
      templates.productionData.hasResourceProperties("AWS::RDS::DBInstance", {
        StorageType: "gp3",
      });
    });

    test("RDS exports the postgresql log to CloudWatch", () => {
      templates.productionData.hasResourceProperties("AWS::RDS::DBInstance", {
        EnableCloudwatchLogsExports: ["postgresql"],
      });
    });

    test("RDS is NOT publicly accessible (FR-030)", () => {
      templates.productionData.hasResourceProperties("AWS::RDS::DBInstance", {
        PubliclyAccessible: false,
      });
    });

    test("creates S3 bucket with public access blocked (FR-030)", () => {
      templates.productionData.hasResourceProperties("AWS::S3::Bucket", {
        PublicAccessBlockConfiguration: {
          BlockPublicAcls: true,
          BlockPublicPolicy: true,
          IgnorePublicAcls: true,
          RestrictPublicBuckets: true,
        },
      });
    });
  });

  describe("StagingAppStack", () => {
    test("creates 1 ECS cluster", () => {
      templates.stagingApp.resourceCountIs("AWS::ECS::Cluster", 1);
    });

    test("creates 2 ECS services (app + postgres)", () => {
      templates.stagingApp.resourceCountIs("AWS::ECS::Service", 2);
    });

    test("creates 1 ALB listener rule", () => {
      templates.stagingApp.resourceCountIs("AWS::ElasticLoadBalancingV2::ListenerRule", 1);
    });

    test("creates S3 bucket with public access blocked (FR-030)", () => {
      templates.stagingApp.hasResourceProperties("AWS::S3::Bucket", {
        PublicAccessBlockConfiguration: {
          BlockPublicAcls: true,
          BlockPublicPolicy: true,
          IgnorePublicAcls: true,
          RestrictPublicBuckets: true,
        },
      });
    });

    test("creates Cloud Map namespace", () => {
      templates.stagingApp.hasResourceProperties("AWS::ServiceDiscovery::PrivateDnsNamespace", {
        Name: "mattermost-test-io.internal",
      });
    });
  });

  describe("ProductionAppStack", () => {
    test("creates 1 ECS cluster", () => {
      templates.productionApp.resourceCountIs("AWS::ECS::Cluster", 1);
    });

    test("creates 1 ECS service (app only)", () => {
      templates.productionApp.resourceCountIs("AWS::ECS::Service", 1);
    });

    test("creates 1 ALB listener rule", () => {
      templates.productionApp.resourceCountIs("AWS::ElasticLoadBalancingV2::ListenerRule", 1);
    });
  });

  describe("Entra and CORS wiring", () => {
    const entra = {
      tenantId: "00000000-0000-4000-8000-000000000000",
      clientId: "11111111-1111-4111-8111-111111111111",
    };
    const entraConfig: AppConfig = {
      ...testConfig,
      staging: { ...testConfig.staging, entra },
      production: { ...testConfig.production, entra },
    };

    function containerDefinition(template: Template) {
      const [taskDef] = Object.values(template.findResources("AWS::ECS::TaskDefinition")).filter(
        (r) => JSON.stringify(r).includes("TSIO_SESSION_SECRET"),
      );
      return JSON.stringify(taskDef);
    }

    test("is off when Entra is unset", () => {
      const unset = createTemplates({
        ...testConfig,
        staging: { ...testConfig.staging, entra: undefined },
        production: { ...testConfig.production, entra: undefined },
      });
      for (const t of [unset.stagingApp, unset.productionApp]) {
        const body = containerDefinition(t);
        expect(body).not.toContain("TSIO_ENTRA_");
        expect(body).not.toContain("TSIO_CORS_ALLOWED_ORIGINS");
        expect(body).not.toContain("entra-client-cert");
      }
    });

    test("wires env, cert secret, CORS origin and redirect URL when set", () => {
      const withEntra = createTemplates(entraConfig);
      const cases = [
        [withEntra.stagingApp, testConfig.staging.subdomain],
        [withEntra.productionApp, testConfig.production.subdomain],
      ] as const;
      for (const [t, subdomain] of cases) {
        const body = containerDefinition(t);
        const origin = `https://${subdomain}.${testConfig.domainName}`;
        for (const name of [
          "TSIO_ENTRA_TENANT_ID",
          "TSIO_ENTRA_CLIENT_ID",
          "TSIO_ENTRA_REDIRECT_URL",
          "TSIO_ENTRA_CLIENT_CERT_PEM",
        ]) {
          expect(body).toContain(name);
        }
        expect(body).toContain(entra.tenantId);
        expect(body).toContain(entra.clientId);
        expect(body).toContain(`${origin}/api/v1/auth/entra/callback`);
        expect(body).toMatch(new RegExp(`TSIO_CORS_ALLOWED_ORIGINS[^}]*${origin}`));
        expect(body).toContain("entra-client-cert");
        expect(body.match(/TSIO_ENTRA_CLIENT_CERT_PEM/g)).toHaveLength(1);
      }
    });

    test("carries Entra with only the imageTag context", () => {
      const withEntra = createTemplates(entraConfig);
      expect(containerDefinition(withEntra.productionApp)).toContain("TSIO_ENTRA_TENANT_ID");
    });

    test("partial settings are rejected", () => {
      const partial: AppConfig = {
        ...testConfig,
        production: { ...testConfig.production, entra: { tenantId: entra.tenantId } },
      };
      expect(() => createTemplates(partial)).toThrow(/must be set together/);
    });

    test("non-lowercase-GUID tenantId is rejected", () => {
      const bad: AppConfig = {
        ...testConfig,
        staging: {
          ...testConfig.staging,
          entra: { tenantId: "contoso", clientId: entra.clientId },
        },
      };
      expect(() => createTemplates(bad)).toThrow(/lowercase GUID/);
    });
  });
});
