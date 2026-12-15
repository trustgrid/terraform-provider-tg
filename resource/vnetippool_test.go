package resource

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testPoolUID  = "2c0a8d6c-5b0e-4b53-9a0f-0d3b8c1f7e21"
	testPoolBase = "/v2/domain/test.example/network/agents"
	testPoolURL  = testPoolBase + "/ip-pool"
)

func TestVNetIPPoolSchemaIsValid(t *testing.T) {
	require.NoError(t, VNetIPPool().InternalValidate(nil, true))
}

func TestVNetIPPoolCIDRValidation(t *testing.T) {
	tests := []struct {
		cidr  string
		valid bool
	}{
		{"10.20.0.0/24", true},
		{"10.20.0.5/32", true},
		{"10.20.0.5/24", false}, // host bits set: the API wants the network address
		{"10.20.0.0", false},
		{"0.0.0.0/0", false},
		{"fd00::/64", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.cidr, func(t *testing.T) {
			_, errs := VNetIPPool().Schema["cidr"].ValidateFunc(tt.cidr, "cidr")
			if tt.valid {
				assert.Empty(t, errs)
			} else {
				assert.NotEmpty(t, errs)
			}
		})
	}
}

func TestVNetIPPoolCreateStagesThenCommits(t *testing.T) {
	tgc, api := newFakeAPI(t, func(r fakeRequest) (int, any) {
		switch {
		case r.Method == http.MethodPost && r.Path == testPoolURL:
			return http.StatusOK, map[string]any{"uid": testPoolUID, "cidr": r.Body["cidr"], "addressesAvailable": 254}
		case r.Method == http.MethodGet && r.Path == testPoolBase+"/change/validate":
			return http.StatusOK, map[string]any{"digest": "abc123"}
		case r.Method == http.MethodPost && r.Path == testPoolBase+"/change/commit":
			return http.StatusOK, map[string]any{}
		}
		return http.StatusNotFound, map[string]any{"error": "Not found"}
	})

	res := VNetIPPool()
	d := resourceDataFor(t, res, "", nil, map[string]any{
		"network":     "agents",
		"cidr":        "10.20.0.0/24",
		"description": "agent management addresses",
	})

	diags := res.CreateContext(context.Background(), d, tgc)
	require.False(t, diags.HasError(), "%v", diags)

	posts := api.all(http.MethodPost)
	require.Len(t, posts, 2)
	assert.Equal(t, testPoolURL, posts[0].Path)
	assert.Equal(t, map[string]any{"cidr": "10.20.0.0/24", "description": "agent management addresses"}, posts[0].Body)
	assert.Equal(t, testPoolBase+"/change/commit", posts[1].Path)
	assert.Equal(t, "abc123", posts[1].Body["digest"], "commit must carry the validate digest")

	assert.Equal(t, testPoolUID, d.Id())
	assert.Equal(t, testPoolUID, d.Get("uid"))
}

func TestVNetIPPoolCreateOmitsUnsetDescription(t *testing.T) {
	tgc, api := newFakeAPI(t, func(r fakeRequest) (int, any) {
		if r.Method == http.MethodPost && r.Path == testPoolURL {
			return http.StatusOK, map[string]any{"uid": testPoolUID}
		}
		return http.StatusOK, map[string]any{"digest": "abc123"}
	})

	res := VNetIPPool()
	d := resourceDataFor(t, res, "", nil, map[string]any{"network": "agents", "cidr": "10.20.0.0/24"})

	diags := res.CreateContext(context.Background(), d, tgc)
	require.False(t, diags.HasError(), "%v", diags)
	assert.Equal(t, map[string]any{"cidr": "10.20.0.0/24"}, api.all(http.MethodPost)[0].Body)
}

// A commit that fails leaves the pool staged, where it can still be deleted.
// Create removes it so a retry does not add a second pool on the same CIDR.
func TestVNetIPPoolCreateRollsBackWhenCommitFails(t *testing.T) {
	tgc, api := newFakeAPI(t, func(r fakeRequest) (int, any) {
		switch {
		case r.Method == http.MethodPost && r.Path == testPoolURL:
			return http.StatusOK, map[string]any{"uid": testPoolUID}
		case r.Method == http.MethodGet:
			return http.StatusOK, map[string]any{"digest": "abc123"}
		case r.Method == http.MethodPost:
			return http.StatusUnprocessableEntity, map[string]any{"error": []string{"Changes have been made that were not submitted."}}
		}
		return http.StatusOK, map[string]any{}
	})

	res := VNetIPPool()
	d := resourceDataFor(t, res, "", nil, map[string]any{"network": "agents", "cidr": "10.20.0.0/24"})

	diags := res.CreateContext(context.Background(), d, tgc)
	require.True(t, diags.HasError())
	assert.Equal(t, testPoolURL+"/"+testPoolUID, api.only(t, http.MethodDelete).Path)
	assert.Empty(t, d.Id(), "a rolled-back pool must not be left in state")
}

func poolState() map[string]string {
	return map[string]string{
		"id":          testPoolUID,
		"uid":         testPoolUID,
		"network":     "agents",
		"cidr":        "10.20.0.0/24",
		"description": "agent management addresses",
	}
}

