//go:build !no_tfe

package tfstate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newDiscoveryServer(t *testing.T, doc string, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/terraform.json" || status != http.StatusOK {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprint(w, doc)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDiscoverTFE(t *testing.T) {
	tests := []struct {
		name     string
		doc      string
		status   int
		wantPath string
		wantAddr string // empty means the test server address
		wantErr  bool
	}{
		{name: "relative", doc: `{"tfe.v2":"/remote/tfe/v2/"}`, status: 200, wantPath: "/remote/tfe/v2/"},
		{name: "no trailing slash", doc: `{"tfe.v2":"/remote/tfe/v2"}`, status: 200, wantPath: "/remote/tfe/v2/"},
		{name: "other versions ignored", doc: `{"tfe.v2.1":"/other/"}`, status: 200, wantErr: true},
		{name: "embedded credentials", doc: `{"tfe.v2":"https://user:pass@example.com/api/v2/"}`, status: 200, wantErr: true},
		{name: "absolute other host", doc: `{"tfe.v2":"https://api.example.com/api/v2/"}`, status: 200, wantAddr: "https://api.example.com", wantPath: "/api/v2/"},
		{name: "invalid scheme", doc: `{"tfe.v2":"ftp://example.com/api/v2/"}`, status: 200, wantErr: true},
		{name: "missing service", doc: `{}`, status: 200, wantErr: true},
		{name: "invalid json", doc: `not json`, status: 200, wantErr: true},
		{name: "not found", status: 404, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newDiscoveryServer(t, tt.doc, tt.status)
			ep, err := discoverTFE(context.Background(), srv.URL)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantAddr := tt.wantAddr
			if wantAddr == "" {
				wantAddr = srv.URL
			}
			if ep.address != wantAddr || ep.basePath != tt.wantPath {
				t.Errorf("got %s %s, want %s %s", ep.address, ep.basePath, wantAddr, tt.wantPath)
			}
		})
	}
}

func TestDiscoverTFERedirect(t *testing.T) {
	target := newDiscoveryServer(t, `{"tfe.v2":"/remote/tfe/v2/"}`, http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer srv.Close()
	ep, err := discoverTFE(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if ep.address != target.URL {
		t.Errorf("address = %s, want redirect target %s", ep.address, target.URL)
	}
}

func TestDiscoverTFENotProvided(t *testing.T) {
	for name, srv := range map[string]*httptest.Server{
		"404":     newDiscoveryServer(t, "", http.StatusNotFound),
		"missing": newDiscoveryServer(t, `{}`, http.StatusOK),
	} {
		if _, err := discoverTFE(context.Background(), srv.URL); !errors.Is(err, errTFEServiceNotProvided) {
			t.Errorf("%s: err = %v, want errTFEServiceNotProvided", name, err)
		}
	}
	srv := newDiscoveryServer(t, "", http.StatusOK)
	if _, err := discoverTFE(context.Background(), srv.URL); err == nil || errors.Is(err, errTFEServiceNotProvided) {
		t.Errorf("invalid JSON: err = %v, want a decode error", err)
	}
}

func TestDiscoverTFERejectsDowngrade(t *testing.T) {
	plain := newDiscoveryServer(t, `{"tfe.v2":"/api/v2/"}`, http.StatusOK)
	tests := []struct {
		name    string
		handler http.HandlerFunc
		wantErr bool
	}{
		{name: "relative stays https", handler: func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"tfe.v2":"/api/v2/"}`)
		}},
		{name: "absolute http URL", wantErr: true, handler: func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"tfe.v2":"http://example.com/api/v2/"}`)
		}},
		{name: "redirect to http", wantErr: true, handler: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, plain.URL+r.URL.Path, http.StatusFound)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(tt.handler)
			defer srv.Close()
			orig := tfeDiscoveryClient
			tfeDiscoveryClient = srv.Client()
			defer func() { tfeDiscoveryClient = orig }()

			ep, err := discoverTFE(context.Background(), srv.URL)
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "downgrades https") {
					t.Fatalf("err = %v, want a downgrade error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if ep.address != srv.URL {
				t.Errorf("address = %s, want %s", ep.address, srv.URL)
			}
		})
	}
}

func TestReadTFEAtReportsDiscoveryFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	_, err := readTFEAt(context.Background(), srv.URL, true, "org", "ws", "secret")
	if err == nil || !strings.Contains(err.Error(), "service discovery also failed") {
		t.Errorf("err = %v, want it to mention the discovery failure", err)
	}
}

func TestDiscoverTFECache(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		fmt.Fprint(w, `{"tfe.v2":"/remote/tfe/v2/"}`)
	}))
	defer srv.Close()
	for range 3 {
		if _, err := discoverTFE(context.Background(), srv.URL); err != nil {
			t.Fatal(err)
		}
	}
	if hits != 1 {
		t.Errorf("discovery requested %d times, want 1", hits)
	}
}

// fakeTFEServer serves a minimal TFE-compatible API under apiPath.
func fakeTFEServer(t *testing.T, apiPath string, advertise bool) *httptest.Server {
	t.Helper()
	const state = `{"version":4,"outputs":{"foo":{"value":"bar","type":"string"}},"resources":[]}`
	mux := http.NewServeMux()
	if advertise {
		mux.HandleFunc("/.well-known/terraform.json", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"tfe.v2":%q}`, apiPath)
		})
	}
	mux.HandleFunc(apiPath+"organizations/org/workspaces/ws", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.api+json")
		fmt.Fprint(w, `{"data":{"id":"ws-1","type":"workspaces","attributes":{"name":"ws"}}}`)
	})
	mux.HandleFunc(apiPath+"workspaces/ws-1/current-state-version", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.api+json")
		fmt.Fprintf(w, `{"data":{"id":"sv-1","type":"state-versions","attributes":{"hosted-state-download-url":"http://%s/state.json"}}}`, r.Host)
	})
	mux.HandleFunc("/state.json", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, state)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestReadTFEAt(t *testing.T) {
	tests := []struct {
		name      string
		apiPath   string
		advertise bool
	}{
		{name: "discovered custom path", apiPath: "/remote/tfe/v2/", advertise: true},
		{name: "fallback to default path", apiPath: "/api/v2/", advertise: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := fakeTFEServer(t, tt.apiPath, tt.advertise)
			rc, err := readTFEAt(context.Background(), srv.URL, true, "org", "ws", "secret")
			if err != nil {
				t.Fatal(err)
			}
			defer rc.Close()
			b, err := io.ReadAll(rc)
			if err != nil {
				t.Fatal(err)
			}
			if len(b) == 0 {
				t.Error("empty state")
			}
		})
	}
}
