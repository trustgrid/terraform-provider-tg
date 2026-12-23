package resource

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/trustgrid/terraform-provider-tg/hcl"
	"github.com/trustgrid/terraform-provider-tg/tg"
)

// outsideNATBody decodes an HCL tg_vpn_interface config the way Create does
// and returns the JSON the provider would POST for its outside NATs.
func outsideNATBody(t *testing.T, outside map[string]any) []map[string]any {
	t.Helper()
	raw := map[string]any{
		"node_id":        "node-uid",
		"network":        "vnet",
		"interface_name": "ens192",
		"inside_nat": []any{map[string]any{
			"network_cidr": "10.0.0.0/24",
			"local_cidr":   "192.168.1.0/24",
		}},
		"outside_nat": []any{outside},
	}
	d := schema.TestResourceDataRaw(t, VPNInterface().Schema, raw)
	tf, err := hcl.DecodeResourceData[HCLVPNInterface](d)
	require.NoError(t, err)

	body, err := json.Marshal(tf.toTGVPNInterface())
	require.NoError(t, err)

	var decoded struct {
		InsideNATs  []map[string]any `json:"insideNats"`
		OutsideNATs []map[string]any `json:"outsideNats"`
	}
	require.NoError(t, json.Unmarshal(body, &decoded))
	require.Len(t, decoded.InsideNATs, 1)
	_, insideHasProxyARP := decoded.InsideNATs[0]["proxyArp"]
	assert.False(t, insideHasProxyARP, "inside NATs must not carry proxyArp")
	return decoded.OutsideNATs
}

func TestVPNInterfaceOutsideNATProxyARP(t *testing.T) {
	base := map[string]any{"network_cidr": "10.1.0.0/24", "local_cidr": "10.1.0.0/24"}

	t.Run("explicit false is sent", func(t *testing.T) {
		nat := map[string]any{"proxy_arp": false}
		for k, v := range base {
			nat[k] = v
		}
		got := outsideNATBody(t, nat)
		require.Len(t, got, 1)
		v, ok := got[0]["proxyArp"]
		require.True(t, ok, "proxyArp=false must be in the request body")
		assert.Equal(t, false, v)
	})

	t.Run("unset defaults to true", func(t *testing.T) {
		got := outsideNATBody(t, base)
		require.Len(t, got, 1)
		assert.Equal(t, true, got[0]["proxyArp"])
	})
}

func TestVPNInterfaceReadProxyARP(t *testing.T) {
	f := false
	tr := true
	cases := []struct {
		name string
		api  *bool
		want bool
	}{
		{"missing reads as the node default", nil, true},
		{"false", &f, false},
		{"true", &tr, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var h HCLVPNInterface
			h.updateFromTGVPNInterface(tg.VPNInterface{OutsideNATs: []tg.VPNInterfaceNAT{{
				NetworkCIDR: "10.1.0.0/24", LocalCIDR: "10.1.0.0/24", ProxyARP: c.api,
			}}})
			require.Len(t, h.OutsideNATs, 1)
			assert.Equal(t, c.want, h.OutsideNATs[0].ProxyARP)
		})
	}
}

func TestVPNInterfaceClusterGRE(t *testing.T) {
	raw := map[string]any{
		"cluster_fqdn":   "gateway.example.com",
		"network":        "transit",
		"interface_name": "tgwc1",
		"inside_nat":     []any{map[string]any{"local_cidr": "10.0.0.0/24", "network_cidr": "172.16.0.0/24"}},
		"outside_nat":    []any{map[string]any{"local_cidr": "10.1.0.0/24", "network_cidr": "172.17.0.0/24", "proxy_arp": false}},
	}
	d := schema.TestResourceDataRaw(t, VPNInterface().Schema, raw)
	config, err := hcl.DecodeResourceData[HCLVPNInterface](d)
	require.NoError(t, err)
	assert.Equal(t, "/v2/cluster/gateway.example.com/vpn/transit/interface", config.url())
	assert.Equal(t, "/v2/cluster/gateway.example.com/vpn/transit/interface/tgwc1", config.resourceURL())

	body, err := json.Marshal(config.toTGVPNInterface())
	require.NoError(t, err)
	assert.JSONEq(t, `{
"interfaceName":"tgwc1","inDefaultRoute":false,"outDefaultRoute":false,
"insideNats":[{"localCidr":"10.0.0.0/24","networkCidr":"172.16.0.0/24"}],
"outsideNats":[{"localCidr":"10.1.0.0/24","networkCidr":"172.17.0.0/24","proxyArp":false}]
}`, string(body))
}

