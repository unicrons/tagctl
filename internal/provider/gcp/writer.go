package gcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"google.golang.org/api/googleapi"
)

// labelAPI writes the labels of the catalog types without a client of their
// own; restLabels implements it, tests fake it.
type labelAPI interface {
	// Update reads the current labels of the resource with that full name,
	// merges the change, validates the result and writes it. Nothing is sent
	// when the labels would not change.
	Update(ctx context.Context, kind assetKind, name string, set map[string]string, remove []string) error
}

// restLabels implements labelAPI over the REST API of each service.
type restLabels struct {
	client *http.Client
	// endpoint, when set, replaces https://<service host> in every URL, so
	// tests can point every service at one server.
	endpoint string
}

// url is the REST URL of a resource: the kind's base and the path of its full
// resource name.
func (r restLabels) url(kind assetKind, name string) (string, error) {
	_, path, ok := fullName(name)
	if !ok {
		return "", fmt.Errorf("invalid id %q, want a full resource name such as //pubsub.googleapis.com/projects/p/topics/t", name)
	}
	if kind.Style == writeGKE {
		// The v1 API addresses zonal clusters under locations too.
		path = strings.Replace(path, "/zones/", "/locations/", 1)
	}
	base := kind.Base
	if location := locationOf(path); kind.RegionalBase != "" && location != "" && location != "global" {
		// The location becomes part of the host name: only a DNS label.
		if !locationPattern.MatchString(location) {
			return "", fmt.Errorf("invalid id %q: location %q is not a GCP location", name, location)
		}
		base = strings.ReplaceAll(kind.RegionalBase, "{location}", location)
	}
	if base == "" {
		return "", fmt.Errorf("invalid id %q: %s needs a regional location", name, kind.Type)
	}
	target := base + path
	if err := checkGoogleURL(target); err != nil {
		return "", fmt.Errorf("invalid id %q: %w", name, err)
	}
	return r.rewrite(target), nil
}

// locationPattern is a GCP region, zone or multi-region: a DNS label.
var locationPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

// checkGoogleURL refuses a URL that is not https on a Google API host, the
// only hosts the label writer sends its access token to.
func checkGoogleURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme != "https" || u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" ||
		!strings.HasSuffix(u.Hostname(), ".googleapis.com") {
		return fmt.Errorf("%s is not a Google API URL", raw)
	}
	return nil
}

// requestTimeout bounds one label API call, so a stalled endpoint cannot hang
// apply; a Compute Engine operation wait is bounded by operationTimeout.
const requestTimeout = 3 * time.Minute

// googleOnlyClient makes an authorised client refuse any request that is not
// https to a Google API host, so its token never leaves Google, and bounds
// each request.
func googleOnlyClient(c *http.Client) *http.Client {
	next := c.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	return &http.Client{Transport: googleOnly{next: next}, Timeout: requestTimeout}
}

type googleOnly struct{ next http.RoundTripper }

func (g googleOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || !strings.HasSuffix(req.URL.Hostname(), ".googleapis.com") {
		return nil, fmt.Errorf("refusing to send credentials to %s://%s", req.URL.Scheme, req.URL.Host)
	}
	return g.next.RoundTrip(req)
}

// locationOf is the location segment of projects/p/locations/<location>/...
func locationOf(path string) string {
	parts := strings.Split(path, "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "locations" {
			return parts[i+1]
		}
	}
	return ""
}

// rewrite points an https URL at the test endpoint, when there is one.
func (r restLabels) rewrite(u string) string {
	if r.endpoint == "" {
		return u
	}
	rest, ok := strings.CutPrefix(u, "https://")
	if !ok {
		return u
	}
	if i := strings.Index(rest, "/"); i >= 0 {
		return r.endpoint + rest[i:]
	}
	return r.endpoint
}

