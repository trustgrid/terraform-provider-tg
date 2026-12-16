package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

	"github.com/trustgrid/terraform-provider-tg/hcl"
	"github.com/trustgrid/terraform-provider-tg/tg"
)

func validateNetworkTunnels(tunnels []hcl.NetworkTunnel, managed string, isCluster bool) error {
	if managed != "" && (len(tunnels) != 1 || tunnels[0].Name != managed || tunnels[0].Type != "gre") {
		return errors.New("managed_gre requires exactly one GRE tunnel with the same name")
	}
	names := make(map[string]bool, len(tunnels))
	for _, t := range tunnels {
		if names[t.Name] {
			return fmt.Errorf("tunnel names must be unique: %q", t.Name)
		}
		names[t.Name] = true
		if t.Type != "gre" {
			continue
		}
		if isCluster {
			return errors.New("GRE tunnels must be configured on member nodes")
		}
		if !validNetworkComponent(t.Name) {
			return errors.New("GRE tunnel name must be a valid import path component")
		}
		allowed := hcl.NetworkTunnel{
			Name: t.Name, Type: t.Type, Enabled: t.Enabled, IP: t.IP, Destination: t.Destination,
			MTU: t.MTU, VRF: t.VRF, IFace: t.IFace, Description: t.Description,
		}
		if t != allowed {
			return fmt.Errorf("GRE tunnel %q cannot use IPsec, WireGuard or VNet options", t.Name)
		}
		ip, err := netip.ParsePrefix(t.IP)
		if err != nil || !ip.Addr().Is4() {
			return fmt.Errorf("GRE tunnel %q requires an IPv4 ip with prefix length", t.Name)
		}
		dest, err := netip.ParseAddr(t.Destination)
		if err != nil || !dest.Is4() {
			return fmt.Errorf("GRE tunnel %q requires an IPv4 destination", t.Name)
		}
		if ip.Contains(dest) {
			return fmt.Errorf("GRE tunnel %q destination must be outside %s", t.Name, ip.Masked())
		}
		if t.MTU < 1000 || t.MTU > 10000 {
			return fmt.Errorf("GRE tunnel %q requires MTU between 1000 and 10000", t.Name)
		}
	}
	return nil
}

// Portal replaces config.network on PUT. Keep fields outside the managed
// tunnel as raw JSON, including route and tunnel properties unknown to the SDK.
type networkDocument struct {
	Config struct {
		Network map[string]json.RawMessage `json:"network"`
	} `json:"config"`
}

func managedGRE(ctx context.Context, d *schema.ResourceData, c *tg.Client, write bool) diag.Diagnostics {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	node := fmt.Sprint(d.Get("node_id"))
	name := fmt.Sprint(d.Get("managed_gre"))
	path := "/node/" + node
	var doc networkDocument
	err := c.Get(ctx, path, &doc)
	if !write && errors.As(err, new(*tg.NotFoundError)) {
		d.SetId("")
		return nil
	}
	if err != nil || doc.Config.Network == nil {
		return diag.Errorf("cannot read network configuration for %s", node)
	}
	network := doc.Config.Network
	var tunnels []json.RawMessage
	if raw, ok := network["tunnels"]; ok {
		if err := json.Unmarshal(raw, &tunnels); err != nil {
			return diag.FromErr(err)
		}
	}
	index := -1
	for i, raw := range tunnels {
		var identity struct {
			Name string `json:"name"`
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &identity); err != nil {
			return diag.FromErr(err)
		}
		if identity.Name != name {
			continue
		}
		if identity.Type != "gre" || index >= 0 {
			return diag.Errorf("tunnel name %q is ambiguous or belongs to a different type", name)
		}
		index = i
	}
	if !write {
		if index < 0 {
			d.SetId("")
			return nil
		}
		var tunnel tg.NetworkTunnel
		if err := json.Unmarshal(tunnels[index], &tunnel); err != nil {
			return diag.FromErr(err)
		}
		var tf hcl.NetworkConfig
		tf.UpdateFromTG(tg.NetworkConfig{Tunnels: []tg.NetworkTunnel{tunnel}})
		return diag.FromErr(hcl.EncodeResourceData(tf, d))
	}
	tf, err := hcl.DecodeResourceData[hcl.NetworkConfig](d)
	if err != nil {
		return diag.FromErr(err)
	}
	if err := validateNetworkTunnels(tf.Tunnels, name, false); err != nil {
		return diag.FromErr(err)
	}
	if index >= 0 && d.Id() == "" {
		return diag.Errorf("GRE tunnel %q already exists, import node/%s/gre/%s first", name, node, name)
	}
	data, err := json.Marshal(tf.Tunnels[0].ToTG())
	if err != nil {
		return diag.FromErr(err)
	}
	if index < 0 {
		tunnels = append(tunnels, data)
	} else {
		// Overlay the configured fields without discarding server metadata.
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(tunnels[index], &fields); err != nil {
			return diag.FromErr(err)
		}
		for _, key := range []string{"description", "vrf", "iface"} {
			delete(fields, key)
		}
		if err := json.Unmarshal(data, &fields); err != nil {
			return diag.FromErr(err)
		}
		tunnels[index], err = json.Marshal(fields)
		if err != nil {
			return diag.FromErr(err)
		}
	}
	network["tunnels"], err = json.Marshal(tunnels)
	if err != nil {
		return diag.FromErr(err)
	}
	if _, err = c.Put(ctx, path+"/config/network", network); err != nil {
		// The client error includes the full request, which may contain other tunnel keys.
		return diag.Errorf("failed to save GRE tunnel %q on node %s", name, node)
	}
	d.SetId("node/" + node + "/gre/" + name)
	return nil
}
