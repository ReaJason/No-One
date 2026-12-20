import type {
  DatabaseConnection,
  DatabaseConnectionInput,
  DiscoveredDatabaseCandidate,
} from '@/types';

export type SiteInspectorGroupKey =
  | 'runtime_pool'
  | 'env_var'
  | 'config_file'
  | 'local_db_file'
  | 'other';

export interface SiteInspectorCandidateGroup {
  key: SiteInspectorGroupKey;
  candidates: DiscoveredDatabaseCandidate[];
}

const GROUP_ORDER: readonly SiteInspectorGroupKey[] = [
  'runtime_pool',
  'env_var',
  'config_file',
  'local_db_file',
  'other',
];

export function classifyCandidateSourceGroup(sourceType: string): SiteInspectorGroupKey {
  switch (sourceType) {
    case 'memory_pool':
    case 'jndi':
      return 'runtime_pool';
    case 'env_var':
      return 'env_var';
    case 'framework_config':
    case 'config_file':
      return 'config_file';
    case 'local_db_file':
      return 'local_db_file';
    default:
      return 'other';
  }
}

export function groupDiscoveredCandidates(
  candidates: readonly DiscoveredDatabaseCandidate[]
): SiteInspectorCandidateGroup[] {
  const buckets = new Map<SiteInspectorGroupKey, DiscoveredDatabaseCandidate[]>();
  for (const key of GROUP_ORDER) {
    buckets.set(key, []);
  }
  for (const candidate of candidates) {
    const key = classifyCandidateSourceGroup(candidate.source_type);
    buckets.get(key)!.push(candidate);
  }
  const result: SiteInspectorCandidateGroup[] = [];
  for (const key of GROUP_ORDER) {
    const list = buckets.get(key)!;
    if (list.length > 0) {
      result.push({ key, candidates: list });
    }
  }
  return result;
}

export function resolveUniqueConnectionName(
  preferredName: string,
  existingNames: ReadonlySet<string>
): string {
  const base = preferredName.trim() || 'discovered-db';
  const lowered = new Set<string>();
  for (const name of existingNames) {
    const trimmed = name.trim().toLowerCase();
    if (trimmed) lowered.add(trimmed);
  }
  if (!lowered.has(base.toLowerCase())) {
    return base;
  }
  let suffix = 2;
  while (lowered.has(`${base} (${suffix})`.toLowerCase())) {
    suffix++;
  }
  return `${base} (${suffix})`;
}

export function buildCandidateConnectionInput(
  candidate: DiscoveredDatabaseCandidate,
  existingNames: ReadonlySet<string>
): DatabaseConnectionInput {
  const suggested = candidate.suggested_config;
  const fallbackBaseName =
    suggested?.name?.trim() ||
    candidate.name_hint?.trim() ||
    `${candidate.engine}-${candidate.database || candidate.host || candidate.path || candidate.id}`;
  const uniqueName = resolveUniqueConnectionName(fallbackBaseName, existingNames);

  const javaOpts =
    suggested?.java || candidate.driver_class || candidate.driver_libs?.length
      ? {
          ...suggested?.java,
          driver_class: suggested?.java?.driver_class ?? candidate.driver_class,
          driver_libs:
            suggested?.java?.driver_libs && suggested.java.driver_libs.length > 0
              ? suggested.java.driver_libs
              : candidate.driver_libs && candidate.driver_libs.length > 0
                ? candidate.driver_libs
                : undefined,
        }
      : undefined;

  return {
    ...suggested,
    name: uniqueName,
    engine: suggested?.engine ?? candidate.engine,
    host: suggested?.host ?? candidate.host,
    port: suggested?.port ?? candidate.port,
    database: suggested?.database ?? candidate.database,
    schema: suggested?.schema ?? candidate.schema,
    path: suggested?.path ?? candidate.path,
    username: suggested?.username ?? candidate.username,
    password: suggested?.password ?? candidate.password,
    url_override: suggested?.url_override ?? candidate.url,
    connection_string_override:
      suggested?.connection_string_override ?? candidate.connection_string,
    properties: suggested?.properties ?? candidate.properties,
    java: javaOpts,
  };
}

export function resolveCandidateSavedConnectionId(
  candidate: DiscoveredDatabaseCandidate,
  sessionSavedByCandidateId: ReadonlyMap<string, string>,
  existingConnections: readonly DatabaseConnection[]
): string | null {
  const sessionId = sessionSavedByCandidateId.get(candidate.id);
  if (sessionId) {
    return sessionId;
  }
  if (candidate.matched_connection_id) {
    if (existingConnections.some((c) => c.id === candidate.matched_connection_id)) {
      return candidate.matched_connection_id;
    }
    if (candidate.already_saved) {
      return candidate.matched_connection_id;
    }
  }
  return null;
}

