import { useCallback, useEffect, useRef, useState } from 'react';

import { api } from '@/api';
import {
  hasAnySitePreferencesPatch,
  mergeSiteWorkspacePreferences,
  revertSiteWorkspacePreferences,
} from '@/lib/site/sitePreferences';
import { postSyncMessage, subscribeSyncMessages } from '@/lib/windowSync';
import type { SiteWorkspacePreferences } from '@/types';

export interface SitePreferencesController {
  preferences: SiteWorkspacePreferences;
  loaded: boolean;
  error: unknown;
  refresh: () => Promise<SiteWorkspacePreferences | null>;
  applyServerPreferences: (next: SiteWorkspacePreferences) => void;
  updatePreferences: (patch: SiteWorkspacePreferences) => Promise<SiteWorkspacePreferences | null>;
}

export function useSitePreferences(siteId: string): SitePreferencesController {
  const [preferences, setPreferences] = useState<SiteWorkspacePreferences>(() => ({
    site_id: siteId,
  }));
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const siteIdRef = useRef(siteId);
  siteIdRef.current = siteId;
  const preferencesRef = useRef<SiteWorkspacePreferences>({ site_id: siteId });
  const loadSeqRef = useRef(0);
  const saveSeqRef = useRef(0);
  const saveQueueRef = useRef<Promise<void>>(Promise.resolve());

  const applyServerPreferences = useCallback((next: SiteWorkspacePreferences) => {
    const normalized: SiteWorkspacePreferences = {
      ...next,
      site_id: next.site_id || siteIdRef.current,
    };
    preferencesRef.current = normalized;
    setPreferences(normalized);
    setError(null);
    setLoaded(true);
  }, []);

  const refresh = useCallback(async (): Promise<SiteWorkspacePreferences | null> => {
    const targetSiteId = siteId;
    const seq = ++loadSeqRef.current;
    try {
      const res = await api.getSitePreferences(targetSiteId);
      if (seq !== loadSeqRef.current || siteIdRef.current !== targetSiteId) return null;
      const next = res.preferences ?? { site_id: targetSiteId };
      applyServerPreferences(next);
      return next;
    } catch (err) {
      if (seq !== loadSeqRef.current || siteIdRef.current !== targetSiteId) return null;
      setError(err);
      setLoaded(true);
      return null;
    }
  }, [applyServerPreferences, siteId]);

  useEffect(() => {
    loadSeqRef.current += 1;
    saveSeqRef.current += 1;
    saveQueueRef.current = Promise.resolve();
    const initial: SiteWorkspacePreferences = { site_id: siteId };
    preferencesRef.current = initial;
    setPreferences(initial);
    setError(null);
    setLoaded(false);
  }, [siteId]);

  useEffect(() => {
    return subscribeSyncMessages((msg) => {
      if (msg.type === 'site-preferences-changed' && msg.siteId === siteId) {
        void refresh();
      }
    });
  }, [refresh, siteId]);

  const updatePreferences = useCallback(
    (patch: SiteWorkspacePreferences): Promise<SiteWorkspacePreferences | null> => {
      if (!hasAnySitePreferencesPatch(patch)) {
        return Promise.resolve(preferencesRef.current);
      }
      const targetSiteId = siteId;
      const previous = preferencesRef.current;
      const optimistic = mergeSiteWorkspacePreferences(previous, patch);
      preferencesRef.current = optimistic;
      setPreferences(optimistic);

      const seq = ++saveSeqRef.current;
      const run = async (): Promise<SiteWorkspacePreferences | null> => {
        try {
          const res = await api.updateSitePreferences(targetSiteId, patch);
          const saved = res.preferences ?? optimistic;
          postSyncMessage({ type: 'site-preferences-changed', siteId: targetSiteId });
          if (seq === saveSeqRef.current && siteIdRef.current === targetSiteId) {
            preferencesRef.current = saved;
            setPreferences(saved);
            setError(null);
            setLoaded(true);
          }
          return saved;
        } catch (err) {
          if (siteIdRef.current === targetSiteId) {
            const reverted = revertSiteWorkspacePreferences(
              preferencesRef.current,
              previous,
              patch
            );
            preferencesRef.current = reverted;
            setPreferences(reverted);
            if (seq === saveSeqRef.current) {
              setError(err);
            }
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
    [siteId]
  );

  return {
    preferences,
    loaded,
    error,
    refresh,
    applyServerPreferences,
    updatePreferences,
  };
}
