//go:build !unix

package cloudauth

import (
	"fmt"
	"os"
	"path/filepath"
)

// lockCredentials on platforms without flock only creates the lock file, so
// that its presence is consistent with other Neul CLIs; in-process callers
// are still serialised by tokenMu.
func lockCredentials() (func(), error) {
	path, err := CredentialsPath()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("cloudauth: create %s: %w", filepath.Dir(path), err)
	}
	lf, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("cloudauth: open lock file: %w", err)
	}
	return func() { _ = lf.Close() }, nil
}