export function isCandidateSaved(
  candidate: DiscoveredDatabaseCandidate,
  sessionSavedByCandidateId: ReadonlyMap<string, string>,
  existingConnections: readonly DatabaseConnection[]
): boolean {
  if (sessionSavedByCandidateId.has(candidate.id)) return true;
  if (candidate.already_saved) return true;
  if (
    candidate.matched_connection_id &&
    existingConnections.some((c) => c.id === candidate.matched_connection_id)
  ) {
    return true;
  }
  return false;
}

export interface ScanRequestTracker {
  begin: () => { seq: number; signal: AbortSignal };
  cancel: () => void;
  isCurrent: (seq: number, signal?: AbortSignal) => boolean;
}

export function createScanRequestTracker(): ScanRequestTracker {
  let seq = 0;
  let controller: AbortController | null = null;

  return {
    begin() {
      controller?.abort();
      controller = new AbortController();
      seq += 1;
      return { seq, signal: controller.signal };
    },
    cancel() {
      seq += 1;
      controller?.abort();
      controller = null;
    },
    isCurrent(candidateSeq: number, signal?: AbortSignal) {
      return candidateSeq === seq && !signal?.aborted;
    },
  };
}

export interface BatchImportFailure {
  candidateId: string;
  name: string;
  error: unknown;
}

export interface BatchImportResult {
  imported: DatabaseConnection[];
  failed: BatchImportFailure[];
  firstImported: DatabaseConnection | null;
  savedMap: Map<string, string>;
}

function isDuplicateNameError(err: unknown): boolean {
  if (!err || typeof err !== 'object') return false;
  const code = 'code' in err && typeof err.code === 'string' ? err.code.toLowerCase() : '';
  const msg = 'message' in err && typeof err.message === 'string' ? err.message.toLowerCase() : '';
  return (
    code.includes('duplicate') ||
    code.includes('already_exists') ||
    code === 'conflict' ||
    /already exists|duplicate.*name|unique constraint/i.test(msg)
  );
}

export async function importUnsavedCandidates(params: {
  candidates: readonly DiscoveredDatabaseCandidate[];
  existingConnections: readonly DatabaseConnection[];
  sessionSavedByCandidateId: ReadonlyMap<string, string>;
  createConnection: (input: DatabaseConnectionInput) => Promise<DatabaseConnection>;
  shouldContinue?: () => boolean;
  onImportedEach?: (candidate: DiscoveredDatabaseCandidate, conn: DatabaseConnection) => void;
}): Promise<BatchImportResult> {
  const {
    candidates,
    existingConnections,
    sessionSavedByCandidateId,
    createConnection,
    shouldContinue = () => true,
    onImportedEach,
  } = params;

  const usedNames = new Set<string>(existingConnections.map((c) => c.name));
  const savedMap = new Map<string, string>(sessionSavedByCandidateId);
  const imported: DatabaseConnection[] = [];
  const failed: BatchImportFailure[] = [];

  for (const candidate of candidates) {
    if (!shouldContinue()) break;
    if (isCandidateSaved(candidate, savedMap, existingConnections)) {
      continue;
    }

    let payload = buildCandidateConnectionInput(candidate, usedNames);
    usedNames.add(payload.name);

    let created: DatabaseConnection | null = null;
    let lastError: unknown = null;

    for (let attempt = 0; attempt < 3; attempt++) {
      if (!shouldContinue()) break;
      try {
        created = await createConnection(payload);
        lastError = null;
        break;
      } catch (err) {
        lastError = err;
        if (isDuplicateNameError(err) && attempt < 2) {
          payload = buildCandidateConnectionInput(candidate, usedNames);
          usedNames.add(payload.name);
          continue;
        }
        break;
      }
    }

    if (!shouldContinue()) break;

    if (created) {
      usedNames.add(created.name);
      savedMap.set(candidate.id, created.id);
      imported.push(created);
      onImportedEach?.(candidate, created);
    } else if (lastError !== null) {
      failed.push({
        candidateId: candidate.id,
        name: payload.name,
        error: lastError,
      });
    }
  }

  return {
    imported,
    failed,
    firstImported: imported[0] ?? null,
    savedMap,
  };
}
