package resource

import (
	"context"
	"reflect"
	"slices"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

	"github.com/trustgrid/terraform-provider-tg/hcl"
	"github.com/trustgrid/terraform-provider-tg/tg"
)

func flattenMatches(prefixes []tg.BGPMatchPrefix) []map[string]any {
	result := make([]map[string]any, 0, len(prefixes))
	for _, p := range prefixes {
		row := map[string]any{"prefix": p.Prefix, "description": p.Description, "exact": p.Exact == nil || *p.Exact}
		if p.Mode != nil {
			row["mode"] = *p.Mode
		}
		if p.Advertised != nil {
			row["advertised"] = *p.Advertised
		}
		result = append(result, row)
	}
	return result
}

func syncMatches(ctx context.Context, c *tg.Client, d *schema.ResourceData, policy tg.BGPExportPolicy, config hcl.BGPExportPolicy) error {
	current := slices.Clone(policy.Match.Prefixes)
	base := groupURL(d) + "/export-policy/" + policy.ID + "/match"
	network := config.Network
	if network != policy.Match.Network {
		if network == 0 {
			if err := c.Delete(ctx, base+"/network", nil); err != nil {
				return err
			}
		} else if _, err := c.Put(ctx, base+"/network", map[string]int{"network": network}); err != nil {
			return err
		}
	}

	// The similarly named /prefixes endpoint manages action prefixes.
	path := base + "/match-prefixes"
	desired := config.Prefixes
	for i, item := range desired {
		want := item.ToTG()
		if i >= len(current) {
			if _, err := c.Post(ctx, path, want); err != nil {
				return err
			}
			continue
		}
		// Reuse existing entries on reorder. Positions in the API start at one.
		for j := i + 1; current[i].Prefix != want.Prefix && j < len(current); j++ {
			if current[j].Prefix != want.Prefix {
				continue
			}
			moved := current[j]
			if _, err := c.Put(ctx, path+"/"+moved.ID+"/position", map[string]int{"position": i + 1}); err != nil {
				return err
			}
			copy(current[i+1:j+1], current[i:j])
			current[i] = moved
			break
		}
		old := current[i]
		old.ID = ""
		if old.Exact == nil {
			exact := true
			old.Exact = &exact
		}
		if !reflect.DeepEqual(old, want) {
			if _, err := c.Put(ctx, path+"/"+current[i].ID, want); err != nil {
				return err
			}
		}
	}
	for i := len(current) - 1; i >= len(desired); i-- {
		if err := c.Delete(ctx, path+"/"+current[i].ID, nil); err != nil {
			return err
		}
	}
	return nil
}
