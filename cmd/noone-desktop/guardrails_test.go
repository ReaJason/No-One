package main

import "testing"

func TestLoopbackHostGuardrail(t *testing.T) {
	for _, okHost := range []string{"127.0.0.1", "localhost", "::1"} {
		if !isLoopbackHost(okHost) {
			t.Errorf("isLoopbackHost(%q) = false, want true", okHost)
		}
	}
	for _, badHost := range []string{"0.0.0.0", "::", "192.168.1.10", "example.com", ""} {
		if isLoopbackHost(badHost) {
			t.Errorf("isLoopbackHost(%q) = true, want false (control plane must bind loopback only)", badHost)
		}
	}
}
