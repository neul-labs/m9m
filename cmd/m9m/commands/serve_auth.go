package commands

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gorilla/mux"

	"github.com/neul-labs/m9m/internal/api"
	"github.com/neul-labs/m9m/internal/auth"
	"github.com/neul-labs/m9m/internal/config"
)

const (
	// defaultServeHost keeps a fresh install off the network until the
	// operator chooses otherwise with --host.
	defaultServeHost = "127.0.0.1"

	// jwtSecretFileName is where a generated JWT secret is kept, next to the data.
	jwtSecretFileName = "jwt_secret"

	// minJWTSecretLength is the shortest JWT secret accepted from the environment.
	minJWTSecretLength = 32
)

// isLoopbackHost reports whether host only accepts connections from this machine.
func isLoopbackHost(host string) bool {
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// checkServeAuth refuses to run without authentication on a non-loopback address.
func checkServeAuth(host string, noAuth bool) error {
	if !noAuth || isLoopbackHost(host) {
		return nil
	}
	shown := host
	if shown == "" {
		shown = "all interfaces"
	}
	return fmt.Errorf("refusing to start: --no-auth is only allowed when the server listens on a loopback address "+
		"(127.0.0.1, ::1 or localhost), but the host is %q. "+
		"Remove --no-auth to require sign-in, or use --host 127.0.0.1", shown)
}

// resolveJWTSecret returns the secret used to sign session tokens and where it
// came from. In order it uses M9M_JWT_SECRET, the file M9M_JWT_SECRET_FILE
// names, or a secret kept in dataDir, generating and saving one (mode 0600)
// on first start so tokens survive restarts.
func resolveJWTSecret(dataDir string) (secret string, source string, err error) {
	secret, err = config.SecretFromEnv("M9M_JWT_SECRET")
	if err != nil {
		return "", "", err
	}
	if secret != "" {
		if len(secret) < minJWTSecretLength {
			return "", "", fmt.Errorf("the JWT secret from M9M_JWT_SECRET or M9M_JWT_SECRET_FILE must be at least %d characters", minJWTSecretLength)
		}
		if os.Getenv("M9M_JWT_SECRET_FILE") != "" {
			return secret, "M9M_JWT_SECRET_FILE", nil
		}
		return secret, "M9M_JWT_SECRET", nil
	}

	path := filepath.Join(dataDir, jwtSecretFileName)
	secret, err = readSecretFile(path)
	if err == nil {
		return secret, path, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", "", err
	}

	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return "", "", fmt.Errorf("failed to create data directory %s: %w", dataDir, err)
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("failed to generate JWT secret: %w", err)
	}
	secret = hex.EncodeToString(buf)

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600) // #nosec G304 -- path is inside the data directory
	if errors.Is(err, fs.ErrExist) {
		// Another process created it first: use theirs.
		secret, err = readSecretFile(path)
		if err != nil {
			return "", "", err
		}
		return secret, path, nil
	}
	if err != nil {
		return "", "", fmt.Errorf("failed to save JWT secret: %w", err)
	}
	if _, err := f.WriteString(secret + "\n"); err != nil {
		_ = f.Close()
		return "", "", fmt.Errorf("failed to save JWT secret: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", "", fmt.Errorf("failed to save JWT secret: %w", err)
	}
	return secret, path + " (generated)", nil
}

// readSecretFile reads a saved JWT secret, tightening its permissions to 0600.
func readSecretFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Mode().Perm()&0077 != 0 {
		if err := os.Chmod(path, 0600); err != nil {
			return "", fmt.Errorf("JWT secret file %s is readable by other users and could not be restricted: %w", path, err)
		}
	}
	data, err := os.ReadFile(path) // #nosec G304 -- path is inside the data directory
	if err != nil {
		return "", fmt.Errorf("failed to read JWT secret file %s: %w", path, err)
	}
	secret := strings.TrimSpace(string(data))
	if len(secret) < minJWTSecretLength {
		return "", fmt.Errorf("JWT secret file %s is empty or shorter than %d characters", path, minJWTSecretLength)
	}
	return secret, nil
}

// bootstrapAdmin creates the first admin from M9M_ADMIN_EMAIL and
// M9M_ADMIN_PASSWORD (or M9M_ADMIN_PASSWORD_FILE) when no user exists yet,
// so deployments need not leave sign-up open. It reports whether it created one.
func bootstrapAdmin(am *auth.AuthManager) (bool, error) {
	email := strings.TrimSpace(os.Getenv("M9M_ADMIN_EMAIL"))
	password, err := config.SecretFromEnv("M9M_ADMIN_PASSWORD")
	if err != nil {
		return false, err
	}
	if email == "" && password == "" {
		return false, nil
	}
	if email == "" || password == "" {
		return false, errors.New("set both M9M_ADMIN_EMAIL and M9M_ADMIN_PASSWORD (or M9M_ADMIN_PASSWORD_FILE) to create the first admin")
	}

	_, err = am.RegisterFirstUser(&auth.UserRegistration{Email: email, Password: password})
	if errors.Is(err, auth.ErrRegistrationClosed) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to create the first admin from M9M_ADMIN_EMAIL: %w", err)
	}
	return true, nil
}

// routeRegistrar is anything that adds routes to the router.
type routeRegistrar interface {
	RegisterRoutes(router *mux.Router)
}

// buildServeHandler assembles the server's routes. With a nil authManager
// (--no-auth) the API is open; otherwise every /api/ path except sign-in,
// first-user registration and webhook triggers needs a token or API key.
// Webhook triggers (/webhook/..., /webhook-test/...) check each webhook's own
// authentication. The web UI must be registered last because it catches
// every other path.
func buildServeHandler(apiServer *api.APIServer, authManager *auth.AuthManager, webhookRoutes, webUI routeRegistrar) http.Handler {
	router := mux.NewRouter()

	if authManager != nil {
		auth.NewAuthHandler(authManager).RegisterRoutes(router)
	} else {
		router.HandleFunc(auth.PathStatus, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"authEnabled":false,"setupRequired":false}`))
		}).Methods("GET")
	}

	apiServer.RegisterRoutes(router)

	if webhookRoutes != nil {
		webhookRoutes.RegisterRoutes(router)
	}

	if webUI != nil {
		webUI.RegisterRoutes(router)
	}

	if authManager == nil {
		return router
	}
	return api.APIAuthMiddleware(authManager)(router)
}
