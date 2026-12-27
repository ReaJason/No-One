package session

// LockUpgradeMuForTest acquires the internal upgradeMu on an endpointSession
// and returns an unlock function for concurrency regression tests.
func LockUpgradeMuForTest(s EndpointSession) func() {
	es, ok := s.(*endpointSession)
	if !ok {
		panic("LockUpgradeMuForTest: expected *endpointSession")
	}
	es.upgradeMu.Lock()
	return es.upgradeMu.Unlock
}
