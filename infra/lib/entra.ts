export interface EntraEnvConfig {
  readonly tenantId?: string;
  readonly clientId?: string;
}

export interface EntraSettings {
  readonly tenantId: string;
  readonly clientId: string;
  readonly redirectUrl: string;
  readonly publicOrigin: string;
}

const LOWERCASE_GUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

export function resolveEntra(
  entra: EntraEnvConfig | undefined,
  subdomain: string,
  domainName: string,
): EntraSettings | undefined {
  const tenantId = entra?.tenantId || undefined;
  const clientId = entra?.clientId || undefined;
  if (!tenantId && !clientId) {
    return undefined;
  }
  if (!tenantId || !clientId) {
    throw new Error("entra tenantId and clientId must be set together");
  }
  if (!LOWERCASE_GUID.test(tenantId)) {
    throw new Error("entra tenantId must be a lowercase GUID");
  }
  const publicOrigin = `https://${subdomain}.${domainName}`;
  return {
    tenantId,
    clientId,
    redirectUrl: `${publicOrigin}/api/v1/auth/entra/callback`,
    publicOrigin,
  };
}
