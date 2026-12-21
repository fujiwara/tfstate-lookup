//go:build !no_gcs

package opentofu

import (
	"fmt"
	"os"
	"testing"
	"time"

	kms "cloud.google.com/go/kms/apiv1"
	"cloud.google.com/go/kms/apiv1/kmspb"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// TestDecryptStateGCPKMSEmulator runs against a Cloud KMS emulator, when its
// gRPC address (e.g. localhost:4588) is given by TFSTATE_LOOKUP_TEST_GCP_KMS_ENDPOINT.
// It wraps a data key in the same way as OpenTofu's gcp_kms key provider does.
func TestDecryptStateGCPKMSEmulator(t *testing.T) {
	endpoint := os.Getenv("TFSTATE_LOOKUP_TEST_GCP_KMS_ENDPOINT")
	if endpoint == "" {
		t.Skip("TFSTATE_LOOKUP_TEST_GCP_KMS_ENDPOINT is not set")
	}
	ctx := t.Context()
	opts := []option.ClientOption{
		option.WithEndpoint(endpoint),
		option.WithoutAuthentication(),
		option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
	}
	client, err := kms.NewKeyManagementClient(ctx, opts...)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	location := "projects/tfstate-lookup-test/locations/global"
	keyRingID := fmt.Sprintf("test-%d", time.Now().UnixNano())
	keyRing, err := client.CreateKeyRing(ctx, &kmspb.CreateKeyRingRequest{Parent: location, KeyRingId: keyRingID})
	if err != nil {
		t.Fatal(err)
	}
	key, err := client.CreateCryptoKey(ctx, &kmspb.CreateCryptoKeyRequest{
		Parent:      keyRing.Name,
		CryptoKeyId: "main",
		CryptoKey:   &kmspb.CryptoKey{Purpose: kmspb.CryptoKey_ENCRYPT_DECRYPT},
	})
	if err != nil {
		t.Fatal(err)
	}

	const metaKey = "key_provider.gcp_kms.main"
	for aadBase64, aad := range map[string]string{"": "", "bXktYWFk": "my-aad"} {
		t.Run("aad="+aad, func(t *testing.T) {
			enc, err := client.Encrypt(ctx, &kmspb.EncryptRequest{
				Name:                        key.Name,
				Plaintext:                   testDataKey,
				AdditionalAuthenticatedData: []byte(aad),
			})
			if err != nil {
				t.Fatal(err)
			}
			state := envelope(t, testDataKey, map[string]any{metaKey: gcpKMSMeta{Ciphertext: enc.Ciphertext}}, nil)

			cfg := &EncryptionConfig{KeyProviders: map[string]KeyProviderConfig{
				metaKey: {KMSEncryptionKey: key.Name, AdditionalAuthenticatedData: aadBase64},
			}}
			cfg.SetGCPKMSClientOptions(opts...)
			plain, err := DecryptState(ctx, state, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if string(plain) != testPlainState {
				t.Errorf("plain = %s", plain)
			}

			// A wrong additional authenticated data must be rejected by KMS.
			wrong := &EncryptionConfig{KeyProviders: map[string]KeyProviderConfig{
				metaKey: {KMSEncryptionKey: key.Name, AdditionalAuthenticatedData: "d3Jvbmc="},
			}}
			wrong.SetGCPKMSClientOptions(opts...)
			if _, err := DecryptState(ctx, state, wrong); err == nil {
				t.Error("expected an error for a wrong additional authenticated data")
			}
		})
	}
}
