package resource

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/trustgrid/terraform-provider-tg/hcl"
	"github.com/trustgrid/terraform-provider-tg/tg"
	"github.com/trustgrid/terraform-provider-tg/validators"
)

type network struct{}

func validateNetworkConfigDiff(_ context.Context, d *schema.ResourceDiff, _ any) error {
	if old, next := d.GetChange("managed_gre"); old != "" && next == "" && d.Id() != "" {
		return errors.New("cannot remove managed_gre in place: import the complete network into a matching full configuration to change ownership")
	}
	tf, err := hcl.DecodeResourceDiff[hcl.NetworkConfig](d)
	if err != nil {
		return err
	}

	_, isCluster := d.GetOk("cluster_fqdn")

	if d.NewValueKnown("managed_gre") && networkTunnelsKnown(d, len(tf.Tunnels)) {
		if err := validateNetworkTunnels(tf.Tunnels, fmt.Sprint(d.Get("managed_gre")), isCluster); err != nil {
			return err
		}
	}
	return validateNetworkConfigInterfaces(tf.Interfaces, isCluster)
}

// A known list length does not mean Terraform has resolved each endpoint.
// Both write paths validate the resolved tunnel again before sending it.
func networkTunnelsKnown(d *schema.ResourceDiff, count int) bool {
	if !d.NewValueKnown("tunnel") {
		return false
	}
	for i := range count {
		for _, key := range []string{"name", "type", "ip", "destination", "mtu"} {
			if !d.NewValueKnown(fmt.Sprintf("tunnel.%d.%s", i, key)) {
				return false
			}
		}
	}
	return true
}

func validateNetworkConfigInterfaces(interfaces []hcl.NetworkInterface, isCluster bool) error {
	if !isCluster {
		return nil
	}

	for i, iface := range interfaces {
		if !iface.DHCP {
			continue
		}

		nic := iface.NIC
		if nic == "" {
			nic = fmt.Sprintf("index %d", i)
		}

		return fmt.Errorf("interface %q cannot set dhcp = true when cluster_fqdn is set; cluster interfaces only allow nic, cluster_ip, route, cloud_route, and cluster_route_tables", nic)
	}

	return nil
}

