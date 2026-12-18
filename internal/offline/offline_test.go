package offline

import "testing"

func TestRules(t *testing.T) {
	t.Setenv("NEUL_OFFLINE", "1")
	cases := []struct {
		ep              string
		call, telemetry bool
	}{
		{"https://api.neullabs.com", true, true},
		{"https://neullabs.com/x", true, true},
		{"otel.neullabs.com:4317", true, true},
		{"http://localhost:4318", false, false},
		{"127.0.0.1:4317", false, false},
		{"http://[::1]:4318", false, false},
		{"http://10.0.0.5:4318", false, false},
		{"http://192.168.1.2:4317", false, false},
		{"lmstore:4317", false, false},
		{"http://lmstore.observability.svc.cluster.local:4318", false, false},
		{"https://collector.example.com", false, true},
		{"8.8.8.8:4317", false, true},
		{"https://issuer.corp.internal", false, false},
	}
	for _, c := range cases {
		if got := BlocksCall(c.ep); got != c.call {
			t.Errorf("BlocksCall(%q) = %v, want %v", c.ep, got, c.call)
		}
		if got := BlocksTelemetry(c.ep); got != c.telemetry {
			t.Errorf("BlocksTelemetry(%q) = %v, want %v", c.ep, got, c.telemetry)
		}
	}
	t.Setenv("NEUL_OFFLINE", "")
	if BlocksCall("https://api.neullabs.com") || BlocksTelemetry("https://x.example.com") {
		t.Fatal("blocking without NEUL_OFFLINE")
	}
}
