// Package config reads m9m settings from the environment.
package config

import (
	"fmt"
	"os"
	"strings"
)

// SecretFromEnv returns the secret in the environment variable name, or in the
// file that name_FILE points to, without its trailing newline. It returns ""
// when neither is set, and an error when both are or the file has no secret.
func SecretFromEnv(name string) (string, error) {
	value := os.Getenv(name)
	fileVar := name + "_FILE"
	path := os.Getenv(fileVar)

	if path == "" {
		return value, nil
	}
	if value != "" {
		return "", fmt.Errorf("both %s and %s are set, use only one", name, fileVar)
	}

	data, err := os.ReadFile(path) // #nosec G304 G703 -- the operator names the secret file in the environment
	if err != nil {
		return "", fmt.Errorf("failed to read %s: %w", fileVar, err)
	}

	secret := strings.TrimRight(string(data), "\r\n")
	if secret == "" {
		return "", fmt.Errorf("%s points to an empty file: %s", fileVar, path)
	}
	return secret, nil
}
