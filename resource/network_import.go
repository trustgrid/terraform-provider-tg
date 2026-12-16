package resource

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"

	"github.com/trustgrid/terraform-provider-tg/validators"
)

func validNetworkComponent(part string) bool {
	return strings.TrimSpace(part) != "" && part != "." && part != ".." && !strings.ContainsAny(part, "/?#%\\\r\n")
}

// Network objects use a node UUID or cluster FQDN as their parent.
// Validate every component before using it in an API path.
func networkImportParent(d *schema.ResourceData, parts []string) error {
	for _, part := range parts {
		if !validNetworkComponent(part) {
			return fmt.Errorf("invalid network import component %q", part)
		}
	}
	switch parts[0] {
	case "node":
		if _, errs := validation.IsUUID(parts[1], "node_id"); len(errs) > 0 {
			return errs[0]
		}
		return d.Set("node_id", parts[1])
	case "cluster":
		if _, errs := validators.IsHostname(parts[1], "cluster_fqdn"); len(errs) > 0 {
			return errs[0]
		}
		return d.Set("cluster_fqdn", parts[1])
	default:
		return fmt.Errorf("network import must start with node/ or cluster/")
	}
}

func importNetworkConfig(_ context.Context, d *schema.ResourceData, _ any) ([]*schema.ResourceData, error) {
	parts := strings.Split(d.Id(), "/")
	scoped := len(parts) == 4 && parts[0] == "node" && parts[2] == "gre"
	if len(parts) != 2 && !scoped {
		return nil, fmt.Errorf("expected node/UUID, cluster/FQDN or node/UUID/gre/NAME")
	}
	if err := networkImportParent(d, parts); err != nil {
		return nil, err
	}
	if scoped {
		if err := d.Set("managed_gre", parts[3]); err != nil {
			return nil, err
		}
	} else {
		d.SetId(parts[1])
	}
	return []*schema.ResourceData{d}, nil
}

func importVPN(_ context.Context, d *schema.ResourceData, _ any) ([]*schema.ResourceData, error) {
	parts := strings.Split(d.Id(), "/")
	iface := d.Get("interface_name") != nil
	if (iface && len(parts) != 4) || (!iface && len(parts) != 3) {
		return nil, fmt.Errorf("expected node/UUID/NETWORK or cluster/FQDN/NETWORK, with /INTERFACE for a VPN interface")
	}
	if err := networkImportParent(d, parts); err != nil {
		return nil, err
	}
	if err := d.Set("network", parts[2]); err != nil {
		return nil, err
	}
	if iface {
		if err := d.Set("interface_name", parts[3]); err != nil {
			return nil, err
		}
	}
	d.SetId(parts[len(parts)-1])
	return []*schema.ResourceData{d}, nil
}
