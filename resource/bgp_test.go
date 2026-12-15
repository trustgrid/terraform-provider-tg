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

func TestBGPMED(t *testing.T) {
	for input, want := range map[string]int64{
		`{}`:                              100,
		`{"localPreference":-1}`:          4294967295,
		`{"localPreference":-2147483648}`: 2147483648,
		`{"med":0,"localPreference":123}`: 0,
	} {
		var b tg.BGPConfig
		require.NoError(t, json.Unmarshal([]byte(input), &b))
		assert.Equal(t, want, b.EffectiveMED())
	}
	for _, invalid := range []float64{-1, 0.5, 4294967296} {
		_, errs := validateMED(invalid, "med")
		assert.NotEmpty(t, errs)
	}
}

func TestBGPValidation(t *testing.T) {
	for _, invalid := range []string{"::1", "::ffff:192.0.2.1", "bad", "192.0.2.256"} {
		_, errs := BGPRouter().Schema["router_id"].ValidateFunc(invalid, "router_id")
		assert.NotEmpty(t, errs)
	}
	for _, r := range []func() *schema.Resource{BGPPeerGroup, BGPPeer} {
		_, errs := r().Schema["name"].ValidateFunc("  ", "name")
		assert.NotEmpty(t, errs)
	}
	_, errs := bgpMatchCIDR("0.0.0.0/8", "prefix")
	assert.NotEmpty(t, errs)
	_, errs = bgpMatchCIDR("0.0.0.0/0", "prefix")
	assert.Empty(t, errs)
	_, errs = bgpCIDR("::/0", "prefix")
	assert.NotEmpty(t, errs)
	for _, mode := range []string{"configured", "exact", "matched", "combined"} {
		p := hcl.BGPMatchPrefix{Prefix: "0.0.0.0/0", Mode: mode, Exact: true}.ToTG()
		assert.Equal(t, mode, flattenMatches([]tg.BGPMatchPrefix{p})[0]["mode"])
	}
}

func TestNewBGPChildID(t *testing.T) {
	before := map[string]string{"existing": "old"}
	after := map[string]string{"existing": "target", "new": "target"}
	id, err := newBGPChildID(before, after, "target")
	require.NoError(t, err)
	assert.Equal(t, "new", id)
	after["concurrent"] = "target"
	_, err = newBGPChildID(before, after, "target")
	require.Error(t, err)
}
