package resource

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"

	"github.com/trustgrid/terraform-provider-tg/hcl"
	"github.com/trustgrid/terraform-provider-tg/tg"
)

type bgpKind int

const (
	bgpRouter bgpKind = iota
	bgpGroup
	bgpPeer
	bgpExport
)

func BGPRouter() *schema.Resource {
	r := bgpRouter.resource("Manage node BGP settings. Import by node UUID. Destroy disables BGP and preserves peer groups and policies.")
	r.Schema["enabled"] = &schema.Schema{Type: schema.TypeBool, Required: true, Description: "Enable BGP."}
	r.Schema["client"] = &schema.Schema{Type: schema.TypeBool, Required: true, Description: "Run the local speaker in client mode."}
	r.Schema["router_id"] = &schema.Schema{Type: schema.TypeString, Required: true, ValidateFunc: bgpIPv4, Description: "IPv4 router ID."}
	r.Schema["med"] = &schema.Schema{Type: schema.TypeFloat, Optional: true, Computed: true, ValidateFunc: validateMED, Description: "Multi-exit discriminator for all exports (0–4294967295). Omit to preserve the current value. Set 100 to restore the default. Lower values are preferred when earlier selection criteria tie."}
	return r
}

func BGPPeerGroup() *schema.Resource {
	return bgpGroup.resource("Manage a BGP peer group. Import with node_uuid/group_uuid. Replacing or deleting the group removes its peers and policies.")
}

func BGPPeer() *schema.Resource {
	r := bgpPeer.resource("Manage a BGP peer. Import with node_uuid/group_uuid/peer_uuid.")
	r.Schema["ip"] = &schema.Schema{Type: schema.TypeString, Required: true, ValidateFunc: bgpIPv4, Description: "Remote IPv4 address."}
	r.Schema["secret"] = &schema.Schema{Type: schema.TypeString, Optional: true, Sensitive: true, Description: "MD5 secret. Omission preserves an existing secret. Terraform stores configured secrets in state."}
	return r
}

func BGPExportPolicy() *schema.Resource {
	r := bgpExport.resource("Manage a BGP export policy and its ordered VPN matches. Import with node_uuid/group_uuid/policy_uuid. Action prefixes are managed separately.")
	r.Schema["action"] = &schema.Schema{Type: schema.TypeString, Required: true, ValidateFunc: validation.StringInSlice([]string{"allow", "deny"}, false), Description: "Policy decision, allow or deny."}
	r.Schema["cluster"] = &schema.Schema{Type: schema.TypeBool, Required: true, Description: "Advertise only from the active member. Set true on active/standby clusters. A standby advertising routes can drop traffic."}
	r.Schema["network_id"] = &schema.Schema{Type: schema.TypeInt, Optional: true, ValidateFunc: validation.IntAtLeast(1), Description: "ID of an attached VPN network, including one inherited from a cluster. Remove to clear the selection."}
	r.Schema["match_prefix"] = &schema.Schema{Type: schema.TypeList, Optional: true, Description: "VPN matches in evaluation order. The first match controls the advertisement.", Elem: &schema.Resource{Schema: map[string]*schema.Schema{
		"prefix":      {Type: schema.TypeString, Required: true, ValidateFunc: bgpMatchCIDR, Description: "IPv4 CIDR to match."},
		"mode":        {Type: schema.TypeString, Optional: true, ValidateFunc: validation.StringInSlice([]string{"exact", "configured", "matched", "combined"}, false), Description: "Use exact for the prefix alone. Other modes also match more-specific routes and advertise the configured prefix, matched routes, or both (combined). Requires node mode support."},
		"exact":       {Type: schema.TypeBool, Optional: true, Default: true, Description: "Legacy selector when mode is omitted. False includes more-specific routes and advertises the configured prefix."},
		"advertised":  {Type: schema.TypeString, Optional: true, ValidateFunc: bgpCIDR, Description: "Override the advertisement with this IPv4 CIDR."},
		"description": {Type: schema.TypeString, Optional: true, Description: "Match description."},
	}}}
	return r
}

// The SDK uses native int for TypeInt. TypeFloat represents all uint32 values
// exactly, including on the provider's 32-bit release targets.
func validateMED(v any, key string) ([]string, []error) {
	n, ok := v.(float64)
	if !ok || n != math.Trunc(n) || n < 0 || n > math.MaxUint32 {
		return nil, []error{fmt.Errorf("%s must be an integer between 0 and 4294967295", key)}
	}
	return nil, nil
}

