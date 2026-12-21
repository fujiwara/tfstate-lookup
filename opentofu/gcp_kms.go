//go:build !no_gcs

package opentofu

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	kms "cloud.google.com/go/kms/apiv1"
	"cloud.google.com/go/kms/apiv1/kmspb"
	"google.golang.org/api/option"
)

type gcpKMSMeta struct {
	Ciphertext []byte `json:"ciphertext"`
}

// SetGCPKMSClientOptions sets the options of the Cloud KMS client used by the
// gcp_kms key provider, e.g. option.WithEndpoint to use an emulator.
// It is not available when built with the no_gcs tag.
func (cfg *EncryptionConfig) SetGCPKMSClientOptions(opts ...option.ClientOption) {
	cfg.gcpKMSClientOptions = opts
}

// gcpKMSDecrypt calls Cloud KMS Decrypt. It is a variable to be replaced in tests.
var gcpKMSDecrypt = func(ctx context.Context, opts []option.ClientOption, req *kmspb.DecryptRequest) ([]byte, error) {
	client, err := kms.NewKeyManagementClient(ctx, opts...)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	resp, err := client.Decrypt(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.Plaintext, nil
}

// gcpKMSKey decrypts the data key stored in the metadata by Cloud KMS.
func gcpKMSKey(ctx context.Context, cfg *EncryptionConfig, meta []byte, kp KeyProviderConfig) ([]byte, error) {
	var m gcpKMSMeta
	if err := json.Unmarshal(meta, &m); err != nil {
		return nil, fmt.Errorf("invalid gcp_kms metadata: %w", err)
	}
	if len(m.Ciphertext) == 0 {
		return nil, errors.New("invalid gcp_kms metadata: ciphertext is empty")
	}
	if kp.KMSEncryptionKey == "" {
		return nil, fmt.Errorf(`"kms_encryption_key" is required for the gcp_kms key provider in %s`, EncryptionConfigEnvKey)
	}
	req := &kmspb.DecryptRequest{
		Name:       kp.KMSEncryptionKey,
		Ciphertext: m.Ciphertext,
	}
	if kp.AdditionalAuthenticatedData != "" {
		// OpenTofu takes this value as standard base64, and so does this config.
		aad, err := base64.StdEncoding.DecodeString(kp.AdditionalAuthenticatedData)
		if err != nil {
			return nil, fmt.Errorf(`"additional_authenticated_data" must be valid standard base64: %w`, err)
		}
		req.AdditionalAuthenticatedData = aad
	}
	opts, _ := cfg.gcpKMSClientOptions.([]option.ClientOption)
	return gcpKMSDecrypt(ctx, opts, req)
}