func NetworkConfig() *schema.Resource {
	n := network{}

	return &schema.Resource{
		Description: "Manage the complete network configuration or use managed_gre for one node tunnel. Import with node/UUID, cluster/FQDN or node/UUID/gre/NAME. Destroy releases ownership and leaves the network in place.",
		Importer:    &schema.ResourceImporter{StateContext: importNetworkConfig},

		CreateContext: n.Create,
		ReadContext:   n.Read,
		UpdateContext: n.Update,
		DeleteContext: n.Delete,
		CustomizeDiff: validateNetworkConfigDiff,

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
			"managed_gre": {
				Type:          schema.TypeString,
				Optional:      true,
				ForceNew:      true,
				ConflictsWith: []string{"cluster_fqdn", "interface", "vrf", "dark_mode", "forwarding"},
				ValidateFunc:  validation.StringIsNotWhiteSpace,
				Description:   "Manage only the named GRE tunnel on this node. Supply one matching tunnel block. Other network settings are preserved. Use a single network configuration owner per node.",
			},
			"dark_mode": {
				Description: "Dark mode",
				Type:        schema.TypeBool,
				Optional:    true,
			},
			"forwarding": {
				Description: "Forwarding",
				Type:        schema.TypeBool,
				Optional:    true,
			},
			"vrf": {
				Type:        schema.TypeList,
				Optional:    true,
				Description: "VRFs",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"name": {
							Type:        schema.TypeString,
							Required:    true,
							Description: "VRF name",
						},
						"forwarding": {
							Type:        schema.TypeBool,
							Optional:    true,
							Description: "Enable forwarding",
						},
						"acl": {
							Description: "ACLs",
							Type:        schema.TypeList,
							Optional:    true,
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									"action": {
										Description:  "Action",
										Type:         schema.TypeString,
										Required:     true,
										ValidateFunc: validation.StringInSlice([]string{"allow", "drop", "reject"}, false),
									},
									"description": {
										Description: "Description",
										Type:        schema.TypeString,
										Optional:    true,
									},
									"protocol": {
										Description:  "Protocol",
										Type:         schema.TypeString,
										Required:     true,
										ValidateFunc: validation.StringInSlice([]string{"any", "icmp", "tcp", "udp"}, false),
									},
									"source": {
										Description:  "Source",
										Type:         schema.TypeString,
										Required:     true,
										ValidateFunc: validation.IsCIDR,
									},
									"dest": {
										Description:  "Destination",
										Type:         schema.TypeString,
										Required:     true,
										ValidateFunc: validation.IsCIDR,
									},
									"line": {
										Description:  "Line",
										Type:         schema.TypeInt,
										Optional:     true,
										ValidateFunc: validation.IntBetween(1, 32768),
									},
								},
							},
						},
						"route": {
							Description: "Routes",
							Type:        schema.TypeList,
							Optional:    true,
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									"dev": {
										Description: "Dev",
										Type:        schema.TypeString,
										Required:    true,
									},
									"description": {
										Description: "Description",
										Type:        schema.TypeString,
										Optional:    true,
									},
									"dest": {
										Description:  "Destination",
										Type:         schema.TypeString,
										Required:     true,
										ValidateFunc: validation.IsCIDR,
									},
									"metric": {
										Description:  "Metric",
										Type:         schema.TypeInt,
										Optional:     true,
										ValidateFunc: validation.IntBetween(1, 200),
									},
								},
							},
						},
						"nat": {
							Description: "NATs",
							Type:        schema.TypeList,
							Optional:    true,
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									"description": {
										Description: "Description",
										Type:        schema.TypeString,
										Optional:    true,
									},
									"source": {
										Description:  "Source",
										Type:         schema.TypeString,
										Optional:     true,
										ValidateFunc: validation.IsCIDR,
									},
									"dest": {
										Description:  "Destination",
										Type:         schema.TypeString,
										Optional:     true,
										ValidateFunc: validation.IsCIDR,
									},
									"to_source": {
										Description:  "To Source",
										Type:         schema.TypeString,
										Optional:     true,
										ValidateFunc: validation.IsCIDR,
									},
									"to_dest": {
										Description:  "To Dest",
										Type:         schema.TypeString,
										Optional:     true,
										ValidateFunc: validation.IsCIDR,
									},
									"masquerade": {
										Description: "Masquerade",
										Type:        schema.TypeBool,
										Optional:    true,
									},
								},
							},
						},
						"rule": {
							Description: "Rules",
							Type:        schema.TypeList,
							Optional:    true,
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									"protocol": {
										Description:  "Protocol",
										Type:         schema.TypeString,
										Required:     true,
										ValidateFunc: validation.StringInSlice([]string{"any", "icmp", "tcp", "udp"}, false),
									},
									"line": {
										Description:  "Line",
										Type:         schema.TypeInt,
										Optional:     true,
										ValidateFunc: validation.IntBetween(1, 32768),
									},
									"description": {
										Description: "Description",
										Type:        schema.TypeString,
										Optional:    true,
									},
									"source": {
										Description:  "Source",
										Type:         schema.TypeString,
										Required:     true,
										ValidateFunc: validation.IsCIDR,
									},
									"dest": {
										Description:  "Destination",
										Type:         schema.TypeString,
										Required:     true,
										ValidateFunc: validation.IsCIDR,
									},
									"vrf": {
										Description: "VRF",
										Type:        schema.TypeString,
										Optional:    true,
									},
									"in": {
										Description: "Input interface to match",
										Type:        schema.TypeString,
										Optional:    true,
									},
									"iface": {
										Description: "Output interface for `forward` rules",
										Type:        schema.TypeString,
										Optional:    true,
									},
									"snat": {
										Description: "Source-NAT matching traffic to the output interface's address",
										Type:        schema.TypeBool,
										Optional:    true,
									},
									"ports": {
										Description: "Port or port range to match, like 443 or 3478-3479. Only applicable for protocols tcp and udp.",
										Type:        schema.TypeString,
										Optional:    true,
									},
									"dnat": {
										Description: "Destination-NAT target for `dnat` rules",
										Type:        schema.TypeString,
										Optional:    true,
									},
									"action": {
										Description:  "Action",
										Type:         schema.TypeString,
										Optional:     true,
										ValidateFunc: validation.StringInSlice([]string{"accept", "drop", "reject", "forward", "dnat"}, false),
									},
								},
							},
						},
					},
				},
			},
			"interface": {
				Type:        schema.TypeList,
				Optional:    true,
				Description: "Network interfaces",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"nic": {
							Type:        schema.TypeString,
							Required:    true,
							Description: "NIC name",
						},
						"cluster_ip": {
							Type:          schema.TypeString,
							Optional:      true,
							Description:   "Cluster IP",
							ValidateFunc:  validation.IsIPv4Address,
							ConflictsWith: []string{"node_id"},
						},
						"vrf": {
							Type:        schema.TypeString,
							Optional:    true,
							Description: "VRF",
						},
						"route": {
							Description: "Interface routes",
							Type:        schema.TypeList,
							Optional:    true,
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									"route": {
										Description:  "Destination CIDR",
										Type:         schema.TypeString,
										Required:     true,
										ValidateFunc: validation.IsCIDR,
									},
									"next_hop": {
										Description:  "Next Hop",
										Type:         schema.TypeString,
										Optional:     true,
										ValidateFunc: validation.IsIPv4Address,
									},
									"description": {
										Description: "Description",
										Type:        schema.TypeString,
										Optional:    true,
									},
								},
							},
						},
						"subinterface": {
							Description: "VLAN interfaces",
							Type:        schema.TypeList,
							Optional:    true,
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									"vlan_id": {
										Description:  "VLAN ID",
										Type:         schema.TypeInt,
										Required:     true,
										ValidateFunc: validation.IntBetween(0, 4095),
									},
									"ip": {
										Description:  "IP CIDR",
										Type:         schema.TypeString,
										ValidateFunc: validation.IsCIDR,
										Required:     true,
									},
									"vrf": {
										Type:        schema.TypeString,
										Optional:    true,
										Description: "VRF",
									},
									"additional_ips": {
										Description: "Additional IP CIDRs",
										Type:        schema.TypeList,
										Optional:    true,
										Elem: &schema.Schema{
											Type:         schema.TypeString,
											ValidateFunc: validation.IsCIDR,
										},
									},
									"route": {
										Description: "VLAN routes",
										Type:        schema.TypeList,
										Optional:    true,
										Elem: &schema.Resource{
											Schema: map[string]*schema.Schema{
												"route": {
													Description:  "Destination CIDR",
													Type:         schema.TypeString,
													Required:     true,
													ValidateFunc: validation.IsCIDR,
												},
												"next": {
													Description:  "Next IP",
													Type:         schema.TypeString,
													Optional:     true,
													ValidateFunc: validation.IsIPv4Address,
												},
												"description": {
													Description: "Description",
													Type:        schema.TypeString,
													Optional:    true,
												},
											},
										},
									},
									"description": {
										Description: "Description",
										Type:        schema.TypeString,
										Optional:    true,
									},
								},
							},
						},
						"cloud_route": {
							Description: "Cluster interface routes - these will update AWS/Azure VPC route tables",
							Type:        schema.TypeList,
							Optional:    true,
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									"route": {
										Description:  "Destination CIDR",
										Type:         schema.TypeString,
										Required:     true,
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
						"cluster_route_tables": {
							Description: "Cluster route tables - should be a list of either AWS or Azure route table IDs",
							Type:        schema.TypeList,
							Optional:    true,
							Elem: &schema.Schema{
								Type: schema.TypeString,
							},
						},
						"dhcp": {
							Description: "Enable DHCP. Only applicable to WAN interfaces.",
							Type:        schema.TypeBool,
							Optional:    true,
						},
						"gateway": {
							Description:  "Gateway IP address",
							Type:         schema.TypeString,
							Optional:     true,
							ValidateFunc: validation.IsIPv4Address,
						},
						"ip": {
							Description:   "IP address",
							Type:          schema.TypeString,
							Optional:      true,
							ValidateFunc:  validation.IsCIDR,
							ConflictsWith: []string{"cluster_fqdn"},
						},
						"mode": {
							Description:  "Auto Negotiation mode. Valid values are \"auto\" and \"manual\". When set to \"manual\", speed and duplex must also be provided.",
							Type:         schema.TypeString,
							Optional:     true,
							ValidateFunc: validation.StringInSlice([]string{"auto", "manual"}, false),
						},
						"duplex": {
							Description:  "Interface duplex (full or half). Must be provided alongside mode.",
							Type:         schema.TypeString,
							Optional:     true,
							ValidateFunc: validation.StringInSlice([]string{"full", "half"}, false),
						},
						"speed": {
							Description:  "Interface speed in Mbps. Valid values are 10, 100, 1000, 2500, 5000, 10000. Must be provided alongside mode.",
							Type:         schema.TypeInt,
							Optional:     true,
							ValidateFunc: validation.IntInSlice([]int{10, 100, 1000, 2500, 5000, 10000}),
						},
						"mtu": {
							Description: "Interface MTU",
							Type:        schema.TypeInt,
							Optional:    true,
						},
						"dns": {
							Description: "DNS servers",
							Type:        schema.TypeList,
							Optional:    true,
							Elem: &schema.Schema{
								Type:         schema.TypeString,
								ValidateFunc: validation.IsIPv4Address,
							},
						},
					},
				},
			},
			"tunnel": {
				Type:        schema.TypeList,
				Optional:    true,
				Description: "Network tunnels",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"enabled": {
							Type:        schema.TypeBool,
							Required:    true,
							Description: "Enable the tunnel",
						},
						"name": {
							Type:        schema.TypeString,
							Required:    true,
							Description: "Tunnel name",
						},
						"ike": {
							Type:         schema.TypeInt,
							Optional:     true,
							Description:  "IKE",
							ValidateFunc: validation.IntInSlice([]int{1, 2}),
						},
						"ike_cipher": {
							Type:         schema.TypeString,
							Optional:     true,
							Description:  "IKE Cipher",
							ValidateFunc: validation.StringInSlice([]string{"aes128-sha1", "aes128-sha256", "aes256-sha1", "aes256-sha256"}, false),
						},
						"ike_group": {
							Type:         schema.TypeInt,
							Optional:     true,
							Description:  "IKE Group",
							ValidateFunc: validation.IntInSlice([]int{2, 5, 14, 15, 16}),
						},
						"rekey_interval": {
							Type:        schema.TypeInt,
							Optional:    true,
							Description: "Rekey Interval",
						},
						"ip": {
							Type:         schema.TypeString,
							Optional:     true,
							Description:  "IP",
							ValidateFunc: validation.IsCIDR,
						},
						"destination": {
							Type:         schema.TypeString,
							Optional:     true,
							Description:  "Destination",
							ValidateFunc: validation.IsIPv4Address,
						},
						"ipsec_cipher": {
							Type:         schema.TypeString,
							Optional:     true,
							Description:  "IPSec Cipher",
							ValidateFunc: validation.StringInSlice([]string{"aes128-sha1", "aes128-sha256", "aes256-sha1", "aes256-sha256"}, false),
						},
						"public_key": {
							Type:        schema.TypeString,
							Optional:    true,
							Description: "WireGuard peer public key (wireguard tunnels)",
						},
						"preshared_key": {
							Type:        schema.TypeString,
							Optional:    true,
							Sensitive:   true,
							Description: "Optional WireGuard preshared key (wireguard tunnels)",
						},
						"psk": {
							Type:        schema.TypeString,
							Optional:    true,
							Description: "PSK",
							Sensitive:   true,
						},
						"vrf": {
							Type:        schema.TypeString,
							Optional:    true,
							Description: "VRF",
						},
						"type": {
							Type:         schema.TypeString,
							Required:     true,
							Description:  "Tunnel type (ipsec, vnet, wireguard or gre). Configure GRE on each member node. Its IPv4 destination must be outside the local tunnel CIDR. Tunnel names must be unique per device.",
							ValidateFunc: validation.StringInSlice([]string{"ipsec", "vnet", "wireguard", "gre"}, false),
						},
						"mtu": {
							Type:        schema.TypeInt,
							Required:    true,
							Description: "MTU",
						},
						"network_id": {
							Type:        schema.TypeInt,
							Optional:    true,
							Description: "Network ID",
						},
						"local_id": {
							Type:        schema.TypeString,
							Optional:    true,
							Description: "Local ID",
						},
						"remote_id": {
							Type:        schema.TypeString,
							Optional:    true,
							Description: "Remote ID",
						},
						"dpd_retries": {
							Type:        schema.TypeInt,
							Optional:    true,
							Description: "DPD Retries",
						},
						"dpd_interval": {
							Type:        schema.TypeInt,
							Optional:    true,
							Description: "DPD Interval",
						},
						"iface": {
							Type:        schema.TypeString,
							Optional:    true,
							Description: "Interface",
						},
						"pfs": {
							Type:         schema.TypeInt,
							Optional:     true,
							Description:  "PFS",
							ValidateFunc: validation.IntInSlice([]int{0, 2, 5, 14, 15, 16}),
						},
						"remote_subnet": {
							Type:         schema.TypeString,
							Optional:     true,
							Description:  "Interesting traffic remote subnet",
							ValidateFunc: validation.IsCIDR,
						},
						"local_subnet": {
							Type:         schema.TypeString,
							Optional:     true,
							Description:  "Interesting traffic local subnet",
							ValidateFunc: validation.IsCIDR,
						},
						"replay_window": {
							Type:         schema.TypeInt,
							Optional:     true,
							Description:  "Replay Window",
							ValidateFunc: validation.IntInSlice([]int{32, 64, 128, 256, 512, 1024, 2048, 4096, 8192}),
						},
						"description": {
							Type:        schema.TypeString,
							Optional:    true,
							Description: "Description",
						},
					},
				},
			},
		},
	}
}

