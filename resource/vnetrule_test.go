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

func TestVNetAccessRuleSourceAndDestValidation(t *testing.T) {
	res := VNetAccessRule()
	tests := []struct {
		name  string
		field string
		value string
		valid bool
	}{
		{name: "source cidr", field: "source", value: "10.10.20.0/24", valid: true},
		{name: "source network group name", field: "source", value: "edge-hosts", valid: true},
		{name: "source empty", field: "source", value: "", valid: false},
		{name: "source blank", field: "source", value: "  ", valid: false},
		{name: "dest cidr", field: "dest", value: "0.0.0.0/0", valid: true},
		{name: "dest network group name", field: "dest", value: "gw-hosts", valid: true},
		{name: "dest public", field: "dest", value: "public", valid: true},
		{name: "dest empty", field: "dest", value: "", valid: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, errs := res.Schema[tt.field].ValidateFunc(tt.value, tt.field)
			if tt.valid {
				assert.Empty(t, errs)
			} else {
				assert.NotEmpty(t, errs)
			}
		})
	}
}

func TestVNetAccessRuleGroupSourceAndNotDestRoundTrip(t *testing.T) {
	res := VNetAccessRule()
	d := schema.TestResourceDataRaw(t, res.Schema, map[string]any{
		"network":     "my-network",
		"action":      "allow",
		"protocol":    "tcp",
		"source":      "edge-hosts",
		"dest":        "gw-hosts",
		"not_dest":    true,
		"ports":       "443",
		"line_number": 10,
	})

	rule, err := hcl.DecodeResourceData[tg.VNetAccessRule](d)
	require.NoError(t, err)
	assert.Equal(t, "edge-hosts", rule.Source)
	assert.Equal(t, "gw-hosts", rule.Dest)
	assert.True(t, rule.NotDest)

	body, err := json.Marshal(rule)
	require.NoError(t, err)
	var sent map[string]any
	require.NoError(t, json.Unmarshal(body, &sent))
	assert.Equal(t, "edge-hosts", sent["source"])
	assert.Equal(t, true, sent["notDest"])

	rule.UID = "rule-uid"
	out := (&schema.Resource{Schema: res.Schema}).TestResourceData()
	require.NoError(t, hcl.EncodeResourceData(rule, out))
	assert.Equal(t, "edge-hosts", out.Get("source"))
	assert.Equal(t, true, out.Get("not_dest"))
}

func TestVNetAccessRuleNotDestDefaultsToFalse(t *testing.T) {
	res := VNetAccessRule()
	d := schema.TestResourceDataRaw(t, res.Schema, map[string]any{
		"network":     "my-network",
		"action":      "allow",
		"protocol":    "icmp",
		"source":      "0.0.0.0/0",
		"dest":        "0.0.0.0/0",
		"line_number": 10,
	})

	rule, err := hcl.DecodeResourceData[tg.VNetAccessRule](d)
	require.NoError(t, err)
	assert.False(t, rule.NotDest)

	// false must be on the wire: an omitted key would leave a rule stuck on true.
	body, err := json.Marshal(rule)
	require.NoError(t, err)
	var sent map[string]any
	require.NoError(t, json.Unmarshal(body, &sent))
	notDest, ok := sent["notDest"]
	require.True(t, ok, "notDest missing from the request body")
	assert.Equal(t, false, notDest)
}
