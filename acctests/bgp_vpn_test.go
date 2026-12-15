package acctests

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/stretchr/testify/assert"

	"github.com/trustgrid/terraform-provider-tg/provider"
	"github.com/trustgrid/terraform-provider-tg/tg"
)

// Check the provider side of cluster VPN writes. Member delivery requires Portal.
func TestAccBGP_ClusterVPN(t *testing.T) {
	const root = "/v2/cluster/gateway.example.com/vpn"
	const network = root + "/transit"
	const iface = network + "/interface"
	const imports = network + "/dynamic/import-route"
	const exports = network + "/dynamic/export-route"
	const uid = "8b4f2c9e-4d2a-4b8f-9a7c-1e2d3c4b5a6f"
	var mu sync.Mutex
	records := map[string]map[string]any{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		path := r.URL.Path
		key := strings.TrimSuffix(strings.TrimSuffix(path, "/"+uid), "/tgwc1")
		if path == root {
			key = network
		}
		switch key {
		case network, iface, imports, exports:
		default:
			assert.Fail(t, "unexpected VPN path", path)
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case "GET":
			if key == network {
				assert.NoError(t, json.NewEncoder(w).Encode(records[key]))
			} else {
				assert.NoError(t, json.NewEncoder(w).Encode([]any{records[key]}))
			}
		case "POST", "PUT":
			var body map[string]any
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			switch key {
			case network:
				assert.ElementsMatch(t, []string{"networkName", "route"}, slices.Collect(maps.Keys(body)))
				assert.Equal(t, "transit", body["networkName"])
			case iface:
				assert.Equal(t, "tgwc1", body["interfaceName"])
				assert.Len(t, body["insideNats"], 1)
				assert.Len(t, body["outsideNats"], 1)
			default:
				assert.NotContains(t, body, "path")
				body["uid"] = uid
			}
			records[key] = body
		case "DELETE":
			assert.Contains(t, records, key)
			delete(records, key)
		default:
			assert.Fail(t, "unexpected VPN method", r.Method)
		}
	}))
	defer server.Close()
	old := http.DefaultClient
	http.DefaultClient = server.Client()
	t.Cleanup(func() { http.DefaultClient = old })
	p := provider.New("test")()
	p.ConfigureContextFunc = func(context.Context, *schema.ResourceData) (any, diag.Diagnostics) {
		return &tg.Client{APIHost: strings.TrimPrefix(server.URL, "https://")}, nil
	}
	const initial = `
resource "tg_vpn_attachment" "vpn" {
 cluster_fqdn = "gateway.example.com"
 network = "transit"
 validation_cidr = "10.0.0.0/16"
}
resource "tg_vpn_interface" "gre" {
 cluster_fqdn = tg_vpn_attachment.vpn.cluster_fqdn
 network = tg_vpn_attachment.vpn.network
 interface_name = "tgwc1"
 inside_nat {
   network_cidr = "10.0.1.0/24"
   local_cidr = "172.16.1.0/24"
 }
 outside_nat {
   network_cidr = "10.0.2.0/24"
   local_cidr = "172.16.2.0/24"
   proxy_arp = false
 }
}
resource "tg_vpn_dynamic_import_route" "in" {
 cluster_fqdn = tg_vpn_attachment.vpn.cluster_fqdn
 network_name = tg_vpn_attachment.vpn.network
 node = "edge"
 network_cidr = "10.0.3.0/24"
 metric = 10
}
resource "tg_vpn_dynamic_export_route" "out" {
 cluster_fqdn = tg_vpn_attachment.vpn.cluster_fqdn
 network_name = tg_vpn_attachment.vpn.network
 node = "edge"
 network_cidr = "10.0.4.0/24"
 metric = 10
}
`
	updated := strings.NewReplacer("metric = 10", "metric = 11", "10.0.0.0/16", "10.0.0.0/17", "172.16.2.0", "172.16.5.0").Replace(initial)
	resource.Test(t, resource.TestCase{Providers: map[string]*schema.Provider{"tg": p}, Steps: []resource.TestStep{
		{Config: initial}, {Config: updated},
		{Config: updated, PlanOnly: true, ExpectNonEmptyPlan: false},
	}})
	mu.Lock()
	defer mu.Unlock()
	assert.Empty(t, records)
}
