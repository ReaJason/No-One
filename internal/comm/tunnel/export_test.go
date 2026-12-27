package tunnel

// HasWarmEntryForTest reports whether hopSiteID currently has a non-nil cached warmHopSession.
func HasWarmEntryForTest(m *Manager, hopSiteID string) bool {
	m.hopMu.Lock()
	hs := m.hops[hopSiteID]
	m.hopMu.Unlock()
	if hs == nil {
		return false
	}
	return hs.warm.Load() != nil
}

// BumpInvalidateGenWithoutClearingWarmForTest simulates the TOCTOU window where
// InvalidateHop incremented invalidateGen before a racing singleflight callback
// wrote back a pre-invalidation warmHopSession entry.
func BumpInvalidateGenWithoutClearingWarmForTest(m *Manager, hopSiteID string) {
	m.hopMu.Lock()
	hs := m.hops[hopSiteID]
	m.hopMu.Unlock()
	if hs == nil {
		panic("BumpInvalidateGenWithoutClearingWarmForTest: missing hopState")
	}
	hs.invalidateGen.Add(1)
}
