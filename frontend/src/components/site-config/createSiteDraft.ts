import type { RuntimeType, SiteProxyMode } from '@/types';

export interface CreateSiteDraftKeyValue {
  name: string;
  value: string;
}

export interface CreateSiteFormDraft {
  name: string;
  groupId: string;
  runtime: RuntimeType;
  endpoint: string;
  proxyMode: SiteProxyMode;
  proxyUrl: string;
  proxySiteId: string;
  tlsVerify: boolean;
  caCertPem: string;
  tlsFingerprint: string;
  tlsJa3: string;
  showAdvancedTLS: boolean;
  headerRows: CreateSiteDraftKeyValue[];
  showCustomHeaders: boolean;
  queryParamRows: CreateSiteDraftKeyValue[];
  showCustomQueryParams: boolean;
  trafficProfileJSON: string;
  selectedTrafficProfileID: string;
  trafficProfileMode: 'structured' | 'json';
  showTrafficProfile: boolean;
  relayPipelineId?: string;
  relayVars?: Record<string, string>;
  relayVarsByPipeline?: Record<string, Record<string, string>>;
  showAdvanced: boolean;
}

let stashedDraft: CreateSiteFormDraft | null = null;

function cloneStringRecord(rec?: Record<string, string>): Record<string, string> {
  return rec ? { ...rec } : {};
}

function cloneNestedStringRecord(
  map?: Record<string, Record<string, string>>
): Record<string, Record<string, string>> {
  const out: Record<string, Record<string, string>> = {};
  if (!map) return out;
  for (const [k, v] of Object.entries(map)) {
    out[k] = { ...v };
  }
  return out;
}

function cloneDraft(draft: CreateSiteFormDraft): CreateSiteFormDraft {
  return {
    ...draft,
    headerRows: draft.headerRows.map((row) => ({ name: row.name, value: row.value })),
    queryParamRows: draft.queryParamRows.map((row) => ({ name: row.name, value: row.value })),
    relayPipelineId: draft.relayPipelineId ?? '',
    relayVars: cloneStringRecord(draft.relayVars),
    relayVarsByPipeline: cloneNestedStringRecord(draft.relayVarsByPipeline),
  };
}

export function stashCreateSiteDraft(draft: CreateSiteFormDraft): void {
  stashedDraft = cloneDraft(draft);
}

export function peekCreateSiteDraft(): CreateSiteFormDraft | null {
  return stashedDraft ? cloneDraft(stashedDraft) : null;
}

export function consumeCreateSiteDraft(): CreateSiteFormDraft | null {
  if (!stashedDraft) return null;
  const current = cloneDraft(stashedDraft);
  stashedDraft = null;
  return current;
}

export function clearCreateSiteDraft(): void {
  stashedDraft = null;
}
