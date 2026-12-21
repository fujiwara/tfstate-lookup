//go:build !no_s3

package opentofu

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
)

func TestDecryptStateAWSKMS(t *testing.T) {
	const metaKey = "key_provider.aws_kms.main"
	const keyARN = "arn:aws:kms:ap-northeast-1:123456789012:key/00000000-0000-0000-0000-000000000000"
	encCtx := map[string]string{"app": "test"}
	state := envelope(t, testDataKey, map[string]any{
		metaKey: awsKMSMeta{CiphertextBlob: []byte("wrapped-key"), EncryptionContext: encCtx},
	}, nil)

	tests := []struct {
		name       string
		cfg        *EncryptionConfig
		wantRegion string
		wantKeyID  *string
	}{
		{name: "no config", cfg: &EncryptionConfig{}},
		{name: "region", cfg: &EncryptionConfig{KeyProviders: map[string]KeyProviderConfig{metaKey: {Region: "us-west-2"}}}, wantRegion: "us-west-2"},
		{name: "key arn", cfg: &EncryptionConfig{KeyProviders: map[string]KeyProviderConfig{metaKey: {KMSKeyID: keyARN}}}, wantRegion: "ap-northeast-1", wantKeyID: aws.String(keyARN)},
		{name: "key alias and region", cfg: &EncryptionConfig{KeyProviders: map[string]KeyProviderConfig{metaKey: {KMSKeyID: "alias/tfstate", Region: "eu-west-1"}}}, wantRegion: "eu-west-1", wantKeyID: aws.String("alias/tfstate")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := awsKMSDecrypt
			defer func() { awsKMSDecrypt = orig }()
			awsKMSDecrypt = func(_ context.Context, region string, in *kms.DecryptInput) ([]byte, error) {
				if region != tt.wantRegion {
					t.Errorf("region = %q, want %q", region, tt.wantRegion)
				}
				if aws.ToString(in.KeyId) != aws.ToString(tt.wantKeyID) || (in.KeyId == nil) != (tt.wantKeyID == nil) {
					t.Errorf("KeyId = %v, want %v", in.KeyId, tt.wantKeyID)
				}
				if string(in.CiphertextBlob) != "wrapped-key" || !maps.Equal(in.EncryptionContext, encCtx) {
					t.Errorf("unexpected input: %q %v", in.CiphertextBlob, in.EncryptionContext)
				}
				return testDataKey, nil
			}
			plain, err := DecryptState(t.Context(), state, tt.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if string(plain) != testPlainState {
				t.Errorf("plain = %s", plain)
			}
		})
	}
}

func TestDecryptStateAWSKMSErrors(t *testing.T) {
	orig := awsKMSDecrypt
	defer func() { awsKMSDecrypt = orig }()
	awsKMSDecrypt = func(context.Context, string, *kms.DecryptInput) ([]byte, error) {
		return nil, errors.New("AccessDeniedException")
	}
	const metaKey = "key_provider.aws_kms.main"
	for want, meta := range map[string]awsKMSMeta{
		"AccessDeniedException":    {CiphertextBlob: []byte("wrapped-key")},
		"ciphertext_blob is empty": {},
	} {
		state := envelope(t, testDataKey, map[string]any{metaKey: meta}, nil)
		if _, err := DecryptState(t.Context(), state, &EncryptionConfig{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to contain %q", err, want)
		}
	}
}
