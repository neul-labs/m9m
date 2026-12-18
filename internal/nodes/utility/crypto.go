package utility

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"hash"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/crypto/sha3"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// CryptoNode implements n8n's Crypto node (n8n-nodes-base.crypto, v1).
//
// action "hash" (type MD5/SHA1/SHA256/SHA384/SHA512/SHA3-256/SHA3-384/
// SHA3-512, value or binaryData+binaryPropertyName, encoding hex/base64),
// "hmac" (type, value, secret, encoding), "sign" (algorithm such as
// RSA-SHA256, privateKey in PEM, value, encoding; RSA keys sign PKCS#1
// v1.5, EC keys produce DER ECDSA, Ed25519 keys sign raw) and "generate"
// (encodingType ascii/base64/hex/uuid, stringLength). The result is written
// to dataPropertyName (default "data", dot paths allowed) on a copy of the
// item.
type CryptoNode struct{ *base.BaseNode }

// NewCryptoNode creates a Crypto node.
func NewCryptoNode() *CryptoNode {
	return &CryptoNode{base.NewBaseNode(base.NodeDescription{Name: "Crypto", Description: "Provide cryptographic utilities", Category: "Data"})}
}

// ValidateParameters checks the action.
func (n *CryptoNode) ValidateParameters(params map[string]interface{}) error {
	switch a := str(params, "action", "hash"); a {
	case "hash", "hmac", "sign", "generate":
		return nil
	default:
		return fmt.Errorf("unknown crypto action %q", a)
	}
}

func newHash(t string) (func() hash.Hash, crypto.Hash, error) {
	switch strings.ToUpper(strings.TrimSpace(t)) {
	case "MD5":
		return md5.New, crypto.MD5, nil
	case "SHA1", "SHA-1":
		return sha1.New, crypto.SHA1, nil
	case "SHA256", "SHA-256":
		return sha256.New, crypto.SHA256, nil
	case "SHA384", "SHA-384":
		return sha512.New384, crypto.SHA384, nil
	case "SHA512", "SHA-512":
		return sha512.New, crypto.SHA512, nil
	case "SHA3-256":
		return sha3.New256, crypto.SHA3_256, nil
	case "SHA3-384":
		return sha3.New384, crypto.SHA3_384, nil
	case "SHA3-512":
		return sha3.New512, crypto.SHA3_512, nil
	}
	return nil, 0, fmt.Errorf("unsupported hash type %q", t)
}

func encode(b []byte, enc string) string {
	if enc == "base64" {
		return base64.StdEncoding.EncodeToString(b)
	}
	return hex.EncodeToString(b)
}

// Execute runs the crypto action on every item.
func (n *CryptoNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if err := n.ValidateParameters(nodeParams); err != nil {
		return nil, err
	}
	out := make([]model.DataItem, 0, len(inputData))
	for i, it := range inputData {
		p, err := base.ResolveItemParams(nodeParams, "Crypto", inputData, i)
		if err != nil {
			return nil, err
		}
		action := str(p, "action", "hash")
		var result string
		value := []byte(str(p, "value", ""))
		if (action == "hash" || action == "hmac") && boolean(p, "binaryData", false) {
			prop := str(p, "binaryPropertyName", "data")
			bin, ok := it.Binary[prop]
			if !ok {
				return nil, fmt.Errorf("item %d has no binary property %q", i, prop)
			}
			value, err = base64.StdEncoding.DecodeString(bin.Data)
			if err != nil {
				return nil, fmt.Errorf("binary property %q is not valid base64: %v", prop, err)
			}
		}
		switch action {
		case "hash":
			h, _, err := newHash(str(p, "type", "MD5"))
			if err != nil {
				return nil, err
			}
			hh := h()
			hh.Write(value)
			result = encode(hh.Sum(nil), str(p, "encoding", "hex"))
		case "hmac":
			h, _, err := newHash(str(p, "type", "MD5"))
			if err != nil {
				return nil, err
			}
			mac := hmac.New(h, []byte(str(p, "secret", "")))
			mac.Write(value)
			result = encode(mac.Sum(nil), str(p, "encoding", "hex"))
		case "sign":
			sig, err := sign(str(p, "algorithm", "RSA-SHA256"), str(p, "privateKey", ""), value)
			if err != nil {
				return nil, err
			}
			result = encode(sig, str(p, "encoding", "hex"))
		case "generate":
			result, err = generate(str(p, "encodingType", "uuid"), int(number(p, "stringLength", 32)))
			if err != nil {
				return nil, err
			}
		}
		j := copyItem(it)
		setPath(j, str(p, "dataPropertyName", "data"), result)
		out = append(out, model.DataItem{JSON: j, Binary: it.Binary, PairedItem: paired(i)})
	}
	return out, nil
}

func sign(algorithm, keyPEM string, value []byte) ([]byte, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(keyPEM)))
	if block == nil {
		return nil, fmt.Errorf("private key is not PEM encoded")
	}
	var key interface{}
	var err error
	if k, e := x509.ParsePKCS8PrivateKey(block.Bytes); e == nil {
		key = k
	} else if k, e := x509.ParsePKCS1PrivateKey(block.Bytes); e == nil {
		key = k
	} else if k, e := x509.ParseECPrivateKey(block.Bytes); e == nil {
		key = k
	} else {
		return nil, fmt.Errorf("unsupported private key: %v", e)
	}
	if k, ok := key.(ed25519.PrivateKey); ok {
		return ed25519.Sign(k, value), nil
	}
	alg := strings.ToUpper(algorithm)
	alg = strings.TrimPrefix(alg, "RSA-")
	alg = strings.TrimPrefix(alg, "ECDSA-")
	alg = strings.ReplaceAll(alg, "WITHRSAENCRYPTION", "")
	h, ch, err := newHash(alg)
	if err != nil {
		return nil, fmt.Errorf("unsupported sign algorithm %q", algorithm)
	}
	hh := h()
	hh.Write(value)
	digest := hh.Sum(nil)
	switch k := key.(type) {
	case *rsa.PrivateKey:
		return rsa.SignPKCS1v15(rand.Reader, k, ch, digest)
	case *ecdsa.PrivateKey:
		return ecdsa.SignASN1(rand.Reader, k, digest)
	}
	_ = err
	return nil, fmt.Errorf("unsupported private key type %T", key)
}

func generate(encodingType string, length int) (string, error) {
	if encodingType == "uuid" {
		return uuid.NewString(), nil
	}
	if length <= 0 {
		length = 32
	}
	switch encodingType {
	case "hex":
		b := make([]byte, (length+1)/2)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		return hex.EncodeToString(b)[:length], nil
	case "base64":
		b := make([]byte, length)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		s := base64.StdEncoding.EncodeToString(b)
		return s[:length], nil
	case "ascii":
		const chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
		b := make([]byte, length)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		for i := range b {
			b[i] = chars[int(b[i])%len(chars)]
		}
		return string(b), nil
	}
	return "", fmt.Errorf("unsupported encoding type %q", encodingType)
}
