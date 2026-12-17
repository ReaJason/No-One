import React, { createContext, useCallback, useContext, useMemo, useState } from 'react';

import type { ScrollLandmark, ScrollSearchMatch } from '@/components/ui/scroll-area';

interface PageScrollStateValue {
  landmarks: ScrollLandmark[];
  searchMatches: ScrollSearchMatch[];
}

interface PageScrollActionsValue {
  setLandmarks: (next: ScrollLandmark[]) => void;
  setSearchMatches: (next: ScrollSearchMatch[]) => void;
}

interface PageScrollContextValue extends PageScrollStateValue, PageScrollActionsValue {}

const PageScrollStateContext = createContext<PageScrollStateValue | null>(null);
const PageScrollActionsContext = createContext<PageScrollActionsValue | null>(null);

export const PageScrollProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [landmarks, setLandmarksState] = useState<ScrollLandmark[]>([]);
  const [searchMatches, setSearchMatchesState] = useState<ScrollSearchMatch[]>([]);

  const setLandmarks = useCallback((next: ScrollLandmark[]) => {
    setLandmarksState((prev) => (prev.length === 0 && next.length === 0 ? prev : next));
  }, []);

  const setSearchMatches = useCallback((next: ScrollSearchMatch[]) => {
    setSearchMatchesState((prev) => (prev.length === 0 && next.length === 0 ? prev : next));
  }, []);

  const actions = useMemo(
    () => ({ setLandmarks, setSearchMatches }),
    [setLandmarks, setSearchMatches]
  );

  const state = useMemo(() => ({ landmarks, searchMatches }), [landmarks, searchMatches]);

  return (
    <PageScrollActionsContext.Provider value={actions}>
      <PageScrollStateContext.Provider value={state}>{children}</PageScrollStateContext.Provider>
    </PageScrollActionsContext.Provider>
  );
};

export function usePageScrollActions(): PageScrollActionsValue | null {
  return useContext(PageScrollActionsContext);
}

export function usePageScrollRegistry(): PageScrollContextValue | null {
  const state = useContext(PageScrollStateContext);
  const actions = useContext(PageScrollActionsContext);
  return useMemo(() => (state && actions ? { ...state, ...actions } : null), [state, actions]);
}
