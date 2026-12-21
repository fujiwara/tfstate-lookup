//go:build no_gcs

package opentofu

import (
	"context"
	"errors"
)

func gcpKMSKey(ctx context.Context, cfg *EncryptionConfig, meta []byte, kp KeyProviderConfig) ([]byte, error) {
	return nil, errors.New("gcp_kms key provider is not available (built with no_gcs tag)")
}
