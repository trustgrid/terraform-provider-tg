package resource

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	ctyjson "github.com/hashicorp/go-cty/cty/json"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/stretchr/testify/require"
	"github.com/trustgrid/terraform-provider-tg/tg"
)

// fakeRequest is one request the provider sent to the fake API.
type fakeRequest struct {
	Method string
	Path   string
	// Body is the decoded JSON object, nil when the request had none.
	Body map[string]any
}

// fakeAPI is a stand-in for the Trustgrid API: it records every request and
// answers from the handler the test supplies.
type fakeAPI struct {
	mu       sync.Mutex
	requests []fakeRequest
}

// all returns the recorded requests with the given method, in order.
func (f *fakeAPI) all(method string) []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]fakeRequest, 0)
	for _, r := range f.requests {
		if r.Method == method {
			out = append(out, r)
		}
	}
	return out
}

// only returns the single recorded request with the given method.
func (f *fakeAPI) only(t *testing.T, method string) fakeRequest {
	t.Helper()
	reqs := f.all(method)
	require.Len(t, reqs, 1, "expected exactly one %s", method)
	return reqs[0]
}

// newFakeAPI serves handler over TLS and returns a client that talks to it.
// The handler returns the status and the JSON reply for each request.
func newFakeAPI(t *testing.T, handler func(r fakeRequest) (int, any)) (*tg.Client, *fakeAPI) {
	t.Helper()

	api := &fakeAPI{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		req := fakeRequest{Method: r.Method, Path: r.URL.Path}
		// A body that is not a JSON object (the client sends "null" with a
		// DELETE) leaves Body nil.
		_ = json.Unmarshal(raw, &req.Body)

		api.mu.Lock()
		api.requests = append(api.requests, req)
		api.mu.Unlock()

		status, reply := handler(req)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(reply)
	}))
	t.Cleanup(srv.Close)

	// tg.Client always goes through http.DefaultClient over https. The swap is
	// process-wide, so a test that uses this helper must not call t.Parallel:
	// two fake servers would answer each other's requests.
	prev := http.DefaultClient.Transport
	http.DefaultClient.Transport = srv.Client().Transport
	t.Cleanup(func() { http.DefaultClient.Transport = prev })

	return &tg.Client{
		APIHost: strings.TrimPrefix(srv.URL, "https://"),
		Domain:  "test.example",
	}, api
}

// resourceDataFor builds the ResourceData terraform hands to Create (state
// nil) or Update (state set): the planned values, with the raw configuration
// attached so GetRawConfig answers as it does in a real apply.
func resourceDataFor(t *testing.T, res *schema.Resource, id string, state map[string]string, config map[string]any) *schema.ResourceData {
	t.Helper()

	var is *terraform.InstanceState
	if state != nil {
		is = &terraform.InstanceState{ID: id, Attributes: state}
	}

	diff, err := res.Diff(context.Background(), is, terraform.NewResourceConfigRaw(config), nil)
	require.NoError(t, err)
	if diff == nil {
		diff = &terraform.InstanceDiff{Attributes: map[string]*terraform.ResourceAttrDiff{}}
	}
	diff.RawConfig = rawConfigFor(t, res, config)

	d, err := schema.InternalMap(res.Schema).Data(is, diff)
	require.NoError(t, err)
	return d
}

// rawConfigFor turns a config map into the cty object terraform would send:
// every attribute the map leaves out is null.
func rawConfigFor(t *testing.T, res *schema.Resource, config map[string]any) cty.Value {
	t.Helper()

	ty := res.CoreConfigSchema().ImpliedType()
	full := make(map[string]any, len(config))
	for name := range ty.AttributeTypes() {
		full[name] = nil
	}
	for k, v := range config {
		full[k] = v
	}

	raw, err := json.Marshal(full)
	require.NoError(t, err)
	val, err := ctyjson.Unmarshal(raw, ty)
	require.NoError(t, err)
	return val
}