const testIfaceURL = "/v2/node/" + testAgentUID + "/vpn/agents/interface"

// agentInterfaceConfig is an agent's trustgrid0 interface with one inside NAT,
// plus whatever the test adds.
func agentInterfaceConfig(extra map[string]any) map[string]any {
	config := map[string]any{
		"node_id":        testAgentUID,
		"network":        "agents",
		"interface_name": "trustgrid0",
		"inside_nat": []any{map[string]any{
			"network_cidr": "10.20.1.0/24",
			"local_cidr":   "192.168.1.0/24",
			"description":  nil,
		}},
		"outside_nat": []any{},
	}
	for k, v := range extra {
		config[k] = v
	}
	return config
}

func agentInterfaceState(forwarding string) map[string]string {
	return map[string]string{
		"id":                        "trustgrid0",
		"node_id":                   testAgentUID,
		"network":                   "agents",
		"interface_name":            "trustgrid0",
		"forwarding":                forwarding,
		"inside_nat.#":              "1",
		"inside_nat.0.network_cidr": "10.20.1.0/24",
		"inside_nat.0.local_cidr":   "192.168.1.0/24",
	}
}

func TestVPNInterfaceSchemaIsValid(t *testing.T) {
	require.NoError(t, VPNInterface().InternalValidate(nil, true))
}

// forwarding goes in the interface body, where the portal's agent Address
// Translation page writes it, and only when the config sets it: an explicit
// false is sent, an unset attribute is not.
func TestVPNInterfaceCreateForwarding(t *testing.T) {
	tests := []struct {
		name  string
		extra map[string]any
		sent  any // nil: the key must be absent
		state bool
	}{
		{name: "unset sends nothing and reads server default", extra: nil, sent: nil, state: true},
		{name: "true is sent", extra: map[string]any{"forwarding": true}, sent: true, state: true},
		{name: "false is sent when set", extra: map[string]any{"forwarding": false}, sent: false, state: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reads atomic.Int32
			tgc, api := newFakeAPI(t, func(r fakeRequest) (int, any) {
				if r.Method == http.MethodGet {
					if reads.Add(1) == 1 {
						return http.StatusOK, []any{}
					}
					return http.StatusOK, []any{map[string]any{
						"interfaceName": "trustgrid0",
						"forwarding":    tt.state,
						"insideNats": []any{map[string]any{
							"networkCidr": "10.20.1.0/24", "localCidr": "192.168.1.0/24", "description": "from API",
						}},
					}}
				}
				return http.StatusOK, map[string]any{}
			})

			res := VPNInterface()
			d := resourceDataFor(t, res, "", nil, agentInterfaceConfig(tt.extra))

			diags := res.CreateContext(context.Background(), d, tgc)
			require.False(t, diags.HasError(), "%v", diags)

			post := api.only(t, http.MethodPost)
			gets := api.all(http.MethodGet)
			require.Len(t, gets, 2)
			assert.Equal(t, testIfaceURL, gets[1].Path)
			assert.Equal(t, "trustgrid0", d.Id())
			assert.Equal(t, "from API", d.Get("inside_nat.0.description"))
			assert.Equal(t, testIfaceURL, post.Path)
			assert.Equal(t, "trustgrid0", post.Body["interfaceName"])
			require.Len(t, post.Body["insideNats"], 1)

			got, present := post.Body["forwarding"]
			if tt.sent == nil {
				assert.False(t, present, "forwarding must not be in the body when the config leaves it unset")
			} else {
				require.True(t, present, "forwarding missing from the request body")
				assert.Equal(t, tt.sent, got)
			}
			assert.Equal(t, tt.state, d.Get("forwarding"))
		})
	}
}

func TestVPNInterfaceReadMissing(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client, api := newFakeAPI(t, func(_ fakeRequest) (int, any) { return status, []any{} })
			res := VPNInterface()
			d := res.Data(&terraform.InstanceState{ID: "trustgrid0", Attributes: agentInterfaceState("")})
			require.Empty(t, res.ReadContext(t.Context(), d, client))
			assert.Empty(t, d.Id())
			assert.Equal(t, testIfaceURL, api.only(t, http.MethodGet).Path)
		})
	}
}