func bgpIPv4(v any, key string) ([]string, []error) {
	ip, err := netip.ParseAddr(fmt.Sprint(v))
	if err != nil || !ip.Is4() {
		return nil, []error{fmt.Errorf("%s must be an IPv4 address", key)}
	}
	return nil, nil
}

func bgpMatchCIDR(v any, key string) ([]string, []error) {
	if strings.HasPrefix(fmt.Sprint(v), "0.0.0.0/") && v != "0.0.0.0/0" {
		return nil, []error{fmt.Errorf("%s must use /0 for 0.0.0.0", key)}
	}
	return bgpCIDR(v, key)
}

func bgpCIDR(v any, key string) ([]string, []error) {
	p, err := netip.ParsePrefix(fmt.Sprint(v))
	if err != nil || !p.Addr().Is4() {
		return nil, []error{fmt.Errorf("%s must be an IPv4 CIDR", key)}
	}
	return nil, nil
}

func (k bgpKind) resource(description string) *schema.Resource {
	fields := map[string]*schema.Schema{
		"node_id": {Type: schema.TypeString, Required: true, ForceNew: true, ValidateFunc: validation.IsUUID, Description: "Node UUID."},
	}
	if k == bgpRouter || k == bgpPeer {
		fields["asn"] = &schema.Schema{Type: schema.TypeInt, Required: true, ValidateFunc: validation.IntBetween(1, 65534), Description: "Autonomous system number (1–65534)."}
	}
	if k != bgpRouter {
		fields["name"] = &schema.Schema{Type: schema.TypeString, Required: true, ForceNew: k == bgpGroup, ValidateFunc: validation.StringIsNotWhiteSpace, Description: "Name within the parent."}
	}
	if k == bgpPeer || k == bgpExport {
		fields["group_id"] = &schema.Schema{Type: schema.TypeString, Required: true, ForceNew: true, ValidateFunc: validation.IsUUID, Description: "BGP peer group UUID."}
	}
	r := &schema.Resource{Description: description, Schema: fields, CreateContext: k.save, ReadContext: k.read, DeleteContext: k.remove, Importer: &schema.ResourceImporter{StateContext: k.importState}}
	if k != bgpGroup {
		r.UpdateContext = k.save
	}
	return r
}

func (k bgpKind) importState(_ context.Context, d *schema.ResourceData, _ any) ([]*schema.ResourceData, error) {
	ids := strings.Split(d.Id(), "/")
	count := []int{1, 2, 3, 3}[k]
	if len(ids) != count {
		return nil, fmt.Errorf("expected %d slash-separated UUIDs", count)
	}
	for _, id := range ids {
		if _, errs := validation.IsUUID(id, "id"); len(errs) > 0 {
			return nil, errs[0]
		}
	}
	if err := d.Set("node_id", ids[0]); err != nil {
		return nil, err
	}
	if count == 3 {
		if err := d.Set("group_id", ids[1]); err != nil {
			return nil, err
		}
	}
	d.SetId(ids[count-1])
	return []*schema.ResourceData{d}, nil
}

func readBGP(ctx context.Context, c *tg.Client, d *schema.ResourceData) (*tg.BGPConfig, error) {
	var node struct {
		Config struct {
			BGP *tg.BGPConfig `json:"_bgp"`
		} `json:"config"`
	}
	err := c.Get(ctx, "/node/"+fmt.Sprint(d.Get("node_id")), &node)
	if errors.As(err, new(*tg.NotFoundError)) {
		return nil, nil
	}
	if err != nil {
		// Client.Get can include the entire node document in a decode error.
		return nil, fmt.Errorf("failed to read BGP settings for node %s", d.Get("node_id"))
	}
	return node.Config.BGP, nil
}

