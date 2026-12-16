package acctests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/trustgrid/terraform-provider-tg/provider"
	"github.com/trustgrid/terraform-provider-tg/tg"
)

// Exercise real Terraform plans against a local, stateful Portal fixture.
func TestAccBGP_Lifecycle(t *testing.T) {
	const node = "d70e7d73-2a1c-4388-bbb1-08ca2fd39f48"
	const group = "8b4f2c9e-4d2a-4b8f-9a7c-1e2d3c4b5a6f"
	const policy = "105bee71-5312-4c39-a1de-1dcf348e3f42"
	const peer = "1a2b3c4d-5e6f-7a8b-9c0d-1e2f3a4b5c6d"
	const base = "/v2/node/" + node + "/config/network/bgp"
	const parent = base + "/peer-group/" + group
	const match = parent + "/export-policy/" + policy + "/match"
	const prefixes = match + "/match-prefixes"
	var mu sync.Mutex
	router := map[string]any{}
	var g, export map[string]any
	var rows []map[string]any
	var moved, cleared, removed bool
	var staleRouter bool
	var groupReads int
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var body map[string]any
		if r.Method == "POST" || r.Method == "PUT" {
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /node/" + node:
			// Simulate a stale node snapshot after a PUT or after discovering a new group ID.
			if g != nil {
				groupReads++
			}
			if staleRouter || groupReads == 2 {
				staleRouter = false
				assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"config": map[string]any{}}))
				return
			}
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"config": map[string]any{"_bgp": router}}))
			return
		case "PUT " + base:
			staleRouter = body["enabled"] == true
			assert.NotContains(t, body, "groups")
			if body["client"] == true {
				assert.NotContains(t, body, "med")
			}
			assert.NotContains(t, body, "localPreference")
			for k, v := range body {
				router[k] = v
			}
		case "POST " + base + "/peer-groups":
			assert.Nil(t, g, "readback retries must not recreate the group")
			g = body
			g["_id"] = group
			router["groups"] = []any{g}
		case "POST " + parent + "/peers":
			body["_id"] = peer
			g["peers"] = []any{body}
		case "POST " + parent + "/export-policies":
			export = body
			export["_id"] = policy
			export["action"].(map[string]any)["prefixes"] = []any{map[string]any{"prefix": "192.0.2.0/24"}}
			g["exports"] = []any{export}
		case "PUT " + parent + "/export-policies/" + policy:
			assert.Len(t, body["match"], 1)
			assert.Len(t, body["action"], 1)
			export["name"] = body["name"]
			export["action"].(map[string]any)["action"] = body["action"].(map[string]any)["action"]
		case "PUT " + match + "/network":
			export["match"].(map[string]any)["network"] = body["network"]
		case "DELETE " + match + "/network":
			delete(export["match"].(map[string]any), "network")
			cleared = true
		case "POST " + prefixes:
			assert.NotContains(t, body, "_id")
			body["_id"] = fmt.Sprint(len(rows) + 1)
			rows = append(rows, body)
		case "PUT " + prefixes + "/2/position":
			assert.Equal(t, float64(1), body["position"])
			rows[0], rows[1] = rows[1], rows[0]
			moved = true
		case "PUT " + prefixes + "/1":
			assert.Contains(t, body, "advertised")
			assert.Nil(t, body["advertised"])
			assert.Contains(t, body, "mode")
			assert.Nil(t, body["mode"])
			body["_id"] = "1"
			rows[1] = body
		case "DELETE " + prefixes + "/1":
			rows = rows[:1]
			removed = true
		case "DELETE " + parent + "/export-policy/" + policy:
			assert.Len(t, export["action"].(map[string]any)["prefixes"], 1)
			delete(g, "exports")
		case "DELETE " + parent + "/peer/" + peer:
			delete(g, "peers")
		case "DELETE " + parent:
			delete(router, "groups")
		default:
			assert.Fail(t, "unexpected request", "%s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if export != nil {
			export["match"].(map[string]any)["prefixes"] = rows
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	old := http.DefaultClient
	http.DefaultClient = server.Client()
	t.Cleanup(func() { http.DefaultClient = old })
	p := provider.New("test")()
	p.ConfigureContextFunc = func(context.Context, *schema.ResourceData) (any, diag.Diagnostics) {
		return &tg.Client{APIHost: strings.TrimPrefix(server.URL, "https://")}, nil
	}
	var config string
	for _, name := range []string{"router", "peer_group", "peer", "export_policy"} {
		data, err := os.ReadFile("../examples/resources/tg_bgp_" + name + "/resource.tf")
		require.NoError(t, err)
		config += string(data) + "\n"
	}
	initial := strings.Replace(config, "med       = 100", "med       = 0", 1)
	require.NotEqual(t, config, initial)
	updated := strings.Split(config, "  match_prefix {")[0] + `
 match_prefix {
   prefix = "10.0.0.0/16"
   mode = "matched"
 }
 match_prefix {
   prefix = "10.0.1.0/24"
   exact = false
 }
}
`
	updated = strings.Replace(updated, "vpn-exports", "renamed", 1)
	reduced := strings.Replace(updated, "  network_id = 1955", "", 1)
	reduced = reduced[:strings.LastIndex(reduced, " match_prefix {")] + "}\n"
	reduced = strings.Replace(reduced, "med       = 100", "med       = 4294967295", 1)
	unmanaged := strings.Replace(reduced, "med       = 4294967295", "", 1)
	unmanaged = strings.Replace(unmanaged, "client    = false", "client    = true", 1)
	const routerAddr = "tg_bgp_router.example"
	const policyAddr = "tg_bgp_export_policy.example"
	resource.Test(t, resource.TestCase{Providers: map[string]*schema.Provider{"tg": p}, Steps: []resource.TestStep{
		{Config: initial, Check: resource.TestCheckResourceAttr(routerAddr, "med", "0")},
		{ResourceName: policyAddr, ImportState: true, ImportStateId: node + "/" + group + "/" + policy, ImportStateVerify: true},
		{Config: updated, Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(routerAddr, "med", "100"), resource.TestCheckResourceAttr(policyAddr, "match_prefix.1.exact", "false"))},
		{Config: reduced, Check: resource.TestCheckResourceAttr(routerAddr, "med", "4294967295")},
		{Config: unmanaged, Check: resource.TestCheckResourceAttr(routerAddr, "med", "4294967295")},
		{Config: unmanaged, PlanOnly: true, ExpectNonEmptyPlan: false},
	}})
	mu.Lock()
	defer mu.Unlock()
	assert.True(t, moved && cleared && removed)
	assert.Equal(t, false, router["enabled"])
	assert.NotContains(t, router, "groups")
}
