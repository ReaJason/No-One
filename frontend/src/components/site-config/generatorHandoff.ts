import type { RuntimeType } from '@/types';

export interface GeneratorHandoffPayload {
  runtime?: RuntimeType;
  profileId?: string;
}

let pendingHandoff: GeneratorHandoffPayload | null = null;

export function setPendingGeneratorHandoff(payload: GeneratorHandoffPayload): void {
  pendingHandoff = { ...payload };
}

export function consumePendingGeneratorHandoff(): GeneratorHandoffPayload | null {
  const current = pendingHandoff;
  pendingHandoff = null;
  return current;
}
