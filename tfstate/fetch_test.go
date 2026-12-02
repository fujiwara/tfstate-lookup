package tfstate

import (
	"context"
	"errors"
	"io"
	"strings"
	"syscall"
	"testing"
	"time"
)

const fetchTestState = `{"version":4,"outputs":{"foo":{"value":"bar","type":"string"}}}`

// brokenReader returns a part of the content, and then fails.
type brokenReader struct {
	r   io.Reader
	err error
}

func (b *brokenReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err == io.EOF {
		return n, b.err
	}
	return n, err
}

// flakyOpener returns an opener whose body fails to read for the first
// failures times, and the number of times it was called.
func flakyOpener(failures int, readErr error) (opener, *int) {
	calls := 0
	return func(context.Context) (io.ReadCloser, error) {
		calls++
		if calls <= failures {
			half := fetchTestState[:len(fetchTestState)/2]
			return io.NopCloser(&brokenReader{r: strings.NewReader(half), err: readErr}), nil
		}
		return io.NopCloser(strings.NewReader(fetchTestState)), nil
	}, &calls
}

func setFetchRetryDelay(t *testing.T, d time.Duration) {
	t.Helper()
	orig := fetchRetryDelay
	fetchRetryDelay = d
	t.Cleanup(func() { fetchRetryDelay = orig })
}

func TestFetch(t *testing.T) {
	setFetchRetryDelay(t, time.Millisecond)
	openErr := errors.New("access denied")
	tests := []struct {
		name        string
		failures    int
		maxAttempts int
		wantCalls   int
		wantErr     error
	}{
		{name: "no error", failures: 0, maxAttempts: 3, wantCalls: 1},
		{name: "recovered", failures: 2, maxAttempts: 3, wantCalls: 3},
		{name: "attempts exhausted", failures: 3, maxAttempts: 3, wantCalls: 3, wantErr: syscall.ECONNRESET},
		{name: "no retry", failures: 1, maxAttempts: 1, wantCalls: 1, wantErr: syscall.ECONNRESET},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			open, calls := flakyOpener(tt.failures, syscall.ECONNRESET)
			b, err := fetch(t.Context(), open, tt.maxAttempts)
			if *calls != tt.wantCalls {
				t.Errorf("open was called %d times, want %d", *calls, tt.wantCalls)
			}
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("unexpected error: %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if string(b) != fetchTestState {
				t.Errorf("unexpected body: %s", b)
			}
		})
	}

	t.Run("open error is not retried", func(t *testing.T) {
		calls := 0
		_, err := fetch(t.Context(), func(context.Context) (io.ReadCloser, error) {
			calls++
			return nil, openErr
		}, 3)
		if !errors.Is(err, openErr) {
			t.Errorf("unexpected error: %v, want %v", err, openErr)
		}
		if calls != 1 {
			t.Errorf("open was called %d times, want 1", calls)
		}
	})

	t.Run("context canceled", func(t *testing.T) {
		setFetchRetryDelay(t, time.Minute)
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		_, err := fetch(ctx, func(context.Context) (io.ReadCloser, error) {
			calls++
			cancel()
			return io.NopCloser(&brokenReader{r: strings.NewReader(""), err: context.Canceled}), nil
		}, 3)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("unexpected error: %v, want %v", err, context.Canceled)
		}
		if calls != 1 {
			t.Errorf("open was called %d times, want 1", calls)
		}
	})
}

func TestReadErrorMessage(t *testing.T) {
	t.Run("read error", func(t *testing.T) {
		r := &brokenReader{r: strings.NewReader(fetchTestState[:10]), err: syscall.ECONNRESET}
		_, err := Read(t.Context(), r)
		if !errors.Is(err, syscall.ECONNRESET) {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Contains(err.Error(), "invalid json") {
			t.Errorf("a read error must not be reported as invalid json: %v", err)
		}
	})
	t.Run("invalid json", func(t *testing.T) {
		_, err := Read(t.Context(), strings.NewReader(fetchTestState[:10]))
		if err == nil || !strings.Contains(err.Error(), "invalid json") {
			t.Errorf("unexpected error: %v", err)
		}
	})
	t.Run("trailing data is ignored", func(t *testing.T) {
		s, err := Read(t.Context(), strings.NewReader(fetchTestState+"\ntrailing"))
		if err != nil {
			t.Fatal(err)
		}
		obj, err := s.Lookup("output.foo")
		if err != nil {
			t.Fatal(err)
		}
		if obj.String() != "bar" {
			t.Errorf("unexpected value: %s", obj)
		}
	})
}
