import { createContext, useContext, useEffect, useMemo, useRef, type ReactNode } from 'react';

interface TabActiveRegistry {
  getActiveKey: () => string | null;
  subscribe: (key: string, listener: (active: boolean) => void) => () => void;
}

const TabActiveContext = createContext<TabActiveRegistry | null>(null);

export function TabActiveProvider({
  activeKey,
  children,
}: {
  activeKey: string | null;
  children: ReactNode;
}) {
  const activeKeyRef = useRef<string | null>(activeKey);
  const prevKeyRef = useRef<string | null>(activeKey);
  const listenersRef = useRef(new Map<string, Set<(active: boolean) => void>>());

  activeKeyRef.current = activeKey;

  const registry = useMemo<TabActiveRegistry>(
    () => ({
      getActiveKey: () => activeKeyRef.current,
      subscribe: (key, listener) => {
        let bucket = listenersRef.current.get(key);
        if (!bucket) {
          bucket = new Set();
          listenersRef.current.set(key, bucket);
        }
        bucket.add(listener);
        return () => {
          bucket?.delete(listener);
          if (bucket && bucket.size === 0) {
            listenersRef.current.delete(key);
          }
        };
      },
    }),
    []
  );

  useEffect(() => {
    const prev = prevKeyRef.current;
    prevKeyRef.current = activeKey;
    if (prev === activeKey) return;
    if (prev !== null) {
      listenersRef.current.get(prev)?.forEach((fn) => fn(false));
    }
    if (activeKey !== null) {
      listenersRef.current.get(activeKey)?.forEach((fn) => fn(true));
    }
  }, [activeKey]);

  return <TabActiveContext.Provider value={registry}>{children}</TabActiveContext.Provider>;
}

/**
 * Returns a ref that tracks whether `tabKey` is currently active without causing
 * the consuming component to re-render when the user switches tabs.
 */
export function useTabActiveRef(tabKey: string) {
  const registry = useContext(TabActiveContext);
  const activeRef = useRef(registry ? registry.getActiveKey() === tabKey : true);

  useEffect(() => {
    if (!registry) {
      activeRef.current = true;
      return;
    }
    activeRef.current = registry.getActiveKey() === tabKey;
    return registry.subscribe(tabKey, (active) => {
      activeRef.current = active;
    });
  }, [registry, tabKey]);

  return activeRef;
}

/**
 * Invokes `onChange` whenever `tabKey` transitions between active and inactive
 * without triggering a React re-render on the consuming subtree.
 */
export function useOnTabActiveChange(tabKey: string, onChange: (active: boolean) => void) {
  const registry = useContext(TabActiveContext);
  const cbRef = useRef(onChange);
  cbRef.current = onChange;

  useEffect(() => {
    if (!registry) return;
    return registry.subscribe(tabKey, (active) => {
      cbRef.current(active);
    });
  }, [registry, tabKey]);
}
