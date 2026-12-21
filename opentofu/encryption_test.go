package opentofu

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"strings"
	"testing"
)

const (
	testPlainState = `{"version":4,"terraform_version":"1.13.12","serial":3,"lineage":"test-lineage","outputs":{"foo":{"value":"bar","type":"string"}},"resources":[]}`
	testPassphrase = "tfstate-lookup-test-passphrase"
	testEnvKey     = "TFSTATE_LOOKUP_TEST_PASSPHRASE"
)

var testDataKey = bytes.Repeat([]byte{0x42}, 32)

// envelope builds an encrypted state in the same format as OpenTofu writes:
// the key provider metadata is a base64 encoded JSON, and the data is a nonce
// followed by the AES-GCM ciphertext.
func envelope(t *testing.T, key []byte, meta map[string]any, extra map[string]any) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := bytes.Repeat([]byte{0x01}, gcm.NonceSize())
	p := map[string]any{
		"serial":             3,
		"lineage":            "test-lineage",
		"encryption_version": "v0",
		"encrypted_data":     append(nonce, gcm.Seal(nil, nonce, []byte(testPlainState), nil)...),
	}
	metaMap := map[string][]byte{}
	for k, v := range meta {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		metaMap[k] = b
	}
	p["meta"] = metaMap
	maps.Copy(p, extra)
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// pbkdf2Envelope encrypts the test state with a key derived from testPassphrase.
func pbkdf2Envelope(t *testing.T, metaKey string, extra map[string]any) []byte {
	t.Helper()
	meta := pbkdf2Meta{Salt: []byte("0123456789abcdef"), Iterations: 1000, HashFunction: "sha256", KeyLength: 32}
	key, err := pbkdf2.Key(sha256.New, testPassphrase, meta.Salt, meta.Iterations, meta.KeyLength)
	if err != nil {
		t.Fatal(err)
	}
	return envelope(t, key, map[string]any{metaKey: meta}, extra)
}

func passphraseEnvConfig(metaKey, typ string) *EncryptionConfig {
	return &EncryptionConfig{KeyProviders: map[string]KeyProviderConfig{
		metaKey: {Type: typ, PassphraseEnv: testEnvKey},
	}}
}

