import { useCallback, useEffect, useRef, useState } from 'react';

import { api } from '@/api';
import { postSyncMessage, subscribeSyncMessages } from '@/lib/windowSync';
import type {
  PrivilegeChainAttempt,
  PrivilegeElevateRequest,
  PrivilegeElevateResponse,
  PrivilegePreferences,
  PrivilegePreferencesUpdate,
  PrivilegeView,
} from '@/types';

export type PrivilegeBusyAction = 'idle' | 'elevating' | 'unelevating';

export interface SitePrivilegeController {
  view: PrivilegeView | null;
  preferences: PrivilegePreferences;
  attempts: PrivilegeChainAttempt[];
  loading: boolean;
  busy: PrivilegeBusyAction;
  error: unknown;
  refresh: () => Promise<PrivilegeView | null>;
  elevate: (request: PrivilegeElevateRequest) => Promise<PrivilegeElevateResponse | null>;
  unelevate: () => Promise<PrivilegeView | null>;
  savePreferences: (update: PrivilegePreferencesUpdate) => Promise<PrivilegePreferences | null>;
}

function defaultPreferences(): PrivilegePreferences {
  return {
    command_identity: 'original',
    selected_chains: [],
    allow_file_drop: false,
  };
}

function normalizePreferences(raw?: Partial<PrivilegePreferences> | null): PrivilegePreferences {
  return {
    command_identity: raw?.command_identity === 'elevated' ? 'elevated' : 'original',
    selected_chains: Array.isArray(raw?.selected_chains) ? [...raw.selected_chains] : [],
    allow_file_drop: Boolean(raw?.allow_file_drop),
    updated_at: raw?.updated_at,
  };
}

function applyPreferencesUpdate(
  current: PrivilegePreferences,
  update: PrivilegePreferencesUpdate
): PrivilegePreferences {
  return {
    command_identity: update.command_identity ?? current.command_identity,
    selected_chains:
      update.selected_chains !== undefined ? [...update.selected_chains] : current.selected_chains,
    allow_file_drop: update.allow_file_drop ?? current.allow_file_drop,
    updated_at: current.updated_at,
  };
}

function revertPreferencesUpdate(
  current: PrivilegePreferences,
  previous: PrivilegePreferences,
  update: PrivilegePreferencesUpdate
): PrivilegePreferences {
  const revert: PrivilegePreferencesUpdate = {};
  if (update.command_identity !== undefined) {
    revert.command_identity = previous.command_identity;
  }
  if (update.selected_chains !== undefined) {
    revert.selected_chains = previous.selected_chains;
  }
  if (update.allow_file_drop !== undefined) {
    revert.allow_file_drop = previous.allow_file_drop;
  }
  return applyPreferencesUpdate(current, revert);
}

