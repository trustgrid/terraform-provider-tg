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

// Creates a virtual network and an IP pool, reads the pool back through the
// API, and imports it. The destroy that ends the test is part of what it
// proves: the API refuses to delete the committed pool, and the destroy of
// pool + network must still succeed.
func TestAccVNetIPPool_HappyPath(t *testing.T) {
	networkName := newTestVNetName("pool-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum))

	tgProvider := provider.New("test")()

	resource.Test(t, resource.TestCase{
		Providers: map[string]*schema.Provider{
			"tg": tgProvider,
		},
		Steps: []resource.TestStep{
			{
				Config: vnetIPPoolConfig(networkName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("tg_virtual_network_ip_pool.test", "id"),
					resource.TestCheckResourceAttrPair("tg_virtual_network_ip_pool.test", "id", "tg_virtual_network_ip_pool.test", "uid"),
					resource.TestCheckResourceAttr("tg_virtual_network_ip_pool.test", "network", networkName),
					resource.TestCheckResourceAttr("tg_virtual_network_ip_pool.test", "cidr", "10.10.250.0/24"),
					resource.TestCheckResourceAttr("tg_virtual_network_ip_pool.test", "description", "Test IP Pool"),
					checkVNetIPPoolAPISide(tgProvider, networkName, func(pool tg.VNetIPPool) error {
						if pool.CIDR != "10.10.250.0/24" || pool.Description != "Test IP Pool" {
							return fmt.Errorf("unexpected pool: %+v", pool)
						}
						if pool.ChangeType != "" {
							return fmt.Errorf("pool is still staged (changeType %q), expected it committed", pool.ChangeType)
						}
						return nil
					}),
				),
			},
			{
				// Same config: the pool read back from the API plans empty.
				Config:   vnetIPPoolConfig(networkName),
				PlanOnly: true,
			},
			{
				ResourceName:      "tg_virtual_network_ip_pool.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs, ok := s.RootModule().Resources["tg_virtual_network_ip_pool.test"]
					if !ok {
						return "", fmt.Errorf("ip pool resource not found in state")
					}
					return networkName + "/" + rs.Primary.ID, nil
				},
			},
		},
	})
}

func vnetIPPoolConfig(networkName string) string {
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
`, networkName)
}

func checkVNetIPPoolAPISide(provider *schema.Provider, networkName string, check func(tg.VNetIPPool) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client := provider.Meta().(*tg.Client)
		resourceState, ok := s.RootModule().Resources["tg_virtual_network_ip_pool.test"]
		if !ok {
			return fmt.Errorf("ip pool resource not found in state")
		}

		poolID := resourceState.Primary.ID
		pools := make([]tg.VNetIPPool, 0)
		if err := client.Get(context.Background(), "/v2/domain/"+client.Domain+"/network/"+networkName+"/ip-pool", &pools); err != nil {
			return fmt.Errorf("error getting virtual network ip pools: %w", err)
		}

		for _, pool := range pools {
			if pool.UID == poolID {
				return check(pool)
			}
		}

		return fmt.Errorf("virtual network ip pool %s not found", poolID)
	}
}