func (nr *network) decodeTFConfig(_ context.Context, d *schema.ResourceData) (tg.NetworkConfig, error) {
	tf, err := hcl.DecodeResourceData[hcl.NetworkConfig](d)
	if err != nil {
		return tg.NetworkConfig{}, err
	}

	_, isCluster := nr.endpoint(d)
	if err := validateNetworkTunnels(tf.Tunnels, "", isCluster); err != nil {
		return tg.NetworkConfig{}, err
	}
	return tf.ToTG(), nil
}

func (nr *network) endpoint(d *schema.ResourceData) (string, bool) {
	nodeid, ok := d.GetOk("node_id")
	isCluster := false
	if !ok || nodeid == "" {
		id, ok := d.Get("cluster_fqdn").(string)
		if !ok {
			panic("network resource: no node_id and no cluster_fqdn")
		}
		isCluster = true
		return id, isCluster
	}
	id, ok := nodeid.(string)
	if !ok {
		panic("node_id must be a string")
	}
	return id, isCluster
}

func (nr *network) Create(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	tgc := tg.GetClient(meta)
	if _, ok := d.GetOk("managed_gre"); ok {
		return managedGRE(ctx, d, tgc, true)
	}
	tgc.Lock.Lock()
	defer tgc.Lock.Unlock()
	nc, err := nr.decodeTFConfig(ctx, d)
	if err != nil {
		return diag.FromErr(err)
	}

	id, isCluster := nr.endpoint(d)

	parent := "node"
	if isCluster {
		parent = "cluster"
	}
	// Client errors can contain the full network document, including tunnel keys.
	if _, err = tgc.Put(ctx, fmt.Sprintf("/%s/%s/config/network", parent, id), &nc); err != nil {
		return diag.Errorf("cannot save network configuration for %s %s", parent, id)
	}

	d.SetId(id)

	return nil
}

