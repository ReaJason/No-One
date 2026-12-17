import React, { createContext, useCallback, useContext, useMemo, useState } from 'react';

import type { ScrollLandmark, ScrollSearchMatch } from '@/components/ui/scroll-area';

interface PageScrollContextValue {
  landmarks: ScrollLandmark[];
  searchMatches: ScrollSearchMatch[];
  setLandmarks: (next: ScrollLandmark[]) => void;
  setSearchMatches: (next: ScrollSearchMatch[]) => void;
}

const PageScrollContext = createContext<PageScrollContextValue | null>(null);

export const PageScrollProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [landmarks, setLandmarksState] = useState<ScrollLandmark[]>([]);
  const [searchMatches, setSearchMatchesState] = useState<ScrollSearchMatch[]>([]);

  const setLandmarks = useCallback((next: ScrollLandmark[]) => {
    setLandmarksState(next);
  }, []);

  const setSearchMatches = useCallback((next: ScrollSearchMatch[]) => {
    setSearchMatchesState(next);
  }, []);

  const value = useMemo(
    () => ({ landmarks, searchMatches, setLandmarks, setSearchMatches }),
    [landmarks, searchMatches, setLandmarks, setSearchMatches]
  );

  return <PageScrollContext.Provider value={value}>{children}</PageScrollContext.Provider>;
};

export function usePageScrollRegistry(): PageScrollContextValue | null {
  return useContext(PageScrollContext);
}
