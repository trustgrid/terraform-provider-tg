package acctests

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/trustgrid/terraform-provider-tg/provider"
	"github.com/trustgrid/terraform-provider-tg/tg"
)

// An agent's trustgrid0 interface with an inside NAT: forwarding on
// round-trips, an update turns it off, and a config that stops setting it
// plans empty.
func TestAccVPNInterface_AgentForwarding(t *testing.T) {
	agentID := newTestAgent(t)
	networkName := newTestVNetName("agent-fwd-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum))

	tgProvider := provider.New("test")()

	resource.Test(t, resource.TestCase{
		Providers: map[string]*schema.Provider{
			"tg": tgProvider,
		},
		Steps: []resource.TestStep{
			{
				Config: agentInterfaceConfig(networkName, agentID, "forwarding = true"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("tg_vpn_interface.test", "interface_name", "trustgrid0"),
					resource.TestCheckResourceAttr("tg_vpn_interface.test", "forwarding", "true"),
					resource.TestCheckResourceAttr("tg_vpn_interface.test", "inside_nat.0.network_cidr", "10.10.251.0/24"),
					checkAgentInterfaceAPISide(tgProvider, agentID, networkName, true),
				),
			},
			{
				Config: agentInterfaceConfig(networkName, agentID, "forwarding = false"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("tg_vpn_interface.test", "forwarding", "false"),
					checkAgentInterfaceAPISide(tgProvider, agentID, networkName, false),
				),
			},
			{
				// forwarding unset, as in a config written before the attribute
				// existed: nothing to change.
				Config:   agentInterfaceConfig(networkName, agentID, ""),
				PlanOnly: true,
			},
		},
	})
}

func agentInterfaceConfig(networkName, agentID, forwarding string) string {
	return agentAttachmentConfig(networkName, agentID, "") + fmt.Sprintf(`
resource "tg_vpn_interface" "test" {
  node_id = tg_vpn_attachment.test.node_id
  network = tg_vpn_attachment.test.network

  interface_name = "trustgrid0"
  %s

  inside_nat {
    network_cidr = "10.10.251.0/24"
    local_cidr   = "192.168.50.0/24"
    description  = "agent inside NAT"
  }
}
`, forwarding)
}

func checkAgentInterfaceAPISide(provider *schema.Provider, agentID, networkName string, forwarding bool) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		client := provider.Meta().(*tg.Client)

		ifaces := make([]tg.VPNInterface, 0)
		if err := client.Get(context.Background(), fmt.Sprintf("/v2/node/%s/vpn/%s/interface", agentID, networkName), &ifaces); err != nil {
			return fmt.Errorf("error getting agent vpn interfaces: %w", err)
		}

		for _, iface := range ifaces {
			if iface.InterfaceName != "trustgrid0" {
				continue
			}

			got := iface.Forwarding != nil && *iface.Forwarding
			if got != forwarding {
				return fmt.Errorf("expected forwarding %t on trustgrid0, the API has %t", forwarding, got)
			}
			if len(iface.InsideNATs) != 1 || iface.InsideNATs[0].NetworkCIDR != "10.10.251.0/24" {
				return fmt.Errorf("unexpected inside NATs on trustgrid0: %+v", iface.InsideNATs)
			}
			return nil
		}

		return fmt.Errorf("interface trustgrid0 not found on agent %s", agentID)
	}
}