func (nr *network) Read(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	tgc := tg.GetClient(meta)
	if _, ok := d.GetOk("managed_gre"); ok {
		return managedGRE(ctx, d, tgc, false)
	}

	id, isCluster := nr.endpoint(d)

	tf, err := hcl.DecodeResourceData[hcl.NetworkConfig](d)
	if err != nil {
		return diag.FromErr(err)
	}

	if isCluster {
		n := tg.Cluster{}
		err := tgc.Get(ctx, "/cluster/"+id, &n)
		var nferr *tg.NotFoundError
		switch {
		case errors.As(err, &nferr):
			d.SetId("")
			return nil
		case err != nil:
			return diag.Errorf("cannot read network configuration for cluster %s", id)
		}

		if n.Config.Network != nil {
			tf.UpdateFromTG(*n.Config.Network)
		} else {
			tf.UpdateFromTG(tg.NetworkConfig{})
		}
	} else {
		n := tg.Node{}
		err := tgc.Get(ctx, "/node/"+id, &n)
		var nferr *tg.NotFoundError
		switch {
		case errors.As(err, &nferr):
			d.SetId("")
			return nil
		case err != nil:
			return diag.Errorf("cannot read network configuration for node %s", id)
		}

		tf.UpdateFromTG(n.Config.Network)
	}

	if err := hcl.EncodeResourceData(tf, d); err != nil {
		return diag.FromErr(err)
	}

	return nil
}

func (nr *network) Update(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	return nr.Create(ctx, d, meta)
}

func (nr *network) Delete(_ context.Context, _ *schema.ResourceData, _ any) diag.Diagnostics {
	// Noop

	return nil
}
