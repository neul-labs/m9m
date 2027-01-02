package core

import (
	"crypto/hmac"
	"crypto/sha1" // #nosec G505 -- authenticator apps use HMAC-SHA1 by default (RFC 6238)
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// totpOperation is n8n's name for generating a code.
const totpOperation = "generateSecret"

var totpAlgorithms = map[string]func() hash.Hash{
	"SHA1":   sha1.New,
	"SHA256": sha256.New,
	"SHA512": sha512.New,
}

// TOTPNode generates time-based one-time passwords (RFC 6238).
type TOTPNode struct {
	*base.BaseNode
	now func() time.Time
}

// NewTOTPNode creates a new TOTP node.
func NewTOTPNode() *TOTPNode {
	return &TOTPNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "TOTP",
			Description: "Generates a time-based one-time password",
			Category:    "Core",
		}),
		now: time.Now,
	}
}

type totpOptions struct {
	newHash func() hash.Hash
	digits  int
	period  int
}

func (n *TOTPNode) parseOptions(params map[string]interface{}) (totpOptions, error) {
	if operation := n.GetStringParameter(params, "operation", totpOperation); operation != totpOperation {
		return totpOptions{}, n.CreateError(fmt.Sprintf("invalid operation: %s (expected %s)", operation, totpOperation), nil)
	}

	values, _ := params["options"].(map[string]interface{})
	algorithm := n.GetStringParameter(values, "algorithm", "SHA1")
	newHash, ok := totpAlgorithms[strings.ToUpper(algorithm)]
	if !ok {
		return totpOptions{}, n.CreateError(fmt.Sprintf("unsupported algorithm: %s (expected SHA1, SHA256 or SHA512)", algorithm), nil)
	}
	options := totpOptions{
		newHash: newHash,
		digits:  n.GetIntParameter(values, "digits", 6),
		period:  n.GetIntParameter(values, "period", 30),
	}
	// A code comes from 31 bits, so it has at most 10 digits.
	if options.digits < 1 || options.digits > 10 {
		return totpOptions{}, n.CreateError(fmt.Sprintf("digits must be between 1 and 10, got %d", options.digits), nil)
	}
	if options.period < 1 {
		return totpOptions{}, n.CreateError(fmt.Sprintf("period must be at least 1 second, got %d", options.period), nil)
	}
	return options, nil
}

// Execute returns one item with the current code for each input item.
func (n *TOTPNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	options, err := n.parseOptions(nodeParams)
	if err != nil {
		return nil, err
	}
	// The secret comes from the totpApi credential, which is merged into the parameters.
	secret, err := decodeTOTPSecret(n.GetStringParameter(nodeParams, "secret", ""))
	if err != nil {
		return nil, n.CreateError(err.Error(), nil)
	}

	result := make([]model.DataItem, len(inputData))
	for i := range inputData {
		now := n.now().Unix()
		period := int64(options.period)
		result[i] = model.DataItem{JSON: map[string]interface{}{
			"token":            totpCode(secret, now/period, options),
			"secondsRemaining": int(period - now%period),
		}}
	}
	return result, nil
}

// decodeTOTPSecret reads a base32 secret. Services often show it in lower case, in groups
// and without padding.
func decodeTOTPSecret(secret string) ([]byte, error) {
	cleaned := strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(secret)))
	cleaned = strings.TrimRight(cleaned, "=")
	if cleaned == "" {
		return nil, errors.New("secret is required, add a totpApi credential to the node")
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(cleaned)
	if err != nil {
		// The error must not show the secret.
		return nil, errors.New("secret is not valid base32 (expected the letters A-Z and the digits 2-7)")
	}
	return key, nil
}

// totpCode is the HOTP value of RFC 4226 for one time step.
func totpCode(secret []byte, step int64, options totpOptions) string {
	mac := hmac.New(options.newHash, secret)
	_ = binary.Write(mac, binary.BigEndian, step)
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	value := uint64(binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff)

	modulus := uint64(1)
	for i := 0; i < options.digits; i++ {
		modulus *= 10
	}
	return fmt.Sprintf("%0*d", options.digits, value%modulus)
}

// ValidateParameters validates TOTP node parameters. The secret is checked when the node
// runs, because credentials are added after this.
func (n *TOTPNode) ValidateParameters(params map[string]interface{}) error {
	_, err := n.parseOptions(params)
	return err
}
