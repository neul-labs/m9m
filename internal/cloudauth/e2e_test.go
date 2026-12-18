package cloudauth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestE2EAgainstRealIssuer runs the device login, whoami, a forced refresh and
// logout against a running api-neullabs-com. It is skipped unless
// M9M_E2E_ISSUER is set, e.g.:
//
//	NEUL_BIND=127.0.0.1:42127 NEUL_ISSUER=http://127.0.0.1:42127 \
//	  NEUL_CONTROL_TOKEN=e2e-control NEUL_POLL_INTERVAL_SECS=1 cargo run
//	M9M_E2E_ISSUER=http://127.0.0.1:42127 M9M_E2E_CONTROL_TOKEN=e2e-control \
//	  go test ./internal/cloudauth -run E2E -v
func TestE2EAgainstRealIssuer(t *testing.T) {
	issuer := os.Getenv("M9M_E2E_ISSUER")
	if issuer == "" {
		t.Skip("set M9M_E2E_ISSUER (and M9M_E2E_CONTROL_TOKEN) to run against a real api-neullabs-com")
	}
	control := os.Getenv("M9M_E2E_CONTROL_TOKEN")
	if control == "" {
		control = "dev-control"
	}
	path, _ := isolate(t)
	sleep = realSleep // poll the real server at its own pace

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	out := &signalWriter{ready: make(chan struct{})}
	type result struct {
		st  *AuthStatus
		err error
	}
	done := make(chan result, 1)
	go func() {
		st, err := Login(ctx, LoginOptions{Issuer: issuer, APIURL: "http://m9m.e2e.test", NoBrowser: true, Out: out})
		done <- result{st, err}
	}()
	select {
	case <-out.ready:
	case r := <-done:
		t.Fatalf("login ended before prompting: %v", r.err)
	case <-ctx.Done():
		t.Fatal("timed out waiting for the device code prompt")
	}
	code := regexp.MustCompile(`[A-Z0-9]{4}-[A-Z0-9]{4}`).FindString(out.String())
	if code == "" {
		t.Fatalf("no user code in %q", out.String())
	}
	body, _ := json.Marshal(map[string]any{"user_code": code, "approve": true, "sub": "usr_e2e", "org": "org_e2e", "roles": []string{"admin"}})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, issuer+"/v1/device/decision", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+control)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("decision HTTP %d", resp.StatusCode)
	}
	r := <-done
	if r.err != nil {
		t.Fatalf("login: %v", r.err)
	}
	if r.st.Sub != "usr_e2e" || r.st.Org != "org_e2e" || !r.st.LoggedIn {
		t.Fatalf("status = %+v", r.st)
	}

	w, err := Whoami(ctx, "")
	if err != nil || !w.Verified || w.Sub != "usr_e2e" || w.Audience != Audience {
		t.Fatalf("whoami = %+v, %v", w, err)
	}

	// Force a refresh by expiring the cached token.
	f, _ := loadCredFile()
	rt1 := f.view("cloud").RefreshToken
	f.product("cloud", false)["expires_at"] = "2020-01-01T00:00:00Z"
	if err := f.save(); err != nil {
		t.Fatal(err)
	}
	w, err = Whoami(ctx, "")
	if err != nil || !w.Verified {
		t.Fatalf("whoami after refresh = %+v, %v", w, err)
	}
	f, _ = loadCredFile()
	if rt2 := f.view("cloud").RefreshToken; rt2 == "" || rt2 == rt1 {
		t.Fatalf("refresh token not rotated")
	}
	if _, err := refresh(ctx, issuer, rt1); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("old refresh token still works: %v", err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", fi.Mode().Perm())
	}

	if _, removed, err := Logout(""); err != nil || !removed {
		t.Fatalf("logout: %v %v", removed, err)
	}
	if _, err := Whoami(ctx, ""); err == nil {
		t.Fatal("whoami succeeded after logout")
	}
}

// realSleep is the production sleep, captured before tests stub it.
var realSleep = sleep

// signalWriter buffers output and closes ready once the polling message shows.
type signalWriter struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	ready chan struct{}
	once  sync.Once
}

func (w *signalWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buf.Write(p)
	if strings.Contains(w.buf.String(), "Waiting for approval") {
		w.once.Do(func() { close(w.ready) })
	}
	return n, err
}

func (w *signalWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}
