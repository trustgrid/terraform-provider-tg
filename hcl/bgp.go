package hcl

import "github.com/trustgrid/terraform-provider-tg/tg"

type BGPRouter struct {
	Enabled  bool    `tf:"enabled"`
	Client   bool    `tf:"client"`
	RouterID string  `tf:"router_id"`
	ASN      int     `tf:"asn"`
	MED      float64 `tf:"med"`
}

type BGPPeer struct {
	Name   string `tf:"name"`
	IP     string `tf:"ip"`
	ASN    int    `tf:"asn"`
	Secret string `tf:"secret"`
}

type BGPExportPolicy struct {
	Name     string           `tf:"name"`
	Cluster  bool             `tf:"cluster"`
	Action   string           `tf:"action"`
	Network  int              `tf:"network_id"`
	Prefixes []BGPMatchPrefix `tf:"match_prefix"`
}

type BGPMatchPrefix struct {
	Prefix      string `tf:"prefix"`
	Mode        string `tf:"mode"`
	Exact       bool   `tf:"exact"`
	Advertised  string `tf:"advertised"`
	Description string `tf:"description"`
}

func (m BGPMatchPrefix) ToTG() tg.BGPMatchPrefix {
	p := tg.BGPMatchPrefix{Prefix: m.Prefix, Description: m.Description, Exact: &m.Exact}
	if m.Mode != "" {
		p.Mode = &m.Mode
	}
	if m.Advertised != "" {
		p.Advertised = &m.Advertised
	}
	return p
}
