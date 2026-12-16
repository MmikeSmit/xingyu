package proxy

import "testing"

func TestBuildProxyURLBlocksPrivateAndLoopbackGateways(t *testing.T) {
	badGateways := []string{
		"127.0.0.1:9091",
		"localhost:9091",
		"169.254.169.254:80",
		"10.0.0.5:8080",
		"192.168.1.1:1080",
		"[::1]:9091",
	}
	for _, gw := range badGateways {
		cfg := Config{
			Enabled:     true,
			Protocol:    "http",
			Gateways:    []string{gw},
			SubUsername: "user1",
			SubPassword: "pass1",
		}
		if u, _, _, err := BuildProxyURL(cfg, "PH", "order-1", 0); err == nil {
			t.Fatalf("expected private/loopback gateway %q to be rejected, got %v", gw, u)
		}
	}

	goodCfg := Config{
		Enabled:     true,
		Protocol:    "http",
		Gateways:    []string{"203.0.113.11:9091"},
		SubUsername: "user1",
		SubPassword: "pass1",
	}
	if _, _, _, err := BuildProxyURL(goodCfg, "PH", "order-1", 0); err != nil {
		t.Fatalf("expected public gateway to succeed, got %v", err)
	}
}