func TestVPNInterfaceUpdateForwarding(t *testing.T) {
	tests := []struct {
		name  string
		state string
		extra map[string]any
		sent  any // nil: the key must be absent
	}{
		{name: "on to off sends false", state: "true", extra: map[string]any{"forwarding": false}, sent: false},
		{name: "off to on sends true", state: "false", extra: map[string]any{"forwarding": true}, sent: true},
		{name: "unset and off sends nothing", state: "false", extra: nil, sent: nil},
		// The PUT replaces the interface: leaving out a forwarding that is on
		// (set in the portal, or before the attribute was removed) turns it off.
		{name: "unset keeps forwarding that is on", state: "true", extra: nil, sent: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tgc, api := newFakeAPI(t, func(_ fakeRequest) (int, any) { return http.StatusOK, map[string]any{} })

			res := VPNInterface()
			config := agentInterfaceConfig(tt.extra)
			config["description"] = "changed"
			d := resourceDataFor(t, res, "trustgrid0", agentInterfaceState(tt.state), config)

			diags := res.UpdateContext(context.Background(), d, tgc)
			require.False(t, diags.HasError(), "%v", diags)

			put := api.only(t, http.MethodPut)
			assert.Equal(t, testIfaceURL+"/trustgrid0", put.Path)

			got, present := put.Body["forwarding"]
			if tt.sent == nil {
				assert.False(t, present, "forwarding must not be in the body")
				assert.Equal(t, false, d.Get("forwarding"))
				return
			}
			require.True(t, present, "forwarding missing from the request body")
			assert.Equal(t, tt.sent, got)
			assert.Equal(t, tt.sent, d.Get("forwarding"))
		})
	}
}

// An existing interface plans empty after the upgrade whether or not the API
// has forwarding on, as long as the config does not set it.
func TestVPNInterfaceUnsetForwardingPlansEmpty(t *testing.T) {
	res := VPNInterface()
	for _, forwarding := range []string{"", "false", "true"} {
		t.Run("state "+forwarding, func(t *testing.T) {
			attrs := agentInterfaceState(forwarding)
			if forwarding == "" {
				delete(attrs, "forwarding") // state written before the attribute existed
			}
			state := &terraform.InstanceState{ID: "trustgrid0", Attributes: attrs}

			diff, err := res.Diff(context.Background(), state, terraform.NewResourceConfigRaw(map[string]any{
				"node_id":        testAgentUID,
				"network":        "agents",
				"interface_name": "trustgrid0",
				"inside_nat": []any{map[string]any{
					"network_cidr": "10.20.1.0/24",
					"local_cidr":   "192.168.1.0/24",
				}},
			}), nil)
			require.NoError(t, err)
			assert.True(t, diff == nil || diff.Empty(), "%v", diff)
		})
	}
}

func TestVPNInterfaceReadForwarding(t *testing.T) {
	on, off := true, false
	cases := []struct {
		name string
		api  *bool
		want bool
	}{
		{"missing reads as off", nil, false},
		{"false", &off, false},
		{"true", &on, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			iface := map[string]any{"interfaceName": "trustgrid0", "insideNats": []any{}}
			if c.api != nil {
				iface["forwarding"] = *c.api
			}
			tgc, api := newFakeAPI(t, func(_ fakeRequest) (int, any) { return http.StatusOK, []any{iface} })

			res := VPNInterface()
			d := res.Data(&terraform.InstanceState{ID: "trustgrid0", Attributes: agentInterfaceState("")})

			diags := res.ReadContext(context.Background(), d, tgc)
			require.False(t, diags.HasError(), "%v", diags)
			assert.Equal(t, testIfaceURL, api.only(t, http.MethodGet).Path)
			assert.Equal(t, c.want, d.Get("forwarding"))
		})
	}
}

// The cluster interface API does not accept forwarding.
func TestVPNInterfaceForwardingIsNodeOnly(t *testing.T) {
	res := VPNInterface()
	diags := res.Validate(terraform.NewResourceConfigRaw(map[string]any{
		"cluster_fqdn":   testClusterFQDN,
		"network":        "agents",
		"interface_name": "trustgrid0",
		"forwarding":     true,
	}))
	require.True(t, diags.HasError())
	var all strings.Builder
	for _, dg := range diags {
		all.WriteString(dg.Summary + dg.Detail + "\n")
	}
	assert.Contains(t, all.String(), "conflicts with cluster_fqdn")

	body, err := json.Marshal((&HCLVPNInterface{ClusterFQDN: testClusterFQDN, InterfaceName: "ens192"}).toTGVPNInterface())
	require.NoError(t, err)
	assert.NotContains(t, string(body), "forwarding", "a cluster interface body must not carry forwarding")
}
