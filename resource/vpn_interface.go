package resource

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/trustgrid/terraform-provider-tg/hcl"
	"github.com/trustgrid/terraform-provider-tg/tg"
	"github.com/trustgrid/terraform-provider-tg/validators"
)

type vpnInterface struct {
}

type HCLVPNInterfaceInsideNAT struct {
	NetworkCIDR string `tf:"network_cidr"`
	LocalCIDR   string `tf:"local_cidr"`
	Description string `tf:"description"`
}

type HCLVPNInterfaceOutsideNAT struct {
	NetworkCIDR string `tf:"network_cidr"`
	LocalCIDR   string `tf:"local_cidr"`
	Description string `tf:"description"`
	ProxyARP    bool   `tf:"proxy_arp"`
}

type HCLVPNInterface struct {
	NodeID      string `tf:"node_id"`
	ClusterFQDN string `tf:"cluster_fqdn"`
	NetworkName string `tf:"network"`

	InterfaceName   string                      `tf:"interface_name"`
	Description     string                      `tf:"description"`
	InDefaultRoute  bool                        `tf:"in_default_route"`
	OutDefaultRoute bool                        `tf:"out_default_route"`
	InsideNATs      []HCLVPNInterfaceInsideNAT  `tf:"inside_nat"`
	OutsideNATs     []HCLVPNInterfaceOutsideNAT `tf:"outside_nat"`
	// Forwarding is the value in state (what the API reports). What a create
	// or update sends comes from the raw config instead (configuredBool), so
	// an unset attribute is not sent as false.
	Forwarding bool `tf:"forwarding"`
}

func (h *HCLVPNInterface) url() string {
	if h.NodeID != "" {
		return fmt.Sprintf("/v2/node/%s/vpn/%s/interface", h.NodeID, h.NetworkName)
	}
	return fmt.Sprintf("/v2/cluster/%s/vpn/%s/interface", h.ClusterFQDN, h.NetworkName)
}

func (h *HCLVPNInterface) resourceURL() string {
	return h.url() + "/" + h.InterfaceName
}

func VPNInterface() *schema.Resource {
	r := vpnInterface{}

	return &schema.Resource{
		Description: "Manage a VPN interface for a node or a cluster. Import with node/UUID/NETWORK/INTERFACE or cluster/FQDN/NETWORK/INTERFACE.",

		Importer:      &schema.ResourceImporter{StateContext: importVPN},
		ReadContext:   r.Read,
		UpdateContext: r.Update,
		DeleteContext: r.Delete,
		CreateContext: r.Create,

		Schema: map[string]*schema.Schema{
			"node_id": {
				Description:  "Node ID - required if cluster_fqdn is not specified",
				Type:         schema.TypeString,
				ValidateFunc: validation.IsUUID,
				Optional:     true,
				ForceNew:     true,
				ExactlyOneOf: []string{"node_id", "cluster_fqdn"},
			},
			"cluster_fqdn": {
				Description:  "Cluster FQDN - required if node_id is not specified",
				Type:         schema.TypeString,
				ValidateFunc: validators.IsHostname,
				Optional:     true,
				ForceNew:     true,
				ExactlyOneOf: []string{"node_id", "cluster_fqdn"},
			},
			"network": {
				Description: "Virtual network name - use the tg_virtual_network resource's exported name to help Terraform build a consistent dependency graph",
				Type:        schema.TypeString,
				Required:    true,
				ForceNew:    true,
			},
			"interface_name": {
				Description: "Interface name",
				Type:        schema.TypeString,
				Required:    true,
				ForceNew:    true,
			},
			"in_default_route": {
				Description: "Inbound traffic not matching a NAT should be allowed on this interface",
				Type:        schema.TypeBool,
				Optional:    true,
			},
			"out_default_route": {
				Description: "Outbound traffic not matching a NAT should be allowed on this interface",
				Type:        schema.TypeBool,
				Optional:    true,
			},
			"description": {
				Description: "Description",
				Type:        schema.TypeString,
				Optional:    true,
			},
			"forwarding": {
				Description: "Forward traffic between the virtual network and the networks behind this interface. " +
					"An agent applies the NATs on its `trustgrid0` interface only when this is `true` (portal: Agents > VPN > Address Translation > Enable forwarding). " +
					"Only for a node: the cluster interface API has no such setting. " +
					"It is sent only when set. Left unset, Terraform keeps whatever the API reports and plans no change for it, so removing the attribute does not turn forwarding off: set `false` for that.",
				Type:          schema.TypeBool,
				Optional:      true,
				Computed:      true,
				ConflictsWith: []string{"cluster_fqdn"},
			},
			"inside_nat": {
				Type:        schema.TypeList,
				Optional:    true,
				Description: "Inside NATs",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"network_cidr": {
							Type:         schema.TypeString,
							Required:     true,
							Description:  "Network CIDR",
							ValidateFunc: validation.IsCIDR,
						},
						"local_cidr": {
							Type:         schema.TypeString,
							Required:     true,
							Description:  "Local CIDR",
							ValidateFunc: validation.IsCIDR,
						},
						"description": {
							Description: "Description",
							Type:        schema.TypeString,
							Optional:    true,
						},
					},
				},
			},
			"outside_nat": {
				Type:        schema.TypeList,
				Optional:    true,
				Description: "Outside NATs",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"network_cidr": {
							Type:         schema.TypeString,
							Required:     true,
							Description:  "Network CIDR",
							ValidateFunc: validation.IsCIDR,
						},
						"local_cidr": {
							Type:         schema.TypeString,
							Required:     true,
							Description:  "Local CIDR",
							ValidateFunc: validation.IsCIDR,
						},
						"description": {
							Description: "Description",
							Type:        schema.TypeString,
							Optional:    true,
						},
						"proxy_arp": {
							Description: "Answer ARP on the local network for addresses in `local_cidr`. Defaults to `true`, the node default; set `false` to turn it off.",
							Type:        schema.TypeBool,
							Optional:    true,
							Default:     true,
						},
					},
				},
			},
		},
	}
}

