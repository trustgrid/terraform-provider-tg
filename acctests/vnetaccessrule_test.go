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

// A rule whose source is a network group, then the same rule flipped to
// "not destination" and back: all things the portal and the API accept.
func TestAccVirtualNetworkAccessRule_GroupSourceAndNotDest(t *testing.T) {
	networkName := newTestVNetName("rule-network-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum))
	groupName := newTestVNetName("rule-group-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum))
	objectName := newTestVNetName("rule-object-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum))

	provider := provider.New("test")()

	resource.Test(t, resource.TestCase{
		Providers: map[string]*schema.Provider{
			"tg": provider,
		},
		Steps: []resource.TestStep{
			{
				Config: vnetGroupRuleConfig(networkName, groupName, objectName, false),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("tg_virtual_network_access_rule.test", "uid"),
					resource.TestCheckResourceAttr("tg_virtual_network_access_rule.test", "source", groupName),
					resource.TestCheckResourceAttr("tg_virtual_network_access_rule.test", "not_dest", "false"),
					checkVNetAccessRuleAPI(provider, networkName, groupName, false),
				),
			},
			{
				Config: vnetGroupRuleConfig(networkName, groupName, objectName, true),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("tg_virtual_network_access_rule.test", "source", groupName),
					resource.TestCheckResourceAttr("tg_virtual_network_access_rule.test", "not_dest", "true"),
					checkVNetAccessRuleAPI(provider, networkName, groupName, true),
				),
			},
			{
				// Back to false: an unset flag must still be sent, or the API keeps true.
				Config: vnetGroupRuleConfig(networkName, groupName, objectName, false),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("tg_virtual_network_access_rule.test", "not_dest", "false"),
					checkVNetAccessRuleAPI(provider, networkName, groupName, false),
				),
			},
		},
	})
}

func vnetGroupRuleConfig(networkName string, groupName string, objectName string, notDest bool) string {
	return fmt.Sprintf(`
resource "tg_virtual_network" "rule_test" {
  name = "%s"
}

resource "tg_virtual_network_group" "test" {
  name    = "%s"
  network = resource.tg_virtual_network.rule_test.name
}

resource "tg_virtual_network_object" "test" {
  name    = "%s"
  cidr    = "10.10.20.0/24"
  network = resource.tg_virtual_network.rule_test.name
}

resource "tg_virtual_network_group_membership" "test" {
  object  = resource.tg_virtual_network_object.test.name
  group   = resource.tg_virtual_network_group.test.name
  network = resource.tg_virtual_network.rule_test.name
}

resource "tg_virtual_network_access_rule" "test" {
  network     = resource.tg_virtual_network.rule_test.name
  action      = "allow"
  protocol    = "tcp"
  source      = resource.tg_virtual_network_group.test.name
  dest        = "10.20.30.0/24"
  not_dest    = %t
  ports       = "443"
  line_number = 10
  description = "group source"

  depends_on = [tg_virtual_network_group_membership.test]
}
	`, networkName, groupName, objectName, notDest)
}

func checkVNetAccessRuleAPI(provider *schema.Provider, networkName string, source string, notDest bool) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client := provider.Meta().(*tg.Client)

		var rules []tg.VNetAccessRule
		if err := client.Get(context.Background(), "/v2/domain/"+client.Domain+"/network/"+networkName+"/access-policy", &rules); err != nil {
			return fmt.Errorf("error getting vnet access rules: %w", err)
		}

		for _, rule := range rules {
			if rule.Source == source {
				if rule.NotDest != notDest {
					return fmt.Errorf("rule notDest is %t, want %t", rule.NotDest, notDest)
				}
				return nil
			}
		}
		return fmt.Errorf("no access rule with source %q", source)
	}
}
