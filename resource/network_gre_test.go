package resource

import (
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/trustgrid/terraform-provider-tg/hcl"
	"github.com/trustgrid/terraform-provider-tg/tg"
)

func TestNetworkGRE(t *testing.T) {
	gre := hcl.NetworkTunnel{Type: "gre", Name: "gre-tgw", Enabled: true, IP: "169.254.100.1/29", Destination: "172.31.255.10", MTU: 1476}
	require.NoError(t, validateGRE([]hcl.NetworkTunnel{gre}, ""))
	require.Error(t, validateGRE([]hcl.NetworkTunnel{gre}, "different"))
	require.Error(t, validateGRE([]hcl.NetworkTunnel{gre, gre}, gre.Name))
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
		require.Error(t, validateGRE([]hcl.NetworkTunnel{bad}, ""))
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
