package resource

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/trustgrid/terraform-provider-tg/hcl"
	"github.com/trustgrid/terraform-provider-tg/tg"
)

func TestNetworkGRE(t *testing.T) {
	gre := hcl.NetworkTunnel{Type: "gre", Name: "gre-tgw", Enabled: true, IP: "169.254.100.1/29", Destination: "172.31.255.10", MTU: 1476}
	require.NoError(t, validateNetworkTunnels([]hcl.NetworkTunnel{gre}, "", false))
	require.Error(t, validateNetworkTunnels([]hcl.NetworkTunnel{gre}, "different", false))
	require.Error(t, validateNetworkTunnels([]hcl.NetworkTunnel{gre, gre}, gre.Name, false))
	for _, change := range []func(*hcl.NetworkTunnel){
		func(g *hcl.NetworkTunnel) { g.IP = "169.254.100.1" },
		func(g *hcl.NetworkTunnel) { g.Destination = "" },
		func(g *hcl.NetworkTunnel) { g.MTU = 999 },
		func(g *hcl.NetworkTunnel) { g.Name = "a/b" },
		func(g *hcl.NetworkTunnel) { g.PFS = 2 },
		func(g *hcl.NetworkTunnel) { g.NetworkID = 1 },
	} {
		bad := gre
		change(&bad)
		require.Error(t, validateNetworkTunnels([]hcl.NetworkTunnel{bad}, "", false))
	}
	config := hcl.NetworkConfig{Tunnels: []hcl.NetworkTunnel{gre}}
	payload, err := json.Marshal(config.ToTG())
	require.NoError(t, err)
	assert.JSONEq(t, `{"tunnels":[{"name":"gre-tgw","type":"gre","ip":"169.254.100.1/29","destination":"172.31.255.10","enabled":true,"mtu":1476}]}`, string(payload))
	var remote tg.NetworkConfig
	require.NoError(t, json.Unmarshal(payload, &remote))
	var state hcl.NetworkConfig
	state.UpdateFromTG(remote)
	assert.Equal(t, config.Tunnels, state.Tunnels)
}

func TestNetworkGREPlanDestination(t *testing.T) {
	// Terraform SDK v2's hcl2shim.UnknownVariableValue for a computed address.
	const unknown = "74D93920-ED26-11E3-AC10-0800200C9A66"
	for _, dest := range []string{unknown, "172.31.255.10", "169.254.100.2"} {
		config := terraform.NewResourceConfigRaw(map[string]any{
			"node_id": testAgentUID, "managed_gre": "gre-tgw",
			"tunnel": []any{map[string]any{
				"name": "gre-tgw", "enabled": true, "type": "gre", "ip": "169.254.100.1/29", "destination": dest, "mtu": 1476,
			}},
		})
		_, err := NetworkConfig().Diff(t.Context(), nil, config, nil)
		if dest == "169.254.100.2" {
			require.ErrorContains(t, err, "outside")
		} else {
			require.NoError(t, err, "destination %s", dest)
		}
	}
}

func TestNetworkConfigRedactsTunnelSecrets(t *testing.T) {
	const secret = "test-secret-never-log"
	for _, parent := range []string{"node/" + testAgentUID, "cluster/" + testClusterFQDN} {
		t.Run(parent, func(t *testing.T) {
			client, api := newFakeAPI(t, func(_ fakeRequest) (int, any) {
				return http.StatusBadRequest, map[string]string{"error": secret}
			})
			res := NetworkConfig()
			d := schema.TestResourceDataRaw(t, res.Schema, nil)
			d.SetId(parent)
			_, err := res.Importer.StateContext(t.Context(), d, nil)
			require.NoError(t, err)
			read := res.ReadContext(t.Context(), d, client)
			require.True(t, read.HasError())
			assert.NotContains(t, fmt.Sprint(read), secret)
			require.NoError(t, d.Set("tunnel", []any{map[string]any{
				"name": "private", "type": "ipsec", "mtu": 1400, "psk": secret,
			}}))
			write := res.UpdateContext(t.Context(), d, client)
			require.True(t, write.HasError())
			assert.NotContains(t, fmt.Sprint(write), secret)
			assert.Contains(t, fmt.Sprint(api.only(t, http.MethodPut).Body), secret)
		})
	}
}

