package app

import "testing"

func TestSafeHubURLRejectsContainerOnlyAddresses(t *testing.T) {
	for _, raw := range []string{"http://hub:8000", "http://localhost:8000", "http://127.0.0.1:8000", "hub:8000"} {
		if got := safeHubURL(raw); got != "" {
			t.Fatalf("safeHubURL(%q) = %q, want rejected", raw, got)
		}
	}
}

func TestSafeHubURLKeepsPublicAddress(t *testing.T) {
	const want = "https://fn.yunloli.cn"
	if got := safeHubURL(want + "/"); got != want {
		t.Fatalf("safeHubURL() = %q, want %q", got, want)
	}
}
