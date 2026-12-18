package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/trustgrid/terraform-provider-tg/hcl"
	"github.com/trustgrid/terraform-provider-tg/tg"
)

// committedIPPoolDeleteError is the part of the API's 422 reply to a DELETE of
// a committed pool that survives a fix of its spelling ("Commited IP pools
// cannot be removed").
const committedIPPoolDeleteError = "IP pools cannot be removed"

const vnetIPPoolDescription = `Manage an IP pool on a virtual network. An agent attached to the network with no ` + "`ip`" + ` (see ` + "`tg_vpn_attachment`" + `) is assigned the next free address from a committed pool.

Create stages the pool and commits the virtual network's pending changes, as ` + "`tg_virtual_network_route`" + ` does.

**The API cannot change or delete a committed pool.** That shapes this resource:

- ` + "`network`" + ` and ` + "`cidr`" + ` force a new pool. The old pool is not removed (see below), so the network ends up with both.
- ` + "`description`" + ` is fixed at creation: a change is rejected at plan time, because a replacement could only add a second pool on the same CIDR.
- Destroying the resource removes it from the Terraform state and returns a warning. The pool itself stays on the virtual network until the network is deleted. Only a pool that was staged but never committed is really deleted.

**Destroy order.** Terraform destroys in reverse dependency order: attachments that ` + "`depends_on`" + ` the pool first (which releases their pool addresses), then the pool (state only, with the warning above), then the ` + "`tg_virtual_network`" + `. None of those steps depends on the pool being gone, so a ` + "`terraform destroy`" + ` of a network, its pool and its attachments completes.

The API keys a pool by its virtual network's *name*. A new virtual network that reuses the name of a deleted one gets the deleted network's pools back, so use a new network name to start from a clean set of pools.`

type vnetIPPool struct {
}

func VNetIPPool() *schema.Resource {
	r := vnetIPPool{}

	return &schema.Resource{
		Description: vnetIPPoolDescription,

		ReadContext:   r.Read,
		UpdateContext: r.Update,
		DeleteContext: r.Delete,
		CreateContext: r.Create,
		CustomizeDiff: vnetIPPoolDiff,

		Importer: &schema.ResourceImporter{
			StateContext: vnetIPPoolImport,
		},

		Schema: map[string]*schema.Schema{
			"uid": {
				Description: "Unique identifier of the IP pool",
				Type:        schema.TypeString,
				Computed:    true,
			},
			"network": {
				Description: "Virtual network name - use the tg_virtual_network resource's exported name to help Terraform build a consistent dependency graph",
				Type:        schema.TypeString,
				Required:    true,
				ForceNew:    true,
			},
			"cidr": {
				Description:  "IPv4 network CIDR that addresses are assigned from, e.g. `10.20.0.0/24`. Changing it adds a new pool; the old one stays on the virtual network.",
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validateIPPoolCIDR,
			},
			"description": {
				Description: "Description. Fixed at creation: the API has no update for IP pools.",
				Type:        schema.TypeString,
				Optional:    true,
			},
		},
	}
}

// validateIPPoolCIDR applies the API's own rules (IPPool.validate): an IPv4
// CIDR written as its network address, and not 0.0.0.0/0.
func validateIPPoolCIDR(i any, k string) ([]string, []error) {
	v, ok := i.(string)
	if !ok {
		return nil, []error{fmt.Errorf("expected %s to be a string", k)}
	}

	ip, ipnet, err := net.ParseCIDR(v)
	switch {
	case err != nil:
		return nil, []error{fmt.Errorf("expected %s to be an IPv4 CIDR, got %q: %w", k, v, err)}
	case ip.To4() == nil:
		return nil, []error{fmt.Errorf("expected %s to be an IPv4 CIDR, got %q", k, v)}
	case ipnet.String() != v:
		return nil, []error{fmt.Errorf("expected %s to be a network CIDR, got %q - did you mean %s?", k, v, ipnet.String())}
	case v == "0.0.0.0/0":
		return nil, []error{fmt.Errorf("%s cannot be 0.0.0.0/0", k)}
	}

	return nil, nil
}

// vnetIPPoolDiff rejects an in-place description change. The API has no
// update, and a replacement cannot delete the committed pool, so it would
// leave two pools on one CIDR.
func vnetIPPoolDiff(_ context.Context, d *schema.ResourceDiff, _ any) error {
	if d.Id() == "" || d.HasChange("network") || d.HasChange("cidr") {
		return nil
	}

	if d.HasChange("description") {
		old, _ := d.GetChange("description")
		return fmt.Errorf("description of IP pool %s cannot be changed from %q: the Trustgrid API has no update for IP pools and cannot delete a committed one. Keep the description, or replace the virtual network. If it was changed outside Terraform, take the pool out of state (terraform state rm) and import it again", d.Id(), old)
	}

	return nil
}

