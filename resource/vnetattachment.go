package resource

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/trustgrid/terraform-provider-tg/hcl"
	"github.com/trustgrid/terraform-provider-tg/tg"
	"github.com/trustgrid/terraform-provider-tg/validators"
)

type vpnAttachment struct {
}

func VNetAttachment() *schema.Resource {
	res := VPNAttachment()
	res.Description = "Manage a VPN attachment for a node or cluster. This resource is deprecated. Use `tg_vpn_attachment` instead."
	res.DeprecationMessage = "This resource is deprecated. Use tg_vpn_attachment instead."
	return res
}

func VPNAttachment() *schema.Resource {
	r := vpnAttachment{}

	return &schema.Resource{
		Description: "Manage a VPN attachment for a node or cluster. Import with node/UUID/NETWORK or cluster/FQDN/NETWORK.",

		Importer:      &schema.ResourceImporter{StateContext: importVPN},
		ReadContext:   r.Read,
		UpdateContext: r.Update,
		DeleteContext: r.Delete,
		CreateContext: r.Create,

		Schema: map[string]*schema.Schema{
			"node_id": {
				Description:  "Node ID",
				Type:         schema.TypeString,
				ValidateFunc: validation.IsUUID,
				Optional:     true,
				ForceNew:     true,
				ExactlyOneOf: []string{"node_id", "cluster_fqdn"},
			},
			"cluster_fqdn": {
				Description:  "Cluster FQDN",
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
			"ip": {
				Description: "Management IP of a node on the virtual network. Not used for a cluster. " +
					"Leave it unset on an agent whose virtual network has an IP pool (`tg_virtual_network_ip_pool`): the API assigns the next free pool address, which is exported here. " +
					"When unset, the node's current address is kept and sent again on every update, so removing `ip` from the configuration does not clear it. " +
					"Two limits come from the API. After any update the attachment is no longer flagged as pool-assigned (the address and its pool reservation are kept, and are still released on destroy). " +
					"And changing a pool-assigned `ip` in place does not release the old address: replace the attachment for that.",
				Type:         schema.TypeString,
				Optional:     true,
				Computed:     true,
				RequiredWith: []string{"node_id"},
				ValidateFunc: validation.IsIPv4Address,
			},
			"validation_cidr": {
				Description:  "Validation CIDR",
				Type:         schema.TypeString,
				Optional:     true,
				ValidateFunc: validation.IsCIDR,
			},
		},
	}
}

func (vn *vpnAttachment) Create(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	tgc := tg.GetClient(meta)

	tf, err := hcl.DecodeResourceData[hcl.VPNAttachment](d)
	if err != nil {
		return diag.FromErr(err)
	}

	tgva := tg.VPNAttachment{
		IP:          tf.IP,
		Route:       tf.ValidationCIDR,
		NetworkName: tf.NetworkName,
	}

	reply, err := tgc.Post(ctx, tf.URL(), &tgva)
	if err != nil {
		return diag.FromErr(err)
	}

	d.SetId(tf.NetworkName)

	// With no ip in the config, an agent on a network with an IP pool is
	// assigned one, and the reply carries it. ip is computed, so it has to be
	// set here either way; a reply that does not decode leaves it empty and
	// the next refresh reads it.
	if tgva.IP == "" {
		created := tg.VPNAttachment{}
		_ = json.Unmarshal(reply, &created)
		tgva.IP = created.IP
	}
	if err := d.Set("ip", tgva.IP); err != nil {
		return diag.FromErr(err)
	}

	return nil
}

// attachmentUpdateIP returns the address an update has to send. The API's PUT
// rebuilds the attachment from the request body, so a body with no ip removes
// the node's address, and a pool-assigned one is then never released. When the
// config sets no ip this is the address in state: ip is optional and computed,
// so the planned value then equals the state value.
func attachmentUpdateIP(d *schema.ResourceData) string {
	ip, _ := d.Get("ip").(string)
	return ip
}

func (vn *vpnAttachment) Update(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	tgc := tg.GetClient(meta)

	tf, err := hcl.DecodeResourceData[hcl.VPNAttachment](d)
	if err != nil {
		return diag.FromErr(err)
	}

	tgva := tg.VPNAttachment{
		IP:          attachmentUpdateIP(d),
		Route:       tf.ValidationCIDR,
		NetworkName: tf.NetworkName,
	}

	if _, err := tgc.Put(ctx, tf.ResourceURL(), &tgva); err != nil {
		return diag.FromErr(err)
	}

	return nil
}

func (vn *vpnAttachment) Delete(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	tgc := tg.GetClient(meta)

	tf, err := hcl.DecodeResourceData[hcl.VPNAttachment](d)
	if err != nil {
		return diag.FromErr(err)
	}

	if err := tgc.Delete(ctx, tf.ResourceURL(), nil); err != nil {
		if strings.Contains(err.Error(), "Unable to find ") && strings.Contains(err.Error(), " in domain networks") {
			d.SetId("")
			return nil
		}
		return diag.FromErr(err)
	}

	return nil
}

func (vn *vpnAttachment) Read(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	tgc := tg.GetClient(meta)

	tf, err := hcl.DecodeResourceData[hcl.VPNAttachment](d)
	if err != nil {
		return diag.FromErr(err)
	}

	vnet := tg.VPNAttachment{}
	err = tgc.Get(ctx, tf.ResourceURL(), &vnet)
	var nferr *tg.NotFoundError
	switch {
	case errors.As(err, &nferr):
		d.SetId("")
		return nil
	case err != nil:
		return diag.FromErr(err)
	}

	// Match Create's computed state on import. Clusters have no management IP.
	if tf.ClusterFQDN != "" {
		vnet.IP = ""
	}
	if err := d.Set("ip", vnet.IP); err != nil {
		return diag.FromErr(err)
	}
	return diag.FromErr(d.Set("validation_cidr", vnet.Route))
}