export function useSitePrivilege(siteId: string, enabled: boolean): SitePrivilegeController {
  const [view, setView] = useState<PrivilegeView | null>(null);
  const [preferences, setPreferences] = useState<PrivilegePreferences>(defaultPreferences);
  const [attempts, setAttempts] = useState<PrivilegeChainAttempt[]>([]);
  const [loading, setLoading] = useState(enabled);
  const [busy, setBusy] = useState<PrivilegeBusyAction>('idle');
  const [error, setError] = useState<unknown>(null);
  const requestSeqRef = useRef(0);
  const busyRef = useRef<PrivilegeBusyAction>('idle');
  const preferencesRef = useRef<PrivilegePreferences>(defaultPreferences());
  const saveSeqRef = useRef(0);
  const saveQueueRef = useRef<Promise<void>>(Promise.resolve());

  const applyPreferences = useCallback((next: PrivilegePreferences) => {
    const normalized = normalizePreferences(next);
    preferencesRef.current = normalized;
    setPreferences(normalized);
    setView((prev) => (prev ? { ...prev, preferences: normalized } : prev));
  }, []);

  const load = useCallback(async (): Promise<PrivilegeView | null> => {
    const seq = ++requestSeqRef.current;
    if (!enabled) {
      setView(null);
      setAttempts([]);
      setLoading(false);
      setError(null);
      applyPreferences(defaultPreferences());
      return null;
    }
    setLoading(true);
    try {
      const next = await api.getSitePrivilege(siteId);
      if (seq !== requestSeqRef.current) return null;
      setView(next);
      if (next.preferences) {
        applyPreferences(next.preferences);
      }
      setError(null);
      return next;
    } catch (err) {
      if (seq === requestSeqRef.current) {
        setError(err);
      }
      return null;
    } finally {
      if (seq === requestSeqRef.current) {
        setLoading(false);
      }
    }
  }, [applyPreferences, enabled, siteId]);

  useEffect(() => {
    saveSeqRef.current += 1;
    saveQueueRef.current = Promise.resolve();
    preferencesRef.current = defaultPreferences();
    setPreferences(defaultPreferences());
    setView(null);
    setAttempts([]);
    setError(null);
    void load();
    return () => {
      requestSeqRef.current += 1;
    };
  }, [load, siteId]);

  useEffect(() => {
    if (!enabled) return;
    return subscribeSyncMessages((message) => {
      if (message.type === 'privilege-changed' && message.siteId === siteId) {
        void load();
      }
    });
  }, [enabled, load, siteId]);

  const elevate = useCallback(
    async (request: PrivilegeElevateRequest): Promise<PrivilegeElevateResponse | null> => {
      if (!enabled || busyRef.current !== 'idle') return null;
      busyRef.current = 'elevating';
      setBusy('elevating');
      setError(null);
      try {
        const response = await api.elevateSitePrivilege(siteId, request);
        setView(response);
        setAttempts(response.attempts ?? []);
        if (response.preferences) {
          applyPreferences(response.preferences);
        }
        postSyncMessage({ type: 'privilege-changed', siteId });
        return response;
      } catch (err) {
        setError(err);
        return null;
      } finally {
        busyRef.current = 'idle';
        setBusy('idle');
      }
    },
    [applyPreferences, enabled, siteId]
  );

  const unelevate = useCallback(async (): Promise<PrivilegeView | null> => {
    if (!enabled || busyRef.current !== 'idle') return null;
    busyRef.current = 'unelevating';
    setBusy('unelevating');
    setError(null);
    try {
      const next = await api.unelevateSitePrivilege(siteId);
      setView(next);
      setAttempts([]);
      if (next.preferences) {
        applyPreferences(next.preferences);
      }
      postSyncMessage({ type: 'privilege-changed', siteId });
      return next;
    } catch (err) {
      setError(err);
      return null;
    } finally {
      busyRef.current = 'idle';
      setBusy('idle');
    }
  }, [applyPreferences, enabled, siteId]);

  const savePreferences = useCallback(
    (update: PrivilegePreferencesUpdate): Promise<PrivilegePreferences | null> => {
      if (!enabled) return Promise.resolve(null);
      const previous = preferencesRef.current;
      applyPreferences(applyPreferencesUpdate(previous, update));
      const seq = ++saveSeqRef.current;
      const run = async (): Promise<PrivilegePreferences | null> => {
        try {
          const saved = await api.updateSitePrivilegePreferences(siteId, update);
          const normalized = normalizePreferences(saved);
          postSyncMessage({ type: 'privilege-changed', siteId });
          if (seq === saveSeqRef.current) {
            applyPreferences(normalized);
            setError(null);
          }
          return normalized;
        } catch (err) {
          if (seq === saveSeqRef.current) {
            setError(err);
            applyPreferences(revertPreferencesUpdate(preferencesRef.current, previous, update));
          }
          return null;
        }
      };
      const queued = saveQueueRef.current.then(run, run);
      saveQueueRef.current = queued.then(
        () => undefined,
        () => undefined
      );
      return queued;
    },
    [applyPreferences, enabled, siteId]
  );

  return {
    view,
    preferences,
    attempts,
    loading,
    busy,
    error,
    refresh: load,
    elevate,
    unelevate,
    savePreferences,
  };
}
