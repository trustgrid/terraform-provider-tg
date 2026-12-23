package acctests

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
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

// Check the provider side of cluster VPN writes. Member delivery requires Portal.
func TestAccBGP_ClusterVPN(t *testing.T) {
	const root = "/v2/cluster/gateway.example.com/vpn"
	const network = root + "/transit"
	const iface = network + "/interface"
	const imports = network + "/dynamic/import-route"
	const exports = network + "/dynamic/export-route"
	const uid = "8b4f2c9e-4d2a-4b8f-9a7c-1e2d3c4b5a6f"
	const a = "00000000-0000-4000-8000-000000000002"
	const b = "00000000-0000-4000-8000-000000000003"
	const baseline = `{"forwarding":true,"interfaces":[{"nic":"ens5","routes":[{"route":"172.31.255.0/24","next":"10.20.1.1"}]}],"tunnels":[{"type":"vnet","name":"other","networkId":123,"enabled":true,"mtu":1430}]}`
	networks := map[string]map[string]any{}
	for _, id := range []string{a, b} {
		var cfg map[string]any
		require.NoError(t, json.Unmarshal([]byte(baseline), &cfg))
		networks[id] = cfg
	}
	var mu sync.Mutex
	records := map[string]map[string]any{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		path := r.URL.Path
		if strings.HasPrefix(path, "/node/") {
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/node/"), "/config/network")
			if _, ok := networks[id]; !ok {
				http.NotFound(w, r)
				return
			}
			if r.Method == "GET" && path == "/node/"+id {
				assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"config": map[string]any{"network": networks[id]}}))
				return
			}
			assert.Equal(t, "PUT", r.Method)
			assert.Equal(t, "/node/"+id+"/config/network", path)
			var cfg map[string]any
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&cfg))
			tunnels, ok := cfg["tunnels"].([]any)
			if !ok || !assert.Len(t, tunnels, 2) {
				http.Error(w, "missing tunnel", 400)
				return
			}
			dest, ip := "172.31.255.10", "169.254.100.1/29"
			if id == b {
				dest, ip = "172.31.255.11", "169.254.100.9/29"
			}
			gre := tunnels[1].(map[string]any)
			assert.Contains(t, []float64{1476, 1472}, gre["mtu"])
			if gre["mtu"] == float64(1472) {
				assert.Equal(t, "preserve", gre["metadata"])
			}
			delete(gre, "metadata")
			assert.Equal(t, map[string]any{"name": "gre-tgw", "type": "gre", "destination": dest, "ip": ip, "enabled": true, "mtu": gre["mtu"]}, gre)
			gre["metadata"] = "preserve"
			cfg["tunnels"] = tunnels[:1]
			remaining, err := json.Marshal(cfg)
			assert.NoError(t, err)
			assert.JSONEq(t, baseline, string(remaining))
			cfg["tunnels"] = tunnels
			networks[id] = cfg
			return
		}
		key := strings.TrimSuffix(strings.TrimSuffix(path, "/"+uid), "/gre-tgw")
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
				for _, cfg := range networks {
					assert.Len(t, cfg["tunnels"], 2)
				}
				assert.Equal(t, "gre-tgw", body["interfaceName"])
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
	initial := fmt.Sprintf(`
locals {
 members = {
   a = { node = %q, destination = "172.31.255.10", ip = "169.254.100.1/29" }
   b = { node = %q, destination = "172.31.255.11", ip = "169.254.100.9/29" }
 }
}
resource "tg_network_config" "member" {
 count = 2
 node_id = values(local.members)[count.index].node
 managed_gre = "gre-tgw"
 tunnel {
   name = "gre-tgw"
   type = "gre"
   destination = values(local.members)[count.index].destination
   ip = values(local.members)[count.index].ip
   enabled = true
   mtu = 1476
 }
}

resource "tg_vpn_attachment" "vpn" {
 cluster_fqdn = "gateway.example.com"
 network = "transit"
 validation_cidr = "10.0.0.0/16"
}
resource "tg_vpn_interface" "gre" {
 cluster_fqdn = tg_vpn_attachment.vpn.cluster_fqdn
 network = tg_vpn_attachment.vpn.network
 interface_name = "gre-tgw"
 depends_on = [tg_network_config.member]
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
`, a, b)
	updated := strings.NewReplacer("mtu = 1476", "mtu = 1472", "metric = 10", "metric = 11", "10.0.0.0/16", "10.0.0.0/17", "172.16.2.0", "172.16.5.0").Replace(initial)
	resource.Test(t, resource.TestCase{Providers: map[string]*schema.Provider{"tg": p}, Steps: []resource.TestStep{
		{Config: initial},
		{ResourceName: `tg_network_config.member[0]`, ImportState: true, ImportStateId: "node/" + a + "/gre/gre-tgw", ImportStateVerify: true},
		{ResourceName: "tg_vpn_attachment.vpn", ImportState: true, ImportStateId: "cluster/gateway.example.com/transit", ImportStateVerify: true},
		{ResourceName: "tg_vpn_interface.gre", ImportState: true, ImportStateId: "cluster/gateway.example.com/transit/gre-tgw", ImportStateVerify: true},
		{Config: strings.Replace(initial, ` managed_gre = "gre-tgw"`, "", 1), PlanOnly: true, ExpectError: regexp.MustCompile("cannot remove managed_gre")},
		{Config: updated},
		{Config: updated, PlanOnly: true, ExpectNonEmptyPlan: false},
	}})
	mu.Lock()
	defer mu.Unlock()
	assert.Empty(t, records)
}

func TestAccBGP_InvalidGRE(t *testing.T) {
	const tunnel = `
 tunnel {
   name = "gre-tgw"
   type = "gre"
   destination = "172.31.255.10"
   ip = "169.254.100.1/29"
   enabled = true
   mtu = 1476
 }
`
	const node = `node_id = "00000000-0000-4000-8000-000000000002"`
	for _, tc := range []struct{ name, owner, tunnels, message string }{
		{"cluster", `cluster_fqdn = "gateway.example.com"`, tunnel, "GRE tunnels must be configured on member nodes"},
		{"duplicate", node, tunnel + tunnel, "tunnel names must be unique"},
		{"overlap", node, strings.Replace(tunnel, "172.31.255.10", "169.254.100.6", 1), "destination must be outside"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := provider.New("test")()
			p.ConfigureContextFunc = func(context.Context, *schema.ResourceData) (any, diag.Diagnostics) {
				return &tg.Client{APIHost: "localhost:1"}, nil
			}
			resource.Test(t, resource.TestCase{Providers: map[string]*schema.Provider{"tg": p}, Steps: []resource.TestStep{{
				Config:   fmt.Sprintf("resource \"tg_network_config\" \"invalid\" {\n%s\n%s\n}", tc.owner, tc.tunnels),
				PlanOnly: true, ExpectError: regexp.MustCompile(tc.message),
			}}})
		})
	}
}
