package main

import "testing"

func TestLoopbackHostGuardrail(t *testing.T) {
	for _, okHost := range []string{"127.0.0.1", "127.0.0.2", "localhost", "LOCALHOST", "::1", "[::1]"} {
		if !isLoopbackHost(okHost) {
			t.Errorf("isLoopbackHost(%q) = false, want true", okHost)
		}
	}
	for _, badHost := range []string{
		"0.0.0.0",
		"::",
		"192.168.1.10",
		"example.com",
		"localhost.evil.com",
		"127.0.0.1@evil.com",
		"::1%eth0",
		"127.0.0.1\x00",
		"",
	} {
		if isLoopbackHost(badHost) {
			t.Errorf("isLoopbackHost(%q) = true, want false (control plane must bind loopback only)", badHost)
		}
	}

	for _, okDevURL := range []string{"", "http://127.0.0.1:5173", "http://localhost:5173/", "http://[::1]:5173"} {
		if _, err := frontendDevURL(okDevURL); err != nil {
			t.Errorf("frontendDevURL(%q) = %v, want nil", okDevURL, err)
		}
	}
	for _, badDevURL := range []string{
		"https://127.0.0.1:5173",
		"http://localhost.evil.com:5173",
		"http://127.0.0.1@evil.com:5173",
		"http://evil.com@127.0.0.1:5173",
		"http://[::1%25eth0]:5173",
		"http://127.0.0.1:99999",
		"http://127.0.0.1:5173/subpath",
	} {
		if got, err := frontendDevURL(badDevURL); err == nil {
			t.Errorf("frontendDevURL(%q) = %q, want error", badDevURL, got)
		}
	}
}
