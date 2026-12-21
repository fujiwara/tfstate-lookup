//go:build !no_s3

package opentofu

import (
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/kms/types"
)

// TestDecryptStateAWSKMSEmulator runs against an AWS KMS emulator, when its
// endpoint (e.g. https://127.0.0.1:9297) is given by TFSTATE_LOOKUP_TEST_AWS_KMS_ENDPOINT.
// TFSTATE_LOOKUP_TEST_AWS_KMS_CA_BUNDLE is the CA certificate of the emulator, if any.
// It generates a data key in the same way as OpenTofu's aws_kms key provider does.
func TestDecryptStateAWSKMSEmulator(t *testing.T) {
	endpoint := os.Getenv("TFSTATE_LOOKUP_TEST_AWS_KMS_ENDPOINT")
	if endpoint == "" {
		t.Skip("TFSTATE_LOOKUP_TEST_AWS_KMS_ENDPOINT is not set")
	}
	t.Setenv("AWS_ENDPOINT_URL_KMS", endpoint)
	if ca := os.Getenv("TFSTATE_LOOKUP_TEST_AWS_KMS_CA_BUNDLE"); ca != "" {
		t.Setenv("AWS_CA_BUNDLE", ca)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "dummy")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "dummy")
	t.Setenv("AWS_REGION", "ap-northeast-1")
	ctx := t.Context()

	awsCfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	client := kms.NewFromConfig(awsCfg)
	key, err := client.CreateKey(ctx, &kms.CreateKeyInput{})
	if err != nil {
		t.Fatal(err)
	}
	encCtx := map[string]string{"app": "tfstate-lookup-test"}
	dataKey, err := client.GenerateDataKey(ctx, &kms.GenerateDataKeyInput{
		KeyId:             key.KeyMetadata.KeyId,
		KeySpec:           types.DataKeySpecAes256,
		EncryptionContext: encCtx,
	})
	if err != nil {
		t.Fatal(err)
	}

	const metaKey = "key_provider.aws_kms.main"
	state := envelope(t, dataKey.Plaintext, map[string]any{
		metaKey: awsKMSMeta{CiphertextBlob: dataKey.CiphertextBlob, EncryptionContext: encCtx},
	}, nil)

	for name, cfg := range map[string]*EncryptionConfig{
		"no config": {},
		"key arn":   {KeyProviders: map[string]KeyProviderConfig{metaKey: {KMSKeyID: *key.KeyMetadata.Arn}}},
	} {
		t.Run(name, func(t *testing.T) {
			plain, err := DecryptState(ctx, state, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if string(plain) != testPlainState {
				t.Errorf("plain = %s", plain)
			}
		})
	}

	// A wrong encryption context must be rejected by KMS.
	wrong := envelope(t, dataKey.Plaintext, map[string]any{
		metaKey: awsKMSMeta{CiphertextBlob: dataKey.CiphertextBlob, EncryptionContext: map[string]string{"app": "other"}},
	}, nil)
	if _, err := DecryptState(ctx, wrong, &EncryptionConfig{}); err == nil {
		t.Error("expected an error for a wrong encryption context")
	}
}