// The salt, the passphrase and the expected key are taken from the pbkdf2 key
// provider example of OpenTofu (internal/encryption/keyprovider/pbkdf2/example_decrypt_test.go).
func TestPBKDF2KeyCompatibleWithOpenTofu(t *testing.T) {
	meta, _ := json.Marshal(pbkdf2Meta{
		Salt:         []byte{0x10, 0xec, 0x3d, 0x3f, 0xe0, 0x2a, 0xd2, 0xbe, 0xe6, 0xf1, 0xf5, 0x54, 0xf, 0x8e, 0x6b, 0xbe, 0x3b, 0x8b, 0x29, 0x44, 0x5c, 0xf5, 0x2, 0xd2, 0x7d, 0x47, 0xad, 0x55, 0x4a, 0xa8, 0x97, 0x1f},
		Iterations:   600000,
		HashFunction: "sha512",
		KeyLength:    32,
	})
	cfg := &EncryptionConfig{PassphraseFunc: func(context.Context, string) (string, error) {
		return "correct-horse-battery-staple", nil
	}}
	key, err := cfg.pbkdf2Key(t.Context(), "key_provider.pbkdf2.foo", meta, KeyProviderConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := hex.EncodeToString(key), "225872367198760137e0a18580433447bbf578fbe2b87ff36aef3c175fe5709c"; got != want {
		t.Errorf("key = %s, want %s", got, want)
	}
}

func TestDecryptStatePBKDF2(t *testing.T) {
	t.Setenv(testEnvKey, testPassphrase)
	const metaKey = "key_provider.pbkdf2.main"
	tests := []struct {
		name  string
		state []byte
		cfg   *EncryptionConfig
	}{
		{name: "passphrase_env", state: pbkdf2Envelope(t, metaKey, nil), cfg: passphraseEnvConfig(metaKey, "")},
		{name: "passphrase func", state: pbkdf2Envelope(t, metaKey, nil), cfg: &EncryptionConfig{
			PassphraseFunc: func(_ context.Context, kp string) (string, error) {
				if kp != metaKey {
					return "", errors.New("unexpected key provider " + kp)
				}
				return testPassphrase, nil
			},
		}},
		{name: "encrypted_metadata_alias", state: pbkdf2Envelope(t, "my-alias", nil), cfg: passphraseEnvConfig("my-alias", "pbkdf2")},
		{name: "without serial and lineage", state: pbkdf2Envelope(t, metaKey, map[string]any{"serial": nil, "lineage": ""}), cfg: passphraseEnvConfig(metaKey, "")},
		{name: "trailing data", state: append(pbkdf2Envelope(t, metaKey, nil), "\ntrailing"...), cfg: passphraseEnvConfig(metaKey, "")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !IsEncryptedState(tt.state) {
				t.Fatal("IsEncryptedState = false")
			}
			plain, err := DecryptState(t.Context(), tt.state, tt.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if string(plain) != testPlainState {
				t.Errorf("plain = %s", plain)
			}
		})
	}
}

func TestDecryptStateConfigFromEnv(t *testing.T) {
	const metaKey = "key_provider.pbkdf2.main"
	state := pbkdf2Envelope(t, metaKey, nil)

	t.Setenv(testEnvKey, testPassphrase)
	t.Setenv(EncryptionConfigEnvKey, `{"key_providers":{"key_provider.pbkdf2.main":{"passphrase_env":"`+testEnvKey+`"}}}`)
	plain, err := DecryptState(t.Context(), state, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != testPlainState {
		t.Errorf("plain = %s", plain)
	}

	t.Setenv(EncryptionConfigEnvKey, `{"key_providers":`)
	if _, err := DecryptState(t.Context(), state, nil); err == nil || !strings.Contains(err.Error(), EncryptionConfigEnvKey) {
		t.Errorf("err = %v, want it to mention %s", err, EncryptionConfigEnvKey)
	}
}

// The metadata may be a JSON object instead of a base64 string.
func TestDecryptStateRawMeta(t *testing.T) {
	t.Setenv(testEnvKey, testPassphrase)
	const metaKey = "key_provider.pbkdf2.main"
	var p map[string]json.RawMessage
	if err := json.Unmarshal(pbkdf2Envelope(t, metaKey, nil), &p); err != nil {
		t.Fatal(err)
	}
	var meta map[string][]byte
	if err := json.Unmarshal(p["meta"], &meta); err != nil {
		t.Fatal(err)
	}
	p["meta"] = json.RawMessage(`{"` + metaKey + `":` + string(meta[metaKey]) + `}`)
	state, _ := json.Marshal(p)
	if _, err := DecryptState(t.Context(), state, passphraseEnvConfig(metaKey, "")); err != nil {
		t.Fatal(err)
	}
}

func TestDecryptStateErrors(t *testing.T) {
	t.Setenv(testEnvKey, testPassphrase)
	t.Setenv("TFSTATE_LOOKUP_TEST_WRONG", "wrong-passphrase-wrong")
	t.Setenv(EncryptionConfigEnvKey, "")
	const metaKey = "key_provider.pbkdf2.main"
	pbkdf2State := pbkdf2Envelope(t, metaKey, nil)
	meta := func(m pbkdf2Meta) []byte {
		return envelope(t, testDataKey, map[string]any{metaKey: m}, nil)
	}
	validMeta := pbkdf2Meta{Salt: []byte("salt"), Iterations: 1000, HashFunction: "sha256", KeyLength: 32}
	withMeta := func(f func(*pbkdf2Meta)) []byte {
		m := validMeta
		f(&m)
		return meta(m)
	}
	tests := []struct {
		name  string
		state []byte
		cfg   *EncryptionConfig
		want  string
	}{
		{name: "plain state", state: []byte(testPlainState), want: "not an OpenTofu encrypted state"},
		{name: "invalid json", state: []byte(`{`), want: "invalid OpenTofu encrypted state"},
		{name: "unsupported version", state: pbkdf2Envelope(t, metaKey, map[string]any{"encryption_version": "v1"}), want: `unsupported OpenTofu encryption version "v1"`},
		{name: "no meta", state: envelope(t, testDataKey, nil, nil), want: "no key provider metadata"},
		{name: "chain", state: envelope(t, testDataKey, map[string]any{"key_provider.pbkdf2.a": validMeta, "key_provider.pbkdf2.b": validMeta}, nil), want: "chained key providers are not supported (key_provider.pbkdf2.a, key_provider.pbkdf2.b)"},
		{name: "no config", state: pbkdf2State, want: "no passphrase is configured"},
		{name: "passphrase env not set", state: pbkdf2State, cfg: &EncryptionConfig{KeyProviders: map[string]KeyProviderConfig{metaKey: {PassphraseEnv: "TFSTATE_LOOKUP_TEST_UNSET"}}}, want: "TFSTATE_LOOKUP_TEST_UNSET is not set"},
		{name: "wrong passphrase", state: pbkdf2State, cfg: &EncryptionConfig{KeyProviders: map[string]KeyProviderConfig{metaKey: {PassphraseEnv: "TFSTATE_LOOKUP_TEST_WRONG"}}}, want: "wrong key or passphrase"},
		{name: "passphrase func error", state: pbkdf2State, cfg: &EncryptionConfig{PassphraseFunc: func(context.Context, string) (string, error) { return "", errors.New("boom") }}, want: "boom"},
		{name: "alias without type", state: pbkdf2Envelope(t, "my-alias", nil), cfg: passphraseEnvConfig("my-alias", ""), want: "unknown key provider type"},
		{name: "unsupported key provider", state: envelope(t, testDataKey, map[string]any{"key_provider.openbao.main": map[string]string{}}, nil), want: `key provider type "openbao" is not supported`},
		{name: "unsupported hash", state: withMeta(func(m *pbkdf2Meta) { m.HashFunction = "md5" }), cfg: passphraseEnvConfig(metaKey, ""), want: "unsupported hash function"},
		{name: "too many iterations", state: withMeta(func(m *pbkdf2Meta) { m.Iterations = maxPBKDF2Iterations + 1 }), cfg: passphraseEnvConfig(metaKey, ""), want: "invalid pbkdf2 metadata"},
		{name: "empty salt", state: withMeta(func(m *pbkdf2Meta) { m.Salt = nil }), cfg: passphraseEnvConfig(metaKey, ""), want: "invalid pbkdf2 metadata"},
		{name: "serial mismatch", state: pbkdf2Envelope(t, metaKey, map[string]any{"serial": 9}), cfg: passphraseEnvConfig(metaKey, ""), want: "serial mismatch"},
		{name: "lineage mismatch", state: pbkdf2Envelope(t, metaKey, map[string]any{"lineage": "other"}), cfg: passphraseEnvConfig(metaKey, ""), want: "lineage mismatch"},
		{name: "short data", state: pbkdf2Envelope(t, metaKey, map[string]any{"encrypted_data": []byte("short")}), cfg: passphraseEnvConfig(metaKey, ""), want: "encrypted data is too short"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := DecryptState(t.Context(), tt.state, tt.cfg)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestIsEncryptedState(t *testing.T) {
	for in, want := range map[string]bool{
		`{"encryption_version":"v0"}`: true,
		testPlainState:                false,
		`{`:                           false,
		`[]`:                          false,
	} {
		if got := IsEncryptedState([]byte(in)); got != want {
			t.Errorf("IsEncryptedState(%s) = %v, want %v", in, got, want)
		}
	}
}

func TestParseEncryptionConfig(t *testing.T) {
	c, err := ParseEncryptionConfig(`{"key_providers":{"key_provider.gcp_kms.main":{"kms_encryption_key":"projects/p/locations/l/keyRings/r/cryptoKeys/k"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.KeyProviders["key_provider.gcp_kms.main"].KMSEncryptionKey; got != "projects/p/locations/l/keyRings/r/cryptoKeys/k" {
		t.Errorf("kms_encryption_key = %q", got)
	}
	// A secret must not be written in the config; unknown fields are rejected.
	if _, err := ParseEncryptionConfig(`{"key_providers":{"key_provider.pbkdf2.main":{"passphrase":"secret"}}}`); err == nil {
		t.Error("expected an error for an unknown field")
	}
}

// testdata/pbkdf2.tfstate is written by OpenTofu v1.13.12 from testdata/main.tf.
func TestDecryptStateFixture(t *testing.T) {
	t.Setenv(testEnvKey, testPassphrase)
	b, err := os.ReadFile("testdata/pbkdf2.tfstate")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := DecryptState(t.Context(), b, passphraseEnvConfig("key_provider.pbkdf2.main", ""))
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Version int `json:"version"`
		Outputs map[string]struct {
			Value string `json:"value"`
		} `json:"outputs"`
	}
	if err := json.Unmarshal(plain, &state); err != nil {
		t.Fatal(err)
	}
	if state.Version != 4 || state.Outputs["foo"].Value != "bar" {
		t.Errorf("unexpected state: %s", plain)
	}
}
