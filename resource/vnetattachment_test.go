package resource

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testAgentUID     = "35ee5516-c6d5-409b-b1ba-6aa2d0dd92fc"
	testNodeVPNURL   = "/v2/node/" + testAgentUID + "/vpn"
	testClusterFQDN  = "edge.test.example"
	testClusterVPN   = "/v2/cluster/" + testClusterFQDN + "/vpn"
	testPoolAssigned = "10.20.0.1"
)

func TestVPNAttachmentSchemaIsValid(t *testing.T) {
	require.NoError(t, VPNAttachment().InternalValidate(nil, true))
	require.NoError(t, VNetAttachment().InternalValidate(nil, true))
}

// An agent attached with no ip is assigned one from the network's IP pool.
// The request must not carry an ip, and the assigned address must land in
// state so other resources can reference it.
func TestVPNAttachmentCreateWithoutIPReadsBackTheAssignedAddress(t *testing.T) {
	tgc, api := newFakeAPI(t, func(r fakeRequest) (int, any) {
		// What the API answers for an agent: the stored row, with the address
		// and the pool it came from.
		return http.StatusOK, map[string]any{
			"networkName": r.Body["networkName"],
			"ip":          testPoolAssigned,
			"poolID":      testPoolUID,
			"nodeUid":     testAgentUID,
		}
	})

	res := VPNAttachment()
	d := resourceDataFor(t, res, "", nil, map[string]any{"node_id": testAgentUID, "network": "agents"})

	diags := res.CreateContext(context.Background(), d, tgc)
	require.False(t, diags.HasError(), "%v", diags)

	post := api.only(t, http.MethodPost)
	assert.Equal(t, testNodeVPNURL, post.Path)
	assert.Equal(t, map[string]any{"networkName": "agents"}, post.Body, "an unset ip must not be sent")

	assert.Equal(t, "agents", d.Id())
	assert.Equal(t, testPoolAssigned, d.Get("ip"))
}

func TestVPNAttachmentCreateWithStaticIPSendsIt(t *testing.T) {
	tgc, api := newFakeAPI(t, func(r fakeRequest) (int, any) { return http.StatusOK, r.Body })

	res := VPNAttachment()
	d := resourceDataFor(t, res, "", nil, map[string]any{
		"node_id":         testAgentUID,
		"network":         "agents",
		"ip":              "10.10.14.4",
		"validation_cidr": "10.10.14.0/24",
	})

	diags := res.CreateContext(context.Background(), d, tgc)
	require.False(t, diags.HasError(), "%v", diags)

	assert.Equal(t, map[string]any{"networkName": "agents", "ip": "10.10.14.4", "route": "10.10.14.0/24"}, api.only(t, http.MethodPost).Body)
	assert.Equal(t, "10.10.14.4", d.Get("ip"))
}

// A cluster attachment has no ip: none is sent and none comes back.
func TestVPNAttachmentCreateForClusterHasNoIP(t *testing.T) {
	tgc, api := newFakeAPI(t, func(r fakeRequest) (int, any) { return http.StatusOK, r.Body })

	res := VPNAttachment()
	d := resourceDataFor(t, res, "", nil, map[string]any{
		"cluster_fqdn":    testClusterFQDN,
		"network":         "agents",
		"validation_cidr": "10.10.14.0/24",
	})

	diags := res.CreateContext(context.Background(), d, tgc)
	require.False(t, diags.HasError(), "%v", diags)

	post := api.only(t, http.MethodPost)
	assert.Equal(t, testClusterVPN, post.Path)
	assert.Equal(t, map[string]any{"networkName": "agents", "route": "10.10.14.0/24"}, post.Body)
	assert.Empty(t, d.Get("ip"))
}

func TestVPNAttachmentIPStillNeedsANode(t *testing.T) {
	res := VPNAttachment()
	diags := res.Validate(terraform.NewResourceConfigRaw(map[string]any{
		"cluster_fqdn": testClusterFQDN,
		"network":      "agents",
		"ip":           "10.10.14.4",
	}))
	assert.True(t, diags.HasError(), "ip on a cluster attachment must stay invalid")
}

func agentAttachmentState() map[string]string {
	return map[string]string{
		"id":      "agents",
		"node_id": testAgentUID,
		"network": "agents",
		"ip":      testPoolAssigned,
	}
}

// With no ip in the config, a pool-assigned address in state is not a diff.
func TestVPNAttachmentAssignedAddressPlansEmpty(t *testing.T) {
	res := VPNAttachment()
	state := &terraform.InstanceState{ID: "agents", Attributes: agentAttachmentState()}

	diff, err := res.Diff(context.Background(), state, terraform.NewResourceConfigRaw(map[string]any{
		"node_id": testAgentUID,
		"network": "agents",
	}), nil)
	require.NoError(t, err)
	assert.True(t, diff == nil || diff.Empty(), "%v", diff)
}

// The API's PUT rebuilds the attachment from the body. An update that leaves
// ip out would take the agent's address away, so the address in state is sent
// back when the config sets none.
func TestVPNAttachmentUpdateKeepsTheAssignedAddress(t *testing.T) {
	tgc, api := newFakeAPI(t, func(_ fakeRequest) (int, any) { return http.StatusOK, map[string]any{} })

	res := VPNAttachment()
	d := resourceDataFor(t, res, "agents", agentAttachmentState(), map[string]any{
		"node_id":         testAgentUID,
		"network":         "agents",
		"validation_cidr": "10.20.0.0/24",
	})

	diags := res.UpdateContext(context.Background(), d, tgc)
	require.False(t, diags.HasError(), "%v", diags)

	put := api.only(t, http.MethodPut)
	assert.Equal(t, testNodeVPNURL+"/agents", put.Path)
	assert.Equal(t, map[string]any{"networkName": "agents", "ip": testPoolAssigned, "route": "10.20.0.0/24"}, put.Body)
	assert.Equal(t, testPoolAssigned, d.Get("ip"))
}

func TestVPNAttachmentUpdateSendsANewStaticIP(t *testing.T) {
	tgc, api := newFakeAPI(t, func(_ fakeRequest) (int, any) { return http.StatusOK, map[string]any{} })

	res := VPNAttachment()
	d := resourceDataFor(t, res, "agents", agentAttachmentState(), map[string]any{
		"node_id": testAgentUID,
		"network": "agents",
		"ip":      "10.20.0.99",
	})

	diags := res.UpdateContext(context.Background(), d, tgc)
	require.False(t, diags.HasError(), "%v", diags)
	assert.Equal(t, "10.20.0.99", api.only(t, http.MethodPut).Body["ip"])
}

func TestVPNAttachmentUpdateForClusterSendsNoIP(t *testing.T) {
	tgc, api := newFakeAPI(t, func(_ fakeRequest) (int, any) { return http.StatusOK, map[string]any{} })

	res := VPNAttachment()
	state := map[string]string{"id": "agents", "cluster_fqdn": testClusterFQDN, "network": "agents", "ip": ""}
	d := resourceDataFor(t, res, "agents", state, map[string]any{
		"cluster_fqdn":    testClusterFQDN,
		"network":         "agents",
		"validation_cidr": "10.10.14.0/24",
	})

	diags := res.UpdateContext(context.Background(), d, tgc)
	require.False(t, diags.HasError(), "%v", diags)

	put := api.only(t, http.MethodPut)
	assert.Equal(t, testClusterVPN+"/agents", put.Path)
	assert.Equal(t, map[string]any{"networkName": "agents", "route": "10.10.14.0/24"}, put.Body)
}
