import { IConstruct } from "constructs";

export interface EntraSettings {
  readonly tenantId: string;
  readonly clientId: string;
  readonly redirectUrl: string;
}

function ctx(node: IConstruct["node"], key: string): string | undefined {
  const value = node.tryGetContext(key);
  return typeof value === "string" && value !== "" ? value : undefined;
}

export function readEntraSettings(node: IConstruct["node"]): EntraSettings | undefined {
  const keys = ["entraTenantId", "entraClientId", "entraRedirectUrl"] as const;
  const [tenantId, clientId, redirectUrl] = keys.map((k) => ctx(node, k));
  if (!tenantId && !clientId && !redirectUrl) {
    return undefined;
  }
  if (!tenantId || !clientId || !redirectUrl) {
    throw new Error(
      "entraTenantId, entraClientId and entraRedirectUrl context variables must be set together",
    );
  }
  return { tenantId, clientId, redirectUrl };
}

export function readCorsAllowedOrigins(node: IConstruct["node"]): string | undefined {
  return ctx(node, "corsAllowedOrigins");
}