func vnetIPPoolImport(_ context.Context, d *schema.ResourceData, _ any) ([]*schema.ResourceData, error) {
	network, uid, ok := strings.Cut(d.Id(), "/")
	if !ok || network == "" || uid == "" {
		return nil, fmt.Errorf("invalid import ID %q - expected <network>/<uid>", d.Id())
	}

	d.SetId(uid)
	if err := d.Set("network", network); err != nil {
		return nil, err
	}
	if err := d.Set("uid", uid); err != nil {
		return nil, err
	}

	return []*schema.ResourceData{d}, nil
}

func vnetIPPoolURL(tgc *tg.Client, network string) string {
	return "/v2/domain/" + tgc.Domain + "/network/" + network + "/ip-pool"
}

func isCommittedIPPoolError(err error) bool {
	return err != nil && strings.Contains(err.Error(), committedIPPoolDeleteError)
}

func (vn *vnetIPPool) Create(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	tgc := tg.GetClient(meta)

	pool, err := hcl.DecodeResourceData[tg.VNetIPPool](d)
	if err != nil {
		return diag.FromErr(err)
	}

	tgc.Lock.Lock()
	defer tgc.Lock.Unlock()

	url := vnetIPPoolURL(tgc, pool.NetworkName)

	reply, err := tgc.Post(ctx, url, &pool)
	if err != nil {
		return diag.FromErr(err)
	}

	created := tg.VNetIPPool{}
	if err := json.Unmarshal(reply, &created); err != nil {
		return diag.FromErr(fmt.Errorf("error decoding IP pool reply: %w", err))
	}
	if created.UID == "" {
		return diag.Errorf("the API returned no uid for the new IP pool on %s", pool.NetworkName)
	}

	if err := vnetCommit(ctx, tgc, pool.NetworkName); err != nil {
		// A pool that is still staged can be deleted. Do that, so a retry does
		// not stack a second pool on the same CIDR.
		if derr := tgc.Delete(ctx, url+"/"+created.UID, nil); derr != nil {
			tflog.Warn(ctx, "could not remove the staged IP pool after a failed commit", map[string]any{"uid": created.UID, "error": derr.Error()})
			d.SetId(created.UID)
		}
		return diag.FromErr(err)
	}

	d.SetId(created.UID)
	if err := d.Set("uid", created.UID); err != nil {
		return diag.FromErr(err)
	}

	return nil
}

// Update is never reached with a change: network and cidr are ForceNew and
// vnetIPPoolDiff rejects a new description. It exists because the SDK wants
// an update for a resource with an attribute that is not ForceNew.
func (vn *vnetIPPool) Update(_ context.Context, d *schema.ResourceData, _ any) diag.Diagnostics {
	if d.HasChange("description") {
		return diag.Errorf("IP pool %s cannot be updated: the Trustgrid API has no update for IP pools", d.Id())
	}
	return nil
}

func (vn *vnetIPPool) Delete(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	tgc := tg.GetClient(meta)

	pool, err := hcl.DecodeResourceData[tg.VNetIPPool](d)
	if err != nil {
		return diag.FromErr(err)
	}

	tgc.Lock.Lock()
	defer tgc.Lock.Unlock()

	err = tgc.Delete(ctx, vnetIPPoolURL(tgc, pool.NetworkName)+"/"+d.Id(), nil)
	switch {
	case isCommittedIPPoolError(err):
		// Returning without an error drops the resource from state.
		return diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  "IP pool removed from the Terraform state only",
			Detail: fmt.Sprintf("IP pool %s (%s) on virtual network %s is committed, and the Trustgrid API cannot delete a committed IP pool. "+
				"It is no longer managed by Terraform, and it is removed with its virtual network: it stays in place until that network is deleted.",
				d.Id(), pool.CIDR, pool.NetworkName),
		}}
	case err != nil:
		return diag.FromErr(err)
	}

	// The pool was still staged; commit its removal.
	if err := vnetCommit(ctx, tgc, pool.NetworkName); err != nil {
		return diag.FromErr(err)
	}

	return nil
}

func (vn *vnetIPPool) Read(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	tgc := tg.GetClient(meta)

	tf, err := hcl.DecodeResourceData[tg.VNetIPPool](d)
	if err != nil {
		return diag.FromErr(err)
	}

	pool := tg.VNetIPPool{}
	err = tgc.Get(ctx, vnetIPPoolURL(tgc, tf.NetworkName)+"/"+d.Id(), &pool)
	var nferr *tg.NotFoundError
	switch {
	case errors.As(err, &nferr):
		d.SetId("")
		return nil
	case err != nil:
		return diag.FromErr(err)
	}

	// A staged delete still returns the pool, marked as going away.
	if pool.ChangeType == "remove" || pool.ChangeType == "absent" {
		d.SetId("")
		return nil
	}

	pool.UID = d.Id()
	pool.NetworkName = tf.NetworkName
	if err := hcl.EncodeResourceData(pool, d); err != nil {
		return diag.FromErr(err)
	}

	return nil
}
