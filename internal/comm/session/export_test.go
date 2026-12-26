package session

// LockUpgradeMuForTest acquires the internal upgradeMu on an endpointSession
// and returns an unlock function for concurrency regression tests.
func LockUpgradeMuForTest(s EndpointSession) func() {
	es := s.(*endpointSession)
	es.upgradeMu.Lock()
	return es.upgradeMu.Unlock
}