func (h *HCLVPNInterface) toTGVPNInterface() tg.VPNInterface {
	iface := tg.VPNInterface{
		InterfaceName:   h.InterfaceName,
		Description:     h.Description,
		InDefaultRoute:  h.InDefaultRoute,
		OutDefaultRoute: h.OutDefaultRoute,
		InsideNATs:      make([]tg.VPNInterfaceNAT, 0),
		OutsideNATs:     make([]tg.VPNInterfaceNAT, 0),
	}

	for _, nat := range h.InsideNATs {
		iface.InsideNATs = append(iface.InsideNATs, tg.VPNInterfaceNAT{
			NetworkCIDR: nat.NetworkCIDR,
			LocalCIDR:   nat.LocalCIDR,
			Description: nat.Description,
		})
	}

	for _, nat := range h.OutsideNATs {
		proxyARP := nat.ProxyARP
		iface.OutsideNATs = append(iface.OutsideNATs, tg.VPNInterfaceNAT{
			NetworkCIDR: nat.NetworkCIDR,
			LocalCIDR:   nat.LocalCIDR,
			Description: nat.Description,
			ProxyARP:    &proxyARP,
		})
	}

	return iface
}

// configuredBool returns a top-level bool attribute only when the
// configuration sets it. ResourceData.Get cannot tell an unset bool from
// false, and for a computed attribute it returns the value in state.
func configuredBool(d *schema.ResourceData, key string) *bool {
	raw := d.GetRawConfig()
	if raw.IsNull() || !raw.IsKnown() || !raw.Type().IsObjectType() || !raw.Type().HasAttribute(key) {
		return nil
	}

	v := raw.GetAttr(key)
	if v.IsNull() || !v.IsKnown() || v.Type() != cty.Bool {
		return nil
	}

	b := v.True()
	return &b
}

// setForwarding records the value sent on a full interface update.
func setForwarding(d *schema.ResourceData, sent *bool) error {
	return d.Set("forwarding", sent != nil && *sent)
}