func (k bgpKind) lookup(b *tg.BGPConfig, d *schema.ResourceData) (string, map[string]any) {
	if b == nil {
		return "", nil
	}
	if k == bgpRouter {
		return fmt.Sprint(d.Get("node_id")), map[string]any{"enabled": b.Enabled, "client": b.Client, "router_id": b.RouterID, "asn": b.ASN, "med": float64(b.EffectiveMED())}
	}
	for _, g := range b.Groups {
		if k == bgpGroup {
			if g.ID == d.Id() {
				return g.ID, map[string]any{"name": g.Name}
			}
			continue
		}
		if g.ID != d.Get("group_id") {
			continue
		}
		if k == bgpPeer {
			for _, p := range g.Peers {
				if p.ID == d.Id() {
					return p.ID, map[string]any{"name": p.Name, "ip": p.IP, "asn": p.ASN}
				}
			}
		} else {
			for _, p := range g.Exports {
				if p.ID == d.Id() {
					return p.ID, map[string]any{"name": p.Name, "cluster": p.Match.Cluster, "action": p.Action.Action, "network_id": p.Match.Network, "match_prefix": flattenMatches(p.Match.Prefixes)}
				}
			}
		}
	}
	return "", nil
}

func (k bgpKind) read(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	b, err := readBGP(ctx, tg.GetClient(meta), d)
	if err != nil {
		return diag.FromErr(err)
	}
	id, fields := k.lookup(b, d)
	d.SetId(id)
	return diag.FromErr(setBGPFields(d, fields))
}

func setBGPFields(d *schema.ResourceData, fields map[string]any) error {
	for key, val := range fields {
		if err := d.Set(key, val); err != nil {
			return err
		}
	}
	return nil
}

func bgpURL(d *schema.ResourceData) string {
	return "/v2/node/" + fmt.Sprint(d.Get("node_id")) + "/config/network/bgp"
}
func groupURL(d *schema.ResourceData) string {
	return bgpURL(d) + "/peer-group/" + fmt.Sprint(d.Get("group_id"))
}

func (k bgpKind) save(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	c := tg.GetClient(meta)
	c.Lock.Lock()
	defer c.Lock.Unlock()
	if k == bgpRouter {
		config, err := hcl.DecodeResourceData[hcl.BGPRouter](d)
		if err != nil {
			return diag.FromErr(err)
		}
		settings := tg.BGPConfigUpdate{Enabled: config.Enabled, Client: config.Client, RouterID: config.RouterID, ASN: config.ASN}
		raw := d.GetRawConfig()
		if !raw.IsNull() && raw.GetAttr("med").IsKnown() && !raw.GetAttr("med").IsNull() {
			med := int64(config.MED)
			settings.MED = &med
		}
		if _, err := c.Put(ctx, bgpURL(d), settings); err != nil {
			return diag.FromErr(err)
		}
		d.SetId(fmt.Sprint(d.Get("node_id")))
	} else if err := k.saveChild(ctx, c, d); err != nil {
		if k == bgpPeer && d.Get("secret") != "" {
			// The generic client includes the request body in write errors.
			return diag.Errorf("could not save BGP peer %q (request contains a secret)", d.Get("name"))
		}
		return diag.FromErr(err)
	}
	// A stale snapshot immediately after a write must not clear a known ID.
	// Only retry reads. An ordinary refresh can still detect remote deletion.
	err := retry.RetryContext(ctx, 5*time.Second, func() *retry.RetryError {
		b, err := readBGP(ctx, c, d)
		if err != nil {
			return retry.NonRetryableError(err)
		}
		id, fields := k.lookup(b, d)
		if id == "" {
			return retry.RetryableError(fmt.Errorf("BGP object %s is missing from post-write readback", d.Id()))
		}
		if err := setBGPFields(d, fields); err != nil {
			return retry.NonRetryableError(err)
		}
		return nil
	})
	return diag.FromErr(err)
}

func (k bgpKind) childNames(b *tg.BGPConfig, d *schema.ResourceData) map[string]string {
	names := map[string]string{}
	if b == nil {
		return names
	}
	for _, g := range b.Groups {
		if k == bgpGroup {
			names[g.ID] = g.Name
			continue
		}
		if g.ID != d.Get("group_id") {
			continue
		}
		if k == bgpPeer {
			for _, p := range g.Peers {
				names[p.ID] = p.Name
			}
		} else {
			for _, p := range g.Exports {
				names[p.ID] = p.Name
			}
		}
	}
	return names
}

func newBGPChildID(before, after map[string]string, name string) (string, error) {
	var found string
	for id, n := range after {
		if _, exists := before[id]; exists || n != name {
			continue
		}
		if found != "" || id == "" {
			return "", fmt.Errorf("no unique ID for %q", name)
		}
		found = id
	}
	return found, nil
}