func TestNetworkImports(t *testing.T) {
	const node = "00000000-0000-4000-8000-000000000002"
	for _, tc := range []struct {
		resource                *schema.Resource
		input, field, value, id string
	}{
		{NetworkConfig(), "node/" + node, "node_id", node, node},
		{NetworkConfig(), "cluster/gateway.example.com", "cluster_fqdn", "gateway.example.com", "gateway.example.com"},
		{VPNInterface(), "node/" + node + "/vpn/gre-tgw", "node_id", node, "gre-tgw"},
		{VPNInterface(), "cluster/gateway.example.com/vpn/gre-tgw", "cluster_fqdn", "gateway.example.com", "gre-tgw"},
		{VPNAttachment(), "node/" + node + "/vpn", "network", "vpn", "vpn"},
	} {
		d := schema.TestResourceDataRaw(t, tc.resource.Schema, nil)
		d.SetId(tc.input)
		_, err := tc.resource.Importer.StateContext(t.Context(), d, nil)
		require.NoError(t, err)
		assert.Equal(t, tc.value, d.Get(tc.field))
		assert.Equal(t, tc.id, d.Id())
	}
	for _, id := range []string{"", "node/bad", "cluster/example.com/gre/name", "node/" + node + "/gre/.."} {
		d := schema.TestResourceDataRaw(t, NetworkConfig().Schema, nil)
		d.SetId(id)
		_, err := importNetworkConfig(t.Context(), d, nil)
		require.Error(t, err)
	}
}

// All of these resources replace the same network document. Check that a
// concurrent edit cannot lose a sibling's changes between GET and PUT.
func TestParallelNetworkEdits(t *testing.T) {
	const node = "00000000-0000-4000-8000-000000000002"
	client := &tg.Client{}
	network := tg.NetworkConfig{Interfaces: []tg.NetworkInterface{{NIC: "ens5"}}}
	var mu sync.Mutex
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if client.Lock.TryLock() {
			client.Lock.Unlock()
			t.Error("network edit did not hold the shared lock")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /node/" + node:
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"config": map[string]any{"network": network}}))
		case "PUT /node/" + node + "/config/network":
			var updated tg.NetworkConfig
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&updated))
			network = updated
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client.APIHost = strings.TrimPrefix(server.URL, "https://")
	previous := http.DefaultClient
	http.DefaultClient = server.Client()
	defer func() { http.DefaultClient = previous }()

	edits := []struct {
		resource *schema.Resource
		args     map[string]any
	}{
		{NetworkConfig(), map[string]any{"managed_gre": "gre-tgw", "tunnel": []any{map[string]any{
			"name": "gre-tgw", "enabled": true, "type": "gre", "ip": "169.254.100.1/29", "destination": "172.31.255.10", "mtu": 1476,
		}}}},
		{NodeInterfaceRoute(), map[string]any{"nic": "ens5", "route": "172.31.255.0/24", "next_hop": "10.20.1.1"}},
		{NodeInterfaceVLAN(), map[string]any{"nic": "ens5", "vlan_id": 10, "ip": "192.0.2.1/24"}},
	}
	var wg sync.WaitGroup
	for _, edit := range edits {
		edit.args["node_id"] = node
		d := schema.TestResourceDataRaw(t, edit.resource.Schema, edit.args)
		wg.Go(func() { assert.Empty(t, edit.resource.CreateContext(t.Context(), d, client)) })
	}
	wg.Wait()
	// Reconfiguring the interface itself must retain its separately managed children.
	iface := NodeInterface()
	d := schema.TestResourceDataRaw(t, iface.Schema, map[string]any{"node_id": node, "nic": "ens5", "mtu": 1500})
	require.Empty(t, iface.UpdateContext(t.Context(), d, client))
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, network.Interfaces, 1)
	assert.Equal(t, 1500, network.Interfaces[0].MTU)
	assert.Len(t, network.Interfaces[0].Routes, 1)
	assert.Len(t, network.Interfaces[0].SubInterfaces, 1)
	assert.Len(t, network.Tunnels, 1)
}