func (h *HCLVPNInterface) updateFromTGVPNInterface(vpn tg.VPNInterface) {
	h.InterfaceName = vpn.InterfaceName
	h.Description = vpn.Description
	h.Forwarding = vpn.Forwarding != nil && *vpn.Forwarding
	h.InDefaultRoute = vpn.InDefaultRoute
	h.OutDefaultRoute = vpn.OutDefaultRoute
	h.InsideNATs = make([]HCLVPNInterfaceInsideNAT, 0)
	h.OutsideNATs = make([]HCLVPNInterfaceOutsideNAT, 0)

	for _, nat := range vpn.InsideNATs {
		h.InsideNATs = append(h.InsideNATs, HCLVPNInterfaceInsideNAT{
			NetworkCIDR: nat.NetworkCIDR,
			LocalCIDR:   nat.LocalCIDR,
			Description: nat.Description,
		})
	}

	for _, nat := range vpn.OutsideNATs {
		// The node treats a missing proxyArp as true.
		proxyARP := nat.ProxyARP == nil || *nat.ProxyARP
		h.OutsideNATs = append(h.OutsideNATs, HCLVPNInterfaceOutsideNAT{
			NetworkCIDR: nat.NetworkCIDR,
			LocalCIDR:   nat.LocalCIDR,
			Description: nat.Description,
			ProxyARP:    proxyARP,
		})
	}
}

func (vn *vpnInterface) Create(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	tgc := tg.GetClient(meta)

	tf, err := hcl.DecodeResourceData[HCLVPNInterface](d)
	if err != nil {
		return diag.FromErr(err)
	}

	vpn := tf.toTGVPNInterface()
	vpn.Forwarding = configuredBool(d, "forwarding")

	if _, err := tgc.Post(ctx, tf.url(), &vpn); err != nil {
		return diag.FromErr(err)
	}

	d.SetId(tf.InterfaceName)

	// A stale list after POST must not clear the ID or trigger another POST.
	err = retry.RetryContext(ctx, 5*time.Second, func() *retry.RetryError {
		found, err := tf.refresh(ctx, d, tgc)
		if err != nil {
			return retry.NonRetryableError(err)
		}
		if !found {
			return retry.RetryableError(fmt.Errorf("created VPN interface %q is missing from readback", d.Id()))
		}
		return nil
	})
	return diag.FromErr(err)
}

func (vn *vpnInterface) Update(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	tgc := tg.GetClient(meta)

	tf, err := hcl.DecodeResourceData[HCLVPNInterface](d)
	if err != nil {
		return diag.FromErr(err)
	}

	vpn := tf.toTGVPNInterface()
	vpn.Forwarding = configuredBool(d, "forwarding")
	if vpn.Forwarding == nil && tf.Forwarding {
		// Not set in the config, but on in state. The PUT replaces the whole
		// interface, so leaving it out would turn forwarding off.
		on := true
		vpn.Forwarding = &on
	}

	if _, err := tgc.Put(ctx, tf.resourceURL(), &vpn); err != nil {
		return diag.FromErr(err)
	}

	if err := setForwarding(d, vpn.Forwarding); err != nil {
		return diag.FromErr(err)
	}

	return nil
}

func (vn *vpnInterface) Delete(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	tgc := tg.GetClient(meta)

	tf, err := hcl.DecodeResourceData[HCLVPNInterface](d)
	if err != nil {
		return diag.FromErr(err)
	}

	if err := tgc.Delete(ctx, tf.resourceURL(), nil); err != nil {
		return diag.FromErr(err)
	}

	return nil
}

func (vn *vpnInterface) Read(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	tgc := tg.GetClient(meta)

	tf, err := hcl.DecodeResourceData[HCLVPNInterface](d)
	if err != nil {
		return diag.FromErr(err)
	}

	found, err := tf.refresh(ctx, d, tgc)
	if err != nil {
		return diag.FromErr(err)
	}
	if !found {
		d.SetId("")
	}
	return nil
}

func (tf HCLVPNInterface) refresh(ctx context.Context, d *schema.ResourceData, tgc *tg.Client) (bool, error) {
	var ifaces []tg.VPNInterface
	if err := tgc.Get(ctx, tf.url(), &ifaces); err != nil {
		if errors.As(err, new(*tg.NotFoundError)) {
			return false, nil
		}
		return false, err
	}
	for _, iface := range ifaces {
		if iface.InterfaceName == tf.InterfaceName {
			tf.updateFromTGVPNInterface(iface)
			return true, hcl.EncodeResourceData(tf, d)
		}
	}
	return false, nil
}