// The API refuses to delete a committed pool. Destroy must still succeed: the
// pool leaves the state and the user is told it stays until the network goes.
func TestVNetIPPoolDeleteOfCommittedPoolWarnsAndSucceeds(t *testing.T) {
	tgc, api := newFakeAPI(t, func(r fakeRequest) (int, any) {
		if r.Method == http.MethodDelete {
			return http.StatusUnprocessableEntity, map[string]any{"error": []string{"Commited IP pools cannot be removed"}}
		}
		return http.StatusOK, map[string]any{"digest": "abc123"}
	})

	res := VNetIPPool()
	d := res.Data(&terraform.InstanceState{ID: testPoolUID, Attributes: poolState()})

	diags := res.DeleteContext(context.Background(), d, tgc)
	require.False(t, diags.HasError(), "a committed pool must not fail the destroy: %v", diags)
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Warning, diags[0].Severity)
	assert.Contains(t, diags[0].Detail, "removed with its virtual network")
	assert.Contains(t, diags[0].Detail, testPoolUID)

	assert.Equal(t, testPoolURL+"/"+testPoolUID, api.only(t, http.MethodDelete).Path)
	assert.Empty(t, api.all(http.MethodPost), "nothing was staged, so nothing to commit")
}

func TestVNetIPPoolDeleteOfStagedPoolCommits(t *testing.T) {
	tgc, api := newFakeAPI(t, func(_ fakeRequest) (int, any) {
		return http.StatusOK, map[string]any{"digest": "abc123"}
	})

	res := VNetIPPool()
	d := res.Data(&terraform.InstanceState{ID: testPoolUID, Attributes: poolState()})

	diags := res.DeleteContext(context.Background(), d, tgc)
	assert.Empty(t, diags)
	assert.Equal(t, testPoolURL+"/"+testPoolUID, api.only(t, http.MethodDelete).Path)
	assert.Equal(t, testPoolBase+"/change/commit", api.only(t, http.MethodPost).Path)
}

func TestVNetIPPoolDeleteOtherErrorsFail(t *testing.T) {
	tgc, _ := newFakeAPI(t, func(_ fakeRequest) (int, any) {
		return http.StatusForbidden, map[string]any{"error": "Permission denied"}
	})

	res := VNetIPPool()
	d := res.Data(&terraform.InstanceState{ID: testPoolUID, Attributes: poolState()})

	assert.True(t, res.DeleteContext(context.Background(), d, tgc).HasError())
}

func TestVNetIPPoolRead(t *testing.T) {
	tests := []struct {
		name   string
		status int
		reply  map[string]any
		gone   bool
	}{
		{
			name:   "committed pool",
			status: http.StatusOK,
			reply:  map[string]any{"uid": testPoolUID, "cidr": "10.20.0.0/24", "description": "from the api"},
		},
		{
			name:   "deleted pool",
			status: http.StatusNotFound,
			reply:  map[string]any{"error": "Not found"},
			gone:   true,
		},
		{
			name:   "pool with a staged delete",
			status: http.StatusOK,
			reply:  map[string]any{"uid": testPoolUID, "cidr": "10.20.0.0/24", "changeType": "absent"},
			gone:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tgc, api := newFakeAPI(t, func(_ fakeRequest) (int, any) { return tt.status, tt.reply })

			res := VNetIPPool()
			d := res.Data(&terraform.InstanceState{ID: testPoolUID, Attributes: poolState()})

			diags := res.ReadContext(context.Background(), d, tgc)
			require.False(t, diags.HasError(), "%v", diags)
			assert.Equal(t, testPoolURL+"/"+testPoolUID, api.only(t, http.MethodGet).Path)

			if tt.gone {
				assert.Empty(t, d.Id(), "a pool that is gone must leave the state")
				return
			}
			assert.Equal(t, testPoolUID, d.Id())
			assert.Equal(t, "agents", d.Get("network"))
			assert.Equal(t, "10.20.0.0/24", d.Get("cidr"))
			assert.Equal(t, "from the api", d.Get("description"))
		})
	}
}

func TestVNetIPPoolImport(t *testing.T) {
	res := VNetIPPool()

	d := res.Data(&terraform.InstanceState{ID: "agents/" + testPoolUID})
	out, err := res.Importer.StateContext(context.Background(), d, nil)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, testPoolUID, out[0].Id())
	assert.Equal(t, "agents", out[0].Get("network"))
	assert.Equal(t, testPoolUID, out[0].Get("uid"))

	for _, bad := range []string{testPoolUID, "agents/", "/" + testPoolUID} {
		_, err := res.Importer.StateContext(context.Background(), res.Data(&terraform.InstanceState{ID: bad}), nil)
		assert.Error(t, err, bad)
	}
}

// The API has no update and cannot delete a committed pool, so a description
// change can be neither applied nor replaced; a new cidr can only add a pool.
func TestVNetIPPoolPlan(t *testing.T) {
	res := VNetIPPool()
	state := &terraform.InstanceState{ID: testPoolUID, Attributes: poolState()}
	config := func(cidr, description string) *terraform.ResourceConfig {
		return terraform.NewResourceConfigRaw(map[string]any{"network": "agents", "cidr": cidr, "description": description})
	}

	t.Run("unchanged plans empty", func(t *testing.T) {
		diff, err := res.Diff(context.Background(), state, config("10.20.0.0/24", "agent management addresses"), nil)
		require.NoError(t, err)
		assert.True(t, diff == nil || diff.Empty())
	})

	t.Run("description change is rejected", func(t *testing.T) {
		_, err := res.Diff(context.Background(), state, config("10.20.0.0/24", "renamed"), nil)
		require.Error(t, err)
		assert.ErrorContains(t, err, "cannot be changed")
	})

	t.Run("cidr change replaces", func(t *testing.T) {
		diff, err := res.Diff(context.Background(), state, config("10.21.0.0/24", "renamed"), nil)
		require.NoError(t, err)
		require.NotNil(t, diff)
		assert.True(t, diff.RequiresNew())
	})
}
