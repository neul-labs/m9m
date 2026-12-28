package commands

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckService(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ok.Close()
	if got := checkService(ok.URL); got.Status != "OK" {
		t.Fatalf("200 check = %q, want OK", got.Status)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer bad.Close()
	if got := checkService(bad.URL); got.Status != "FAIL" {
		t.Fatalf("503 check = %q, want FAIL", got.Status)
	}

	redirected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer redirected.Close()
	if got := checkService(redirected.URL + "/health"); got.Status != "FAIL" {
		t.Fatalf("302 redirect check = %q (%s), want FAIL for the original 302", got.Status, got.Detail)
	}

	unreachable := "http://127.0.0.1:1/health"
	if got := checkService(unreachable); got.Status != "WARN" {
		t.Fatalf("unreachable check = %q, want WARN", got.Status)
	}
}

func TestOverallStatus(t *testing.T) {
	if got := overallStatus([]healthCheck{{Status: "OK"}}); got != "healthy" {
		t.Fatalf("healthy = %q", got)
	}
	if got := overallStatus([]healthCheck{{Status: "OK"}, {Status: "FAIL"}}); got != "unhealthy" {
		t.Fatalf("unhealthy = %q", got)
	}
}
