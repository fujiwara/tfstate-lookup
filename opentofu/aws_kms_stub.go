//go:build no_s3

package opentofu

import (
	"context"
	"errors"
)

func awsKMSKey(ctx context.Context, meta []byte, kp KeyProviderConfig) ([]byte, error) {
	return nil, errors.New("aws_kms key provider is not available (built with no_s3 tag)")
}
