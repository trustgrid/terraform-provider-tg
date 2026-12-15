package acctests

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/trustgrid/terraform-provider-tg/tg"
)

// The provider has no resource that creates an agent (see #283), and the
// shared fixtures are an appliance node and a cluster. Tests that need an
// agent create one through the provider's API client and delete it afterwards.

const testAgentPrefix = "tf-test-agent-"

func init() {
	resource.AddTestSweepers("tg_test_agent", &resource.Sweeper{
		Name: "tg_test_agent",
		// An agent with an attachment on it is swept after that attachment.
		Dependencies: []string{"tg_vpn_attachment"},
		F: func(_ string) error {
			ctx := context.Background()
			client, err := testAPIClient(ctx)
			if err != nil {
				return err
			}

			var nodes []tg.Node
			if err := client.Get(ctx, "/node", &nodes); err != nil {
				return fmt.Errorf("error listing nodes: %w", err)
			}

			for _, node := range nodes {
				if strings.HasPrefix(node.Name, testAgentPrefix) {
					if err := deleteTestAgent(ctx, client, node.UID); err != nil {
						return err
					}
				}
			}

			return nil
		},
	})
}

func testAPIClient(ctx context.Context) (*tg.Client, error) {
	client, err := tg.NewClient(ctx, tg.ClientParams{
		APIKey:    os.Getenv("TG_API_KEY_ID"),
		APISecret: os.Getenv("TG_API_KEY_SECRET"),
		APIHost:   os.Getenv("TG_API_HOST"),
	})
	if err != nil {
		return nil, fmt.Errorf("error creating client: %w", err)
	}
	return client, nil
}

// newTestAgent creates an agent node and returns its UID. The agent never
// enrolls: the tests only need a node of type Agent to attach to a network.
// It is deleted when the test ends, after terraform has destroyed what the
// test attached to it.
func newTestAgent(t *testing.T) string {
	t.Helper()

	// resource.Test skips without TF_ACC, but this runs before it.
	if os.Getenv(resource.EnvTfAcc) == "" {
		t.Skipf("Acceptance tests skipped unless env '%s' set", resource.EnvTfAcc)
	}

	ctx := context.Background()
	client, err := testAPIClient(ctx)
	if err != nil {
		t.Fatal(err)
	}

	name := testAgentPrefix + acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum)

	// The reply is the agent's enrollment token. It is not needed and must not
	// end up in the test log, so it is dropped here.
	if _, err := client.Post(ctx, "/v2/agent/create", map[string]string{"name": name}); err != nil {
		if strings.Contains(err.Error(), "): 403") {
			t.Skipf("cannot create an agent with this API key (agent feature or nodes::license permission missing), so this test proves nothing here: %v", err)
		}
		t.Fatalf("error creating agent %s: %v", name, err)
	}

	// Registered before the lookup below, so an agent whose lookup fails is
	// still deleted here and not left for the sweeper.
	fqdn := name + "." + client.Domain
	t.Cleanup(func() {
		cctx := context.Background()
		var created tg.Node
		if err := client.Get(cctx, "/node/by-fqdn/"+fqdn, &created); err != nil {
			t.Errorf("error looking up agent %s to delete it: %v", name, err)
			return
		}
		if err := deleteTestAgent(cctx, client, created.UID); err != nil {
			t.Errorf("error deleting agent %s: %v", name, err)
		}
	})

	var node tg.Node
	if err := client.Get(ctx, "/node/by-fqdn/"+fqdn, &node); err != nil {
		t.Fatalf("error looking up agent %s: %v", name, err)
	}

	return node.UID
}

// deleteTestAgent disables and deletes a node: the API only deletes a node
// that is disabled.
func deleteTestAgent(ctx context.Context, client *tg.Client, uid string) error {
	if _, err := client.Put(ctx, "/node/"+uid, tg.NodeState{State: "INACTIVE"}); err != nil {
		return fmt.Errorf("error disabling agent %s: %w", uid, err)
	}
	if err := client.Delete(ctx, "/node/"+uid, nil); err != nil {
		return fmt.Errorf("error deleting agent %s: %w", uid, err)
	}
	return nil
}
