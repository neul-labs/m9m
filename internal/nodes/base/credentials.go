package base

import (
	"fmt"
	"os"
	"strings"
)

// Credential returns the fields of the first credential of the given n8n
// credential types (for example "telegramApi") found in params.
//
// The engine's credential manager injects a node's credentials as flat
// parameters named "<credentialType>_<field>" (telegramApi_accessToken).
// Older m9m nodes read a "credentials" map instead, either flat
// ({"accessToken": "..."}) or keyed by credential type
// ({"telegramApi": {"accessToken": "..."}}). All three are accepted, in
// that order. It returns nil when none is present.
func Credential(params map[string]interface{}, types ...string) map[string]string {
	for _, t := range types {
		prefix := t + "_"
		var out map[string]string
		for k, v := range params {
			if strings.HasPrefix(k, prefix) {
				if out == nil {
					out = map[string]string{}
				}
				out[strings.TrimPrefix(k, prefix)] = fmt.Sprint(v)
			}
		}
		if out != nil {
			return out
		}
	}
	creds, ok := params["credentials"].(map[string]interface{})
	if !ok {
		return nil
	}
	for _, t := range types {
		if inner, ok := creds[t].(map[string]interface{}); ok {
			return stringMap(inner)
		}
	}
	flat := map[string]interface{}{}
	for k, v := range creds {
		if _, nested := v.(map[string]interface{}); !nested {
			flat[k] = v
		}
	}
	if len(flat) == 0 {
		return nil
	}
	return stringMap(flat)
}

func stringMap(m map[string]interface{}) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		if v == nil {
			continue
		}
		out[k] = fmt.Sprint(v)
	}
	return out
}

// ServiceBaseURL picks the API base URL for a service node: the credential's
// "baseUrl" field if set, else the environment variable envVar if set, else
// def. Trailing slashes are removed. Tests point service nodes at an
// httptest server this way.
func ServiceBaseURL(cred map[string]string, envVar, def string) string {
	u := ""
	if cred != nil {
		u = cred["baseUrl"]
	}
	if u == "" && envVar != "" {
		u = os.Getenv(envVar)
	}
	if u == "" {
		u = def
	}
	return strings.TrimRight(u, "/")
}
