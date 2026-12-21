//go:build !no_s3

package opentofu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/kms"
)

type awsKMSMeta struct {
	CiphertextBlob    []byte            `json:"ciphertext_blob"`
	EncryptionContext map[string]string `json:"encryption_context,omitempty"`
}

// awsKMSDecrypt calls KMS Decrypt. It is a variable to be replaced in tests.
var awsKMSDecrypt = func(ctx context.Context, region string, in *kms.DecryptInput) ([]byte, error) {
	var opts []func(*config.LoadOptions) error
	if region != "" {
		opts = append(opts, config.WithRegion(region))
	}
	c, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, err
	}
	out, err := kms.NewFromConfig(c).Decrypt(ctx, in)
	if err != nil {
		return nil, err
	}
	return out.Plaintext, nil
}

// awsKMSKey decrypts the data key stored in the metadata by AWS KMS.
func awsKMSKey(ctx context.Context, meta []byte, kp KeyProviderConfig) ([]byte, error) {
	var m awsKMSMeta
	if err := json.Unmarshal(meta, &m); err != nil {
		return nil, fmt.Errorf("invalid aws_kms metadata: %w", err)
	}
	if len(m.CiphertextBlob) == 0 {
		return nil, errors.New("invalid aws_kms metadata: ciphertext_blob is empty")
	}
	in := &kms.DecryptInput{
		CiphertextBlob:    m.CiphertextBlob,
		EncryptionContext: m.EncryptionContext,
	}
	region := kp.Region
	if kp.KMSKeyID != "" {
		// KeyId is optional for symmetric keys; KMS finds the key from the ciphertext.
		in.KeyId = aws.String(kp.KMSKeyID)
		if a, err := arn.Parse(kp.KMSKeyID); err == nil && region == "" {
			region = a.Region
		}
	}
	return awsKMSDecrypt(ctx, region, in)
}
