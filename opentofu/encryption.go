// Package opentofu decrypts state files encrypted by OpenTofu's state encryption.
//
// It is an independent implementation of the decryption side only; it does not
// depend on the OpenTofu code base and does not parse OpenTofu's HCL
// configuration. Key providers are configured by EncryptionConfig instead.
package opentofu

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"os"
	"sort"
	"strings"
)

// EncryptionConfigEnvKey is the environment variable that holds the default
// EncryptionConfig as JSON.
const EncryptionConfigEnvKey = "TFSTATE_LOOKUP_OPENTOFU_ENCRYPTION"

const (
	encryptionVersion = "v0"

	keyProviderPBKDF2 = "pbkdf2"
	keyProviderAWSKMS = "aws_kms"
	keyProviderGCPKMS = "gcp_kms"

	// maxPBKDF2Iterations bounds the work a crafted state file can demand.
	maxPBKDF2Iterations = 10_000_000
)

// EncryptionConfig describes how to obtain the keys to decrypt a state.
type EncryptionConfig struct {
	// KeyProviders is keyed by the metadata key stored in the encrypted state:
	// "key_provider.<type>.<name>", or the value of encrypted_metadata_alias.
	KeyProviders map[string]KeyProviderConfig `json:"key_providers"`

	// PassphraseFunc returns the passphrase of a pbkdf2 key provider. When set,
	// it takes precedence over KeyProviderConfig.PassphraseEnv.
	PassphraseFunc func(ctx context.Context, keyProvider string) (string, error) `json:"-"`

	// gcpKMSClientOptions is set by SetGCPKMSClientOptions. It is typed any to
	// keep the Google Cloud libraries out of builds with the no_gcs tag.
	gcpKMSClientOptions any
}

// KeyProviderConfig is the configuration of a key provider. It never holds a secret itself.
type KeyProviderConfig struct {
	// Type is the key provider type (pbkdf2, aws_kms or gcp_kms). It is required
	// only when the metadata key is not of the form "key_provider.<type>.<name>".
	Type string `json:"type,omitempty"`

	// PassphraseEnv is the name of the environment variable that holds the passphrase. (pbkdf2)
	PassphraseEnv string `json:"passphrase_env,omitempty"`

	// KMSKeyID is the KMS key ID, alias or ARN. Optional for symmetric keys. (aws_kms)
	KMSKeyID string `json:"kms_key_id,omitempty"`
	// Region is the AWS region of the KMS key. (aws_kms)
	Region string `json:"region,omitempty"`

	// KMSEncryptionKey is the resource name of the Cloud KMS key. (gcp_kms)
	KMSEncryptionKey string `json:"kms_encryption_key,omitempty"`
	// AdditionalAuthenticatedData must be the same base64 value as in the OpenTofu configuration, if any. (gcp_kms)
	AdditionalAuthenticatedData string `json:"additional_authenticated_data,omitempty"`
}

// ParseEncryptionConfig parses a JSON encoded EncryptionConfig.
func ParseEncryptionConfig(s string) (*EncryptionConfig, error) {
	var c EncryptionConfig
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("invalid OpenTofu encryption config: %w", err)
	}
	return &c, nil
}

// EncryptionConfigFromEnv loads an EncryptionConfig from the environment
// variable TFSTATE_LOOKUP_OPENTOFU_ENCRYPTION. It returns an empty config when
// the variable is not set.
func EncryptionConfigFromEnv() (*EncryptionConfig, error) {
	s := os.Getenv(EncryptionConfigEnvKey)
	if s == "" {
		return &EncryptionConfig{}, nil
	}
	c, err := ParseEncryptionConfig(s)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", EncryptionConfigEnvKey, err)
	}
	return c, nil
}

// payload is the envelope of an encrypted state.
type payload struct {
	Version string               `json:"encryption_version"`
	Meta    map[string]metaValue `json:"meta"`
	Data    []byte               `json:"encrypted_data"`
	stateIdentity
}

// stateIdentity is stored in both the envelope and the plain state.
type stateIdentity struct {
	Serial  *uint64 `json:"serial"`
	Lineage string  `json:"lineage"`
}

// metaValue is the JSON metadata of a key provider. OpenTofu stores it as a base64 string.
type metaValue []byte

func (m *metaValue) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var raw []byte
		if err := json.Unmarshal(b, &raw); err != nil {
			return err
		}
		*m = raw
		return nil
	}
	*m = bytes.Clone(b)
	return nil
}

// decodeFirst decodes the first JSON value of b, ignoring anything after it.
func decodeFirst(b []byte, v any) error {
	return json.NewDecoder(bytes.NewReader(b)).Decode(v)
}

// IsEncryptedState reports whether b is a state encrypted by OpenTofu.
func IsEncryptedState(b []byte) bool {
	var p struct {
		Version string `json:"encryption_version"`
	}
	return decodeFirst(b, &p) == nil && p.Version != ""
}