func (r restLabels) Update(ctx context.Context, kind assetKind, name string, set map[string]string, remove []string) error {
	url, err := r.url(kind, name)
	if err != nil {
		return err
	}
	current, err := r.call(ctx, http.MethodGet, url, nil, "")
	if err != nil {
		return err
	}
	labels := labelsAt(current, kind.Labels)
	merged := mergeLabels(labels, set, remove)
	if err = validateLabels(merged); err != nil {
		return err
	}
	if maps.Equal(merged, labels) {
		return nil
	}

	switch kind.Style {
	case writeCompute:
		op, callErr := r.call(ctx, http.MethodPost, url+"/setLabels",
			map[string]any{labelsField: merged, "labelFingerprint": current["labelFingerprint"]}, "")
		if callErr != nil {
			return callErr
		}
		return r.waitCompute(ctx, op)
	case writeGKE:
		_, err = r.call(ctx, http.MethodPost, url+":setResourceLabels",
			map[string]any{"resourceLabels": merged, "labelFingerprint": current["labelFingerprint"]}, "")
	case writeMask:
		mask := kind.Mask
		if mask == "" {
			mask = kind.Labels
		}
		_, err = r.call(ctx, http.MethodPatch, url+"?updateMask="+mask, nest(kind.Labels, merged), "")
	case writePatch:
		_, err = r.call(ctx, http.MethodPatch, url, nest(kind.Labels, merged), "")
	case writeReplace:
		// The patch replaces the resource: send it whole, as read, with the
		// new labels. Its etag makes the write fail if it changed meanwhile.
		setLabelsAt(current, kind.Labels, merged)
		_, err = r.call(ctx, http.MethodPatch, url, current, "")
	case writeWrapped:
		_, err = r.call(ctx, http.MethodPatch, url, map[string]any{kind.Wrapper: map[string]any{labelsField: merged}, kind.Mask: labelsField}, "")
	case writeMerge:
		// The patch merges label keys: send what changes, and null for each
		// label that goes. BigQuery takes the etag as a precondition.
		change := map[string]any{}
		for key, value := range merged {
			if old, ok := labels[key]; !ok || old != value {
				change[key] = value
			}
		}
		for key := range labels {
			if _, ok := merged[key]; !ok {
				change[key] = nil
			}
		}
		etag, _ := current["etag"].(string)
		if !strings.Contains(kind.Base, "bigquery") {
			etag = ""
		}
		_, err = r.call(ctx, http.MethodPatch, url, nest(kind.Labels, change), etag)
	default:
		return fmt.Errorf("resource type %q cannot be labelled by tagctl", kind.Type)
	}
	return err
}

// waitCompute polls a Compute Engine operation until it is done, so the next
// fingerprint read sees the new labels.
func (r restLabels) waitCompute(ctx context.Context, op map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	for op["status"] != "DONE" {
		link, _ := op["selfLink"].(string)
		if link == "" {
			return fmt.Errorf("operation %v has no selfLink to wait on", op["name"])
		}
		var err error
		if op, err = r.call(ctx, http.MethodPost, r.rewrite(link)+"/wait", nil, ""); err != nil {
			return fmt.Errorf("waiting for operation: %w", err)
		}
	}
	if failure, ok := op["error"].(map[string]any); ok {
		return fmt.Errorf("operation %v failed: %v", op["name"], failure["errors"])
	}
	return nil
}

// call sends one request and decodes the JSON answer; an HTTP error becomes
// a *googleapi.Error.
func (r restLabels) call(ctx context.Context, method, url string, body any, ifMatch string) (map[string]any, error) {
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, payload)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "tagctl")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if err = googleapi.CheckResponse(resp); err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err = json.NewDecoder(resp.Body).Decode(&out); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("decoding %s %s: %w", method, url, err)
	}
	return out, nil
}

// labelsAt reads the string map at a dotted path such as settings.userLabels.
func labelsAt(resource map[string]any, path string) map[string]string {
	var node any = resource
	for _, key := range strings.Split(path, ".") {
		m, ok := node.(map[string]any)
		if !ok {
			return map[string]string{}
		}
		node = m[key]
	}
	labels := map[string]string{}
	if m, ok := node.(map[string]any); ok {
		for k, v := range m {
			if s, isString := v.(string); isString {
				labels[k] = s
			}
		}
	}
	return labels
}

// setLabelsAt replaces the map at a dotted path, creating the maps on the way.
func setLabelsAt(resource map[string]any, path string, labels map[string]string) {
	keys := strings.Split(path, ".")
	node := resource
	for _, key := range keys[:len(keys)-1] {
		next, ok := node[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			node[key] = next
		}
		node = next
	}
	node[keys[len(keys)-1]] = labels
}

// nest wraps a value under a dotted path: nest("a.b", v) is {"a": {"b": v}}.
func nest(path string, value any) map[string]any {
	keys := strings.Split(path, ".")
	out := map[string]any{keys[len(keys)-1]: value}
	for i := len(keys) - 2; i >= 0; i-- {
		out = map[string]any{keys[i]: out}
	}
	return out
}
