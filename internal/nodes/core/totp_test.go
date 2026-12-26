package core

import (
	"encoding/base32"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

const (
	seed20 = "12345678901234567890"
	seed32 = "12345678901234567890123456789012"
	seed64 = "1234567890123456789012345678901234567890123456789012345678901234"
)

func totpNodeAt(unix int64) *TOTPNode {
	node := NewTOTPNode()
	node.now = func() time.Time { return time.Unix(unix, 0) }
	return node
}

// Test vectors from RFC 6238, Appendix B.
func TestTOTPNode_RFC6238(t *testing.T) {
	seeds := map[string]string{"SHA1": seed20, "SHA256": seed32, "SHA512": seed64}
	vectors := []struct {
		unix  int64
		codes map[string]string
	}{
		{59, map[string]string{"SHA1": "94287082", "SHA256": "46119246", "SHA512": "90693936"}},
		{1111111109, map[string]string{"SHA1": "07081804", "SHA256": "68084774", "SHA512": "25091201"}},
		{1111111111, map[string]string{"SHA1": "14050471", "SHA256": "67062674", "SHA512": "99943326"}},
		{1234567890, map[string]string{"SHA1": "89005924", "SHA256": "91819424", "SHA512": "93441116"}},
		{2000000000, map[string]string{"SHA1": "69279037", "SHA256": "90698825", "SHA512": "38618901"}},
		{20000000000, map[string]string{"SHA1": "65353130", "SHA256": "77737706", "SHA512": "47863826"}},
	}

	for _, vector := range vectors {
		for algorithm, want := range vector.codes {
			output, err := totpNodeAt(vector.unix).Execute(
				[]model.DataItem{{}},
				map[string]interface{}{
					"operation": "generateSecret",
					"secret":    base32.StdEncoding.EncodeToString([]byte(seeds[algorithm])),
					"options":   map[string]interface{}{"algorithm": algorithm, "digits": float64(8)},
				},
			)
			require.NoError(t, err)
			require.Len(t, output, 1)
			assert.Equal(t, want, output[0].JSON["token"], "%s at %d", algorithm, vector.unix)
		}
	}
}

func TestTOTPNode_DefaultsAndItems(t *testing.T) {
	params := map[string]interface{}{"secret": "gezd gnbv gy3t qojq gezd gnbv gy3t qojq"}
	output, err := totpNodeAt(1111111109).Execute(make([]model.DataItem, 2), params)
	require.NoError(t, err)
	want := map[string]interface{}{"token": "081804", "secondsRemaining": 1}
	require.Len(t, output, 2)
	assert.Equal(t, want, output[0].JSON)
	assert.Equal(t, want, output[1].JSON)

	// A new period starts with its full time.
	output, err = totpNodeAt(1111111110).Execute(make([]model.DataItem, 1), params)
	require.NoError(t, err)
	assert.Equal(t, 30, output[0].JSON["secondsRemaining"])

	output, err = NewTOTPNode().Execute(nil, params)
	require.NoError(t, err)
	assert.Empty(t, output)
}

func TestTOTPNode_Period(t *testing.T) {
	// 118 seconds in steps of 60 is the same step as 59 seconds in steps of 30.
	output, err := totpNodeAt(118).Execute([]model.DataItem{{}}, map[string]interface{}{
		"secret":  base32.StdEncoding.EncodeToString([]byte(seed20)),
		"options": map[string]interface{}{"period": float64(60)},
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{"token": "287082", "secondsRemaining": 2}, output[0].JSON)
}

func TestTOTPNode_InvalidSecret(t *testing.T) {
	node := NewTOTPNode()
	_, err := node.Execute([]model.DataItem{{}}, map[string]interface{}{"secret": "not-base32-018"})
	require.ErrorContains(t, err, "secret is not valid base32")
	assert.NotContains(t, err.Error(), "018")

	_, err = node.Execute([]model.DataItem{{}}, map[string]interface{}{})
	assert.ErrorContains(t, err, "secret is required")
}

func TestTOTPNode_ValidateParameters(t *testing.T) {
	node := NewTOTPNode()
	assert.NoError(t, node.ValidateParameters(nil))
	assert.NoError(t, node.ValidateParameters(map[string]interface{}{"operation": "generateSecret"}))

	invalid := map[string]map[string]interface{}{
		"invalid operation":     {"operation": "verify"},
		"unsupported algorithm": {"options": map[string]interface{}{"algorithm": "MD5"}},
		"digits must be":        {"options": map[string]interface{}{"digits": float64(11)}},
		"period must be":        {"options": map[string]interface{}{"period": float64(0)}},
	}
	for message, params := range invalid {
		assert.ErrorContains(t, node.ValidateParameters(params), message)
	}
}
