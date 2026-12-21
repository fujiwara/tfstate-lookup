//go:build !no_gcs

package opentofu

import (
	"context"
	"strings"
	"testing"

	"cloud.google.com/go/kms/apiv1/kmspb"
	"google.golang.org/api/option"
)

func TestDecryptStateGCPKMS(t *testing.T) {
	const metaKey = "key_provider.gcp_kms.main"
	const keyName = "projects/p/locations/global/keyRings/r/cryptoKeys/k"
	state := envelope(t, testDataKey, map[string]any{metaKey: gcpKMSMeta{Ciphertext: []byte("wrapped-key")}}, nil)

	// additional_authenticated_data is base64 encoded in the config, as in OpenTofu.
	for aadBase64, aad := range map[string]string{"": "", "bXktYWFk": "my-aad"} {
		t.Run("aad="+aad, func(t *testing.T) {
			orig := gcpKMSDecrypt
			defer func() { gcpKMSDecrypt = orig }()
			gcpKMSDecrypt = func(_ context.Context, opts []option.ClientOption, req *kmspb.DecryptRequest) ([]byte, error) {
				if len(opts) != 1 {
					t.Errorf("%d client options, want 1", len(opts))
				}
				if req.Name != keyName || string(req.Ciphertext) != "wrapped-key" || string(req.AdditionalAuthenticatedData) != aad {
					t.Errorf("unexpected request: %v", req)
				}
				return testDataKey, nil
			}
			cfg := &EncryptionConfig{KeyProviders: map[string]KeyProviderConfig{
				metaKey: {KMSEncryptionKey: keyName, AdditionalAuthenticatedData: aadBase64},
			}}
			cfg.SetGCPKMSClientOptions(option.WithEndpoint("localhost:4588"))
			plain, err := DecryptState(t.Context(), state, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if string(plain) != testPlainState {
				t.Errorf("plain = %s", plain)
			}
		})
	}
}

func TestDecryptStateGCPKMSErrors(t *testing.T) {
	const metaKey = "key_provider.gcp_kms.main"
	state := envelope(t, testDataKey, map[string]any{metaKey: gcpKMSMeta{Ciphertext: []byte("wrapped-key")}}, nil)
	if _, err := DecryptState(t.Context(), state, &EncryptionConfig{}); err == nil || !strings.Contains(err.Error(), `"kms_encryption_key" is required`) {
		t.Errorf("err = %v, want it to require kms_encryption_key", err)
	}
	invalidAAD := &EncryptionConfig{KeyProviders: map[string]KeyProviderConfig{
		metaKey: {KMSEncryptionKey: "projects/p/locations/global/keyRings/r/cryptoKeys/k", AdditionalAuthenticatedData: "not base64!"},
	}}
	if _, err := DecryptState(t.Context(), state, invalidAAD); err == nil || !strings.Contains(err.Error(), "must be valid standard base64") {
		t.Errorf("err = %v, want a base64 error", err)
	}
	empty := envelope(t, testDataKey, map[string]any{metaKey: gcpKMSMeta{}}, nil)
	if _, err := DecryptState(t.Context(), empty, &EncryptionConfig{}); err == nil || !strings.Contains(err.Error(), "ciphertext is empty") {
		t.Errorf("err = %v, want an empty ciphertext error", err)
	}
}