func (k bgpKind) saveChild(ctx context.Context, c *tg.Client, d *schema.ResourceData) error {
	name := fmt.Sprint(d.Get("name"))
	var path string
	var body any
	var config hcl.BGPExportPolicy
	switch k {
	case bgpRouter:
		return errors.New("router settings require the BGP endpoint")
	case bgpGroup:
		path = bgpURL(d) + "/peer-groups"
		body = map[string]string{"name": name}
	case bgpPeer:
		path = groupURL(d) + "/peers"
		peer, err := hcl.DecodeResourceData[hcl.BGPPeer](d)
		if err != nil {
			return err
		}
		body = tg.BGPPeer{Name: peer.Name, IP: peer.IP, ASN: peer.ASN, Secret: peer.Secret}
	case bgpExport:
		var err error
		config, err = hcl.DecodeResourceData[hcl.BGPExportPolicy](d)
		if err != nil {
			return err
		}
		path = groupURL(d) + "/export-policies"
		policy := tg.BGPExportPolicy{Name: config.Name}
		policy.Match.Cluster = config.Cluster
		policy.Action.Action = config.Action
		body = policy
	}
	b, err := readBGP(ctx, c, d)
	if err != nil {
		return err
	}
	if d.Id() == "" {
		before := k.childNames(b, d)
		for _, existing := range before {
			if existing == name {
				return fmt.Errorf("%q already exists, import it before managing it", name)
			}
		}
		if _, err = c.Post(ctx, path, body); err != nil {
			return err
		}
		// POST returns no object ID. Retry reads only, never repeat the POST.
		err = retry.RetryContext(ctx, 5*time.Second, func() *retry.RetryError {
			b, err = readBGP(ctx, c, d)
			if err != nil {
				return retry.RetryableError(err)
			}
			id, lookupErr := newBGPChildID(before, k.childNames(b, d), name)
			if lookupErr != nil {
				return retry.NonRetryableError(lookupErr)
			}
			if id == "" {
				return retry.RetryableError(fmt.Errorf("new ID missing for %q", name))
			}
			d.SetId(id)
			return nil
		})
		if err != nil {
			return fmt.Errorf("created %q but could not identify it, verify and import before retrying: %w", name, err)
		}
	} else {
		if _, fields := k.lookup(b, d); fields == nil {
			return fmt.Errorf("BGP object %s no longer exists", d.Id())
		}
		if k == bgpExport {
			if _, err := currentExport(b, d); err != nil {
				return err
			}
		}
		if k == bgpPeer || d.HasChanges("name", "cluster", "action") {
			if _, err = c.Put(ctx, path+"/"+d.Id(), body); err != nil {
				return err
			}
		}
	}
	if k == bgpExport {
		policy, err := currentExport(b, d)
		if err != nil {
			return err
		}
		return syncMatches(ctx, c, d, policy, config)
	}
	return nil
}

func currentExport(b *tg.BGPConfig, d *schema.ResourceData) (tg.BGPExportPolicy, error) {
	for _, g := range b.Groups {
		if g.ID != d.Get("group_id") {
			continue
		}
		for _, p := range g.Exports {
			if p.ID != d.Id() {
				continue
			}
			for _, entry := range p.Match.Prefixes {
				if entry.ID == "" {
					return p, fmt.Errorf("match prefix %s has no ID", entry.Prefix)
				}
			}
			return p, nil
		}
	}
	return tg.BGPExportPolicy{}, fmt.Errorf("export policy %s missing from node", d.Id())
}

func (k bgpKind) remove(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	c := tg.GetClient(meta)
	c.Lock.Lock()
	defer c.Lock.Unlock()
	b, err := readBGP(ctx, c, d)
	if err != nil {
		return diag.FromErr(err)
	}
	if id, _ := k.lookup(b, d); id == "" {
		return nil
	}
	if k == bgpRouter {
		settings := b.BGPConfigUpdate
		settings.Enabled = false
		settings.MED = nil
		_, err = c.Put(ctx, bgpURL(d), settings)
	} else {
		path := bgpURL(d) + "/peer-group/"
		if k == bgpPeer {
			path = groupURL(d) + "/peer/"
		}
		if k == bgpExport {
			path = groupURL(d) + "/export-policy/"
		}
		err = c.Delete(ctx, path+d.Id(), nil)
	}
	return diag.FromErr(err)
}