// DecryptState decrypts a state encrypted by OpenTofu and returns the plain
// state JSON. When cfg is nil, EncryptionConfigFromEnv is used.
func DecryptState(ctx context.Context, b []byte, cfg *EncryptionConfig) ([]byte, error) {
	var p payload
	if err := decodeFirst(b, &p); err != nil {
		return nil, fmt.Errorf("invalid OpenTofu encrypted state: %w", err)
	}
	if p.Version == "" {
		return nil, errors.New("not an OpenTofu encrypted state")
	}
	if p.Version != encryptionVersion {
		return nil, fmt.Errorf("unsupported OpenTofu encryption version %q", p.Version)
	}
	if cfg == nil {
		var err error
		if cfg, err = EncryptionConfigFromEnv(); err != nil {
			return nil, err
		}
	}

	metaKey, err := singleMetaKey(p.Meta)
	if err != nil {
		return nil, err
	}
	key, err := cfg.dataKey(ctx, metaKey, p.Meta[metaKey])
	if err != nil {
		return nil, fmt.Errorf("failed to get the key from %s: %w", metaKey, err)
	}
	plain, err := decryptAESGCM(key, p.Data)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt the OpenTofu state with %s: %w", metaKey, err)
	}

	var id stateIdentity
	if err := decodeFirst(plain, &id); err != nil {
		return nil, fmt.Errorf("decrypted OpenTofu state is not a valid JSON: %w", err)
	}
	if p.Serial != nil && id.Serial != nil && *p.Serial != *id.Serial {
		return nil, fmt.Errorf("invalid OpenTofu state metadata: serial mismatch %d vs %d", *p.Serial, *id.Serial)
	}
	if p.Lineage != "" && p.Lineage != id.Lineage {
		return nil, fmt.Errorf("invalid OpenTofu state metadata: lineage mismatch %q vs %q", p.Lineage, id.Lineage)
	}
	return plain, nil
}

func singleMetaKey(meta map[string]metaValue) (string, error) {
	keys := make([]string, 0, len(meta))
	for k := range meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	switch len(keys) {
	case 0:
		return "", errors.New("OpenTofu encrypted state has no key provider metadata")
	case 1:
		return keys[0], nil
	default:
		return "", fmt.Errorf("chained key providers are not supported (%s)", strings.Join(keys, ", "))
	}
}

// dataKey resolves the key provider for metaKey and returns the decryption key.
func (cfg *EncryptionConfig) dataKey(ctx context.Context, metaKey string, meta []byte) ([]byte, error) {
	kp := cfg.KeyProviders[metaKey]
	typ := kp.Type
	if typ == "" {
		parts := strings.Split(metaKey, ".")
		if len(parts) != 3 || parts[0] != "key_provider" {
			return nil, fmt.Errorf(`unknown key provider type; set "type" for key_providers[%q] in %s`, metaKey, EncryptionConfigEnvKey)
		}
		typ = parts[1]
	}
	switch typ {
	case keyProviderPBKDF2:
		return cfg.pbkdf2Key(ctx, metaKey, meta, kp)
	case keyProviderAWSKMS:
		return awsKMSKey(ctx, meta, kp)
	case keyProviderGCPKMS:
		return gcpKMSKey(ctx, cfg, meta, kp)
	default:
		return nil, fmt.Errorf("key provider type %q is not supported", typ)
	}
}

type pbkdf2Meta struct {
	Salt         []byte `json:"salt"`
	Iterations   int    `json:"iterations"`
	HashFunction string `json:"hash_function"`
	KeyLength    int    `json:"key_length"`
}

func (cfg *EncryptionConfig) pbkdf2Key(ctx context.Context, metaKey string, meta []byte, kp KeyProviderConfig) ([]byte, error) {
	var m pbkdf2Meta
	if err := json.Unmarshal(meta, &m); err != nil {
		return nil, fmt.Errorf("invalid pbkdf2 metadata: %w", err)
	}
	var h func() hash.Hash
	switch m.HashFunction {
	case "sha256":
		h = sha256.New
	case "sha512":
		h = sha512.New
	default:
		return nil, fmt.Errorf("invalid pbkdf2 metadata: unsupported hash function %q", m.HashFunction)
	}
	if len(m.Salt) == 0 || m.Iterations <= 0 || m.Iterations > maxPBKDF2Iterations || m.KeyLength <= 0 || m.KeyLength > 32 {
		return nil, fmt.Errorf("invalid pbkdf2 metadata: salt %d bytes, %d iterations, key length %d", len(m.Salt), m.Iterations, m.KeyLength)
	}

	passphrase, err := cfg.passphrase(ctx, metaKey, kp)
	if err != nil {
		return nil, err
	}
	return pbkdf2.Key(h, passphrase, m.Salt, m.Iterations, m.KeyLength)
}

func (cfg *EncryptionConfig) passphrase(ctx context.Context, metaKey string, kp KeyProviderConfig) (string, error) {
	var passphrase string
	switch {
	case cfg.PassphraseFunc != nil:
		var err error
		if passphrase, err = cfg.PassphraseFunc(ctx, metaKey); err != nil {
			return "", err
		}
	case kp.PassphraseEnv != "":
		passphrase = os.Getenv(kp.PassphraseEnv)
		if passphrase == "" {
			return "", fmt.Errorf("environment variable %s is not set", kp.PassphraseEnv)
		}
	default:
		return "", fmt.Errorf(`no passphrase is configured; set "passphrase_env" for key_providers[%q] in %s`, metaKey, EncryptionConfigEnvKey)
	}
	if passphrase == "" {
		return "", errors.New("passphrase is empty")
	}
	return passphrase, nil
}

// decryptAESGCM decrypts data, which is a nonce followed by the ciphertext.
func decryptAESGCM(key, data []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(data) < gcm.NonceSize() {
		return nil, errors.New("encrypted data is too short")
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
	if err != nil {
		return nil, fmt.Errorf("%w (wrong key or passphrase, or the aes_gcm method uses aad, which is not supported)", err)
	}
	return plain, nil
}
