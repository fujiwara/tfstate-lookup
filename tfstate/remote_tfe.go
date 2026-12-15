//go:build !no_tfe

package tfstate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	tfe "github.com/hashicorp/go-tfe"
	"golang.org/x/net/idna"
)

func readTFEState(ctx context.Context, config map[string]any, ws string) (io.ReadCloser, error) {
	hostname, organization, token := *strpe(config["hostname"]), *strp(config["organization"]), *strpe(config["token"])
	if token == "" {
		token = os.Getenv("TFE_TOKEN")
	}

	workspaces, ok := config["workspaces"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("failed to parse workspaces")
	}

	name, prefix := *strpe(workspaces["name"]), *strpe(workspaces["prefix"])
	if name != "" {
		return readTFE(ctx, hostname, organization, name, token)
	}

	if prefix != "" {
		return readTFE(ctx, hostname, organization, prefix+ws, token)
	}

	return nil, fmt.Errorf("workspaces requires either name or prefix")
}

func readTFE(ctx context.Context, hostname string, organization string, ws string, token string) (io.ReadCloser, error) {
	address := tfe.DefaultAddress // https://app.terraform.io; discovery is skipped when no hostname is given
	if hostname = strings.TrimSpace(hostname); hostname != "" {
		var err error
		if hostname, err = normalizeTFEHostname(hostname); err != nil {
			return nil, err
		}
		address = "https://" + hostname
	}
	return readTFEAt(ctx, address, hostname != "", organization, ws, token)
}

func readTFEAt(ctx context.Context, address string, discover bool, organization string, ws string, token string) (io.ReadCloser, error) {
	var basePath string
	var discoveryErr error
	if discover {
		// Terraform-compatible servers (e.g. Terrakube) may serve the API under a
		// path other than /api/v2/; use service discovery, falling back to the default.
		ep, err := discoverTFE(ctx, address)
		switch {
		case err == nil:
			address, basePath = ep.address, ep.basePath
		case !errors.Is(err, errTFEServiceNotProvided):
			discoveryErr = err
		}
	}
	// A failed discovery is reported only if the fallback request fails as well.
	withDiscoveryErr := func(err error) error {
		if err == nil || discoveryErr == nil {
			return err
		}
		return fmt.Errorf("%w (tfe service discovery also failed: %v)", err, discoveryErr)
	}

	client, err := tfe.NewClient(&tfe.Config{
		Address:  address,
		BasePath: basePath,
		Token:    token,
	})
	if err != nil {
		return nil, withDiscoveryErr(err)
	}

	workspace, err := client.Workspaces.Read(ctx, organization, ws)
	if err != nil {
		return nil, withDiscoveryErr(err)
	}
	state, err := client.StateVersions.ReadCurrent(ctx, workspace.ID)
	if err != nil {
		return nil, withDiscoveryErr(err)
	}
	req, err := http.NewRequest(http.MethodGet, state.DownloadURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Add("Authorization", "Bearer "+token)
	return readHTTPWithRequest(ctx, req)
}

// normalizeTFEHostname lowercases the host and converts internationalized
// names to ASCII (Punycode), keeping any port.
func normalizeTFEHostname(hostname string) (string, error) {
	if strings.ContainsAny(hostname, "/@") {
		return "", fmt.Errorf("invalid hostname %q: need just a hostname and optional port", hostname)
	}
	host, port := hostname, ""
	if i := strings.LastIndex(hostname, ":"); i != -1 && !strings.HasSuffix(hostname, "]") {
		host, port = hostname[:i], hostname[i:]
	}
	if !strings.HasPrefix(host, "[") {
		ascii, err := idna.Lookup.ToASCII(host)
		if err != nil {
			return "", fmt.Errorf("invalid hostname %q: %w", hostname, err)
		}
		host = ascii
	}
	return strings.ToLower(host) + port, nil
}

type tfeEndpoint struct {
	address  string
	basePath string
}

const (
	tfeServiceID        = "tfe.v2"
	tfeDiscoveryTimeout = 10 * time.Second
)

// errTFEServiceNotProvided means the host has no discovery document or does not advertise tfe.v2.
var errTFEServiceNotProvided = errors.New("tfe.v2 service not provided")

// tfeDiscoveryCache caches successful discovery results by server address.
var tfeDiscoveryCache sync.Map

// discoverTFE resolves the TFE API endpoint from {address}/.well-known/terraform.json.
func discoverTFE(ctx context.Context, address string) (*tfeEndpoint, error) {
	if v, ok := tfeDiscoveryCache.Load(address); ok {
		return v.(*tfeEndpoint), nil
	}

	ctx, cancel := context.WithTimeout(ctx, tfeDiscoveryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"/.well-known/terraform.json", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, errTFEServiceNotProvided
	default:
		return nil, fmt.Errorf("service discovery failed: %s", resp.Status)
	}
	var services map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&services); err != nil {
		return nil, fmt.Errorf("failed to decode discovery document: %w", err)
	}

	service, _ := services[tfeServiceID].(string)
	if service == "" {
		return nil, errTFEServiceNotProvided
	}
	ref, err := url.Parse(service)
	if err != nil {
		return nil, err
	}
	// Resolve against the final URL, in case the discovery document was redirected.
	u := resp.Request.URL.ResolveReference(ref)
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid %s service URL: %q", tfeServiceID, service)
	}
	if u.User != nil {
		return nil, fmt.Errorf("embedded credentials are not permitted in %s service URL", tfeServiceID)
	}
	path := u.Path
	if !strings.HasSuffix(path, "/") {
		path += "/"
	}
	ep := &tfeEndpoint{address: u.Scheme + "://" + u.Host, basePath: path}
	tfeDiscoveryCache.Store(address, ep)
	return ep, nil
}
