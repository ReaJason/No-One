import type {
  SiteDatabasePreferences,
  SiteDiagnosticsPreferences,
  SiteFilesPreferences,
  SiteHTTPRepeaterPreferences,
  SitePortScanPreferences,
  SiteProcNetPreferences,
  SiteTerminalPreferences,
  SiteTransferPreferences,
  SiteWorkspacePreferences,
} from '../../types';

function mergeSection<T extends object>(
  current: T | undefined,
  patch: T | undefined
): T | undefined {
  if (!patch) return current;
  const next: Record<string, unknown> = current ? { ...current } : {};
  for (const [key, value] of Object.entries(patch)) {
    if (value !== undefined) {
      next[key] = value;
    }
  }
  return Object.keys(next).length > 0 ? (next as T) : undefined;
}

export function mergeSiteWorkspacePreferences(
  current: SiteWorkspacePreferences,
  patch: SiteWorkspacePreferences
): SiteWorkspacePreferences {
  let mergedDatabase = mergeSection<SiteDatabasePreferences>(current.database, patch.database);
  if (
    mergedDatabase &&
    current.database?.connection_contexts &&
    patch.database?.connection_contexts
  ) {
    mergedDatabase = {
      ...mergedDatabase,
      connection_contexts: {
        ...current.database.connection_contexts,
        ...patch.database.connection_contexts,
      },
    };
  }
  let mergedFiles = mergeSection<SiteFilesPreferences>(current.files, patch.files);
  if (mergedFiles && (current.files?.transfer || patch.files?.transfer)) {
    const mergedTransfer = mergeSection<SiteTransferPreferences>(
      current.files?.transfer,
      patch.files?.transfer
    );
    mergedFiles = {
      ...mergedFiles,
      ...(mergedTransfer !== undefined ? { transfer: mergedTransfer } : {}),
    };
  }
  return {
    site_id: patch.site_id ?? current.site_id,
    diagnostics: mergeSection<SiteDiagnosticsPreferences>(current.diagnostics, patch.diagnostics),
    files: mergedFiles,
    terminal: mergeSection<SiteTerminalPreferences>(current.terminal, patch.terminal),
    portscan: mergeSection<SitePortScanPreferences>(current.portscan, patch.portscan),
    procnet: mergeSection<SiteProcNetPreferences>(current.procnet, patch.procnet),
    http_repeater: mergeSection<SiteHTTPRepeaterPreferences>(
      current.http_repeater,
      patch.http_repeater
    ),
    ...(mergedDatabase !== undefined ? { database: mergedDatabase } : {}),
    updated_at: patch.updated_at ?? current.updated_at,
  };
}

function revertSection<T extends object>(
  current: T | undefined,
  previous: T | undefined,
  patch: T | undefined
): T | undefined {
  if (!patch) return current;
  const next: Record<string, unknown> = current ? { ...current } : {};
  const prevRecord = (previous ?? {}) as Record<string, unknown>;
  for (const [key, value] of Object.entries(patch)) {
    if (value === undefined) continue;
    if (key in prevRecord && prevRecord[key] !== undefined) {
      next[key] = prevRecord[key];
    } else {
      delete next[key];
    }
  }
  return Object.keys(next).length > 0 ? (next as T) : undefined;
}

export function revertSiteWorkspacePreferences(
  current: SiteWorkspacePreferences,
  previous: SiteWorkspacePreferences,
  patch: SiteWorkspacePreferences
): SiteWorkspacePreferences {
  const revertedDatabase = revertSection<SiteDatabasePreferences>(
    current.database,
    previous.database,
    patch.database
  );
  let revertedFiles = revertSection<SiteFilesPreferences>(
    current.files,
    previous.files,
    patch.files
  );
  if (patch.files?.transfer) {
    const revertedTransfer = revertSection<SiteTransferPreferences>(
      current.files?.transfer,
      previous.files?.transfer,
      patch.files.transfer
    );
    if (revertedFiles) {
      revertedFiles = { ...revertedFiles };
      if (revertedTransfer !== undefined) {
        revertedFiles.transfer = revertedTransfer;
      } else {
        delete revertedFiles.transfer;
      }
      if (Object.keys(revertedFiles).length === 0) {
        revertedFiles = undefined;
      }
    }
  }
  return {
    site_id: current.site_id ?? previous.site_id,
    diagnostics: revertSection<SiteDiagnosticsPreferences>(
      current.diagnostics,
      previous.diagnostics,
      patch.diagnostics
    ),
    files: revertedFiles,
    terminal: revertSection<SiteTerminalPreferences>(
      current.terminal,
      previous.terminal,
      patch.terminal
    ),
    portscan: revertSection<SitePortScanPreferences>(
      current.portscan,
      previous.portscan,
      patch.portscan
    ),
    procnet: revertSection<SiteProcNetPreferences>(
      current.procnet,
      previous.procnet,
      patch.procnet
    ),
    http_repeater: revertSection<SiteHTTPRepeaterPreferences>(
      current.http_repeater,
      previous.http_repeater,
      patch.http_repeater
    ),
    ...(revertedDatabase !== undefined ? { database: revertedDatabase } : {}),
    updated_at: current.updated_at ?? previous.updated_at,
  };
}

export function hasAnySitePreferencesPatch(patch: SiteWorkspacePreferences): boolean {
  const sections = [
    patch.diagnostics,
    patch.files,
    patch.terminal,
    patch.portscan,
    patch.procnet,
    patch.http_repeater,
    patch.database,
  ];
  return sections.some(
    (section) =>
      section !== undefined && Object.values(section).some((value) => value !== undefined)
  );
}

export function hasPersistedPortScanPreferences(prefs?: SitePortScanPreferences): boolean {
  if (!prefs) return false;
  return (
    prefs.target_ip !== undefined ||
    prefs.include_common !== undefined ||
    prefs.ports_expr !== undefined ||
    prefs.timeout_ms !== undefined ||
    prefs.concurrency !== undefined
  );
}
