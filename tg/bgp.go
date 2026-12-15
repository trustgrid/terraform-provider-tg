package tg

// BGPConfigUpdate only writes router settings. Groups have their own endpoints.
type BGPConfigUpdate struct {
	Enabled  bool   `json:"enabled"`
	RouterID string `json:"id"`
	ASN      int    `json:"asn"`
	Client   bool   `json:"client"`
	MED      *int64 `json:"med,omitempty"`
}

type BGPConfig struct {
	BGPConfigUpdate
	LocalPreference *int64         `json:"localPreference"`
	Groups          []BGPPeerGroup `json:"groups"`
}

func (b BGPConfig) EffectiveMED() int64 {
	if b.MED != nil {
		return *b.MED
	}
	if b.LocalPreference != nil {
		// Older nodes store the same 32 bits as a signed integer.
		return *b.LocalPreference & 0xffffffff
	}
	return 100
}

type BGPPeerGroup struct {
	ID      string            `json:"_id"`
	Name    string            `json:"name"`
	Peers   []BGPPeer         `json:"peers"`
	Exports []BGPExportPolicy `json:"exports"`
}

type BGPPeer struct {
	ID     string `json:"_id,omitempty"`
	Name   string `json:"name"`
	IP     string `json:"ip"`
	ASN    int    `json:"asn"`
	Secret string `json:"secret,omitempty"`
}

type BGPExportPolicy struct {
	ID    string `json:"_id,omitempty"`
	Name  string `json:"name"`
	Match struct {
		Cluster  bool             `json:"cluster"`
		Network  int              `json:"network,omitempty"`
		Prefixes []BGPMatchPrefix `json:"prefixes,omitempty"`
	} `json:"match"`
	Action struct {
		Action string `json:"action"`
	} `json:"action"`
}

// Explicit null clears a previous mode or advertised override on PUT.
type BGPMatchPrefix struct {
	ID          string  `json:"_id,omitempty"`
	Prefix      string  `json:"prefix"`
	Mode        *string `json:"mode"`
	Exact       *bool   `json:"exact,omitempty"`
	Advertised  *string `json:"advertised"`
	Description string  `json:"description"`
}
