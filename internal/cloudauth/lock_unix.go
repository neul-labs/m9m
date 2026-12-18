//go:build unix

package cloudauth

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// lockCredentials takes the advisory lock that every Neul CLI holds around a
// read-refresh-write of the shared credentials file (decision #5 in
// api-neullabs-com contracts/decisions-2026-12-18.md): flock(LOCK_EX) on
// "<credentials.json>.lock". It blocks until the lock is free and returns
// the unlock function.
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
	for {
		err = syscall.Flock(int(lf.Fd()), syscall.LOCK_EX)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		lf.Close()
		return nil, fmt.Errorf("cloudauth: lock %s: %w", lf.Name(), err)
	}
	return func() {
		_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
		_ = lf.Close()
	}, nil
}
