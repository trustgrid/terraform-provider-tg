package tg

// BGPConfigUpdate contains the top-level settings accepted by the node BGP update endpoint.
// Peer groups and policies have separate write operations.
type BGPConfigUpdate struct {
	Enabled  bool   `json:"enabled"`
	RouterID string `json:"id"`
	ASN      int    `json:"asn"`
	Client   bool   `json:"client"`
}
