package tfstate

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"time"
)

// fetchMaxAttempts is the number of attempts to fetch a remote state.
const fetchMaxAttempts = 3

// fetchRetryDelay is the base delay before fetching a remote state again.
var fetchRetryDelay = 200 * time.Millisecond

// opener opens a tfstate source. The body is read by fetch.
type opener func(ctx context.Context) (io.ReadCloser, error)

// fetch opens a source and reads the whole body.
//
// The clients of the backends retry the request, but not an error that
// happens while the response body is read (e.g. connection reset by peer).
// So when reading the body fails, fetch opens the source again, up to
// maxAttempts times in total. Such an error comes after the backend accepted
// the request, so it is retried whatever it is, unless ctx is done.
// An error of open is returned as is.
func fetch(ctx context.Context, open opener, maxAttempts int) ([]byte, error) {
	var lastErr error
	for attempt := range maxAttempts {
		if attempt > 0 {
			delay := fetchRetryDelay << (attempt - 1)
			delay += rand.N(delay/2 + 1) // jitter
			select {
			case <-ctx.Done():
				return nil, lastErr
			case <-time.After(delay):
			}
		}
		rc, err := open(ctx)
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err == nil {
			return b, nil
		}
		lastErr = fmt.Errorf("failed to read body: %w", err)
		if ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}

func strp(v any) *string {
	if v == nil {
		return nil
	}
	if vs, ok := v.(string); ok {
		return &vs
	}
	return nil
}

func strpe(v any) *string {
	empty := ""
	if v == nil {
		return &empty
	}
	if vs, ok := v.(string); ok {
		return &vs
	}
	return &empty
}

func readRemoteState(ctx context.Context, b *backend, ws string) (io.ReadCloser, error) {
	switch b.Type {
	case "gcs":
		return readGCSState(ctx, b.Config, ws)
	case "azurerm":
		return readAzureRMState(ctx, b.Config, ws)
	case "s3":
		return readS3State(ctx, b.Config, ws)
	case "remote":
		return readTFEState(ctx, b.Config, ws)
	default:
		return nil, fmt.Errorf("backend type %s is not supported", b.Type)
	}
}
