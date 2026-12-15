package acctests

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/trustgrid/terraform-provider-tg/provider"
	"github.com/trustgrid/terraform-provider-tg/tg"
)

// An agent attached with no ip to a network with a committed IP pool gets an
// address from the pool. The address is in state (and usable by an output),
// a second plan is empty, and changing validation_cidr keeps the address.
func TestAccVPNAttachment_AgentPoolIP(t *testing.T) {
	agentID := newTestAgent(t)
	networkName := newTestVNetName("agent-ip-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum))

	tgProvider := provider.New("test")()

	var assigned string

	resource.Test(t, resource.TestCase{
		Providers: map[string]*schema.Provider{
			"tg": tgProvider,
		},
		Steps: []resource.TestStep{
			{
				Config: agentAttachmentConfig(networkName, agentID, ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("tg_vpn_attachment.test", "node_id", agentID),
					resource.TestMatchResourceAttr("tg_vpn_attachment.test", "ip", regexp.MustCompile(`^10\.10\.250\.\d+$`)),
					resource.TestMatchOutput("agent_ip", regexp.MustCompile(`^10\.10\.250\.\d+$`)),
					checkAgentAttachmentAPISide(tgProvider, agentID, networkName, func(state string, api tg.VPNAttachment) error {
						if api.IP != state {
							return fmt.Errorf("state has ip %q, the API has %q", state, api.IP)
						}
						assigned = state
						return nil
					}),
				),
			},
			{
				// The config still sets no ip: the assigned address is not a diff.
				Config:   agentAttachmentConfig(networkName, agentID, ""),
				PlanOnly: true,
			},
			{
				Config: agentAttachmentConfig(networkName, agentID, "10.10.250.0/24"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("tg_vpn_attachment.test", "validation_cidr", "10.10.250.0/24"),
					checkAgentAttachmentAPISide(tgProvider, agentID, networkName, func(state string, api tg.VPNAttachment) error {
						if state != assigned || api.IP != assigned {
							return fmt.Errorf("the update changed the address: assigned %q, state %q, API %q", assigned, state, api.IP)
						}
						if api.Route != "10.10.250.0/24" {
							return fmt.Errorf("expected validation cidr 10.10.250.0/24, the API has %q", api.Route)
						}
						return nil
					}),
				),
			},
		},
	})
}

// agentAttachmentConfig is a virtual network with an IP pool and an agent
// attached to it with no ip.
func agentAttachmentConfig(networkName, agentID, validationCIDR string) string {
	route := ""
	if validationCIDR != "" {
		route = fmt.Sprintf("validation_cidr = %q", validationCIDR)
	}

	return fmt.Sprintf(`
resource "tg_virtual_network" "test" {
  name         = %q
  network_cidr = "10.10.0.0/16"
  description  = "Test Virtual Network"
  no_nat       = true
}

resource "tg_virtual_network_ip_pool" "test" {
  network     = tg_virtual_network.test.name
  cidr        = "10.10.250.0/24"
  description = "Test IP Pool"
}

resource "tg_vpn_attachment" "test" {
  node_id = %q
  network = tg_virtual_network.test.name
  %s

  depends_on = [tg_virtual_network_ip_pool.test]
}

output "agent_ip" {
  value = tg_vpn_attachment.test.ip
}
`, networkName, agentID, route)
}

func checkAgentAttachmentAPISide(provider *schema.Provider, agentID, networkName string, check func(stateIP string, api tg.VPNAttachment) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client := provider.Meta().(*tg.Client)
		resourceState, ok := s.RootModule().Resources["tg_vpn_attachment.test"]
		if !ok {
			return fmt.Errorf("attachment resource not found in state")
		}

		var attachment tg.VPNAttachment
		if err := client.Get(context.Background(), fmt.Sprintf("/v2/node/%s/vpn/%s", agentID, networkName), &attachment); err != nil {
			return fmt.Errorf("error getting agent vpn attachment: %w", err)
		}

		return check(resourceState.Primary.Attributes["ip"], attachment)
	}
}
