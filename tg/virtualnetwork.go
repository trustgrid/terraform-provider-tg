package tg

type VirtualNetwork struct {
	ID          int    `json:"id,omitempty"`
	Name        string `tf:"name" json:"name"`
	NetworkCIDR string `tf:"network_cidr" json:"networkCidr"`
	Description string `tf:"description" json:"description"`
	NoNAT       bool   `tf:"no_nat" json:"noNat"`
}

type VNetRoute struct {
	UID         string `tf:"uid" json:"uid"`
	NetworkName string `tf:"network" json:"-"`

	NetworkCIDR string             `tf:"network_cidr" json:"networkCidr"`
	Dest        string             `tf:"dest" json:"nodeName"`
	Metric      int                `tf:"metric" json:"metric"`
	Description string             `tf:"description" json:"description"`
	Monitors    []VNetRouteMonitor `tf:"monitor" json:"monitors,omitempty"`
}

type VNetRouteMonitor struct {
	Enabled    bool   `tf:"enabled" json:"enabled"`
	Name       string `tf:"name" json:"name"`
	Protocol   string `tf:"protocol" json:"protocol"`
	Dest       string `tf:"dest" json:"dest"`
	Port       *int   `tf:"port,omitempty" json:"port,omitempty"`
	Interval   int    `tf:"interval" json:"interval"`
	Count      int    `tf:"count" json:"count"`
	MaxLatency *int   `tf:"max_latency,omitempty" json:"maxLatency,omitempty"`
}

// VNetIPPool is a virtual network IP pool. An agent attached to the network
// without an explicit IP gets the next free address from a committed pool.
// The API takes only cidr and description on create and has no update.
type VNetIPPool struct {
	UID         string `tf:"uid" json:"uid,omitempty"`
	NetworkName string `tf:"network" json:"-"`

	CIDR        string `tf:"cidr" json:"cidr"`
	Description string `tf:"description" json:"description,omitempty"`

	// ChangeType is set by the API while a change to the pool is staged:
	// "add" until the first commit, "remove"/"absent" once a delete is staged.
	ChangeType string `json:"changeType,omitempty"`
}

type VNetPortForward struct {
	UID         string `tf:"uid" json:"uid"`
	NetworkName string `tf:"network" json:"-"`

	Node    string `tf:"node" json:"nodeName"`
	Service string `tf:"service" json:"serviceName"`
	IP      string `tf:"ip" json:"ip"`
	Port    int    `tf:"port" json:"port"`
}

type VNetAccessRule struct {
	UID         string `tf:"uid" json:"uid"`
	NetworkName string `tf:"network" json:"-"`

	Action      string `tf:"action" json:"action"`
	Protocol    string `tf:"protocol" json:"protocol"`
	Source      string `tf:"source" json:"source"`
	Dest        string `tf:"dest" json:"dest"`
	Ports       string `tf:"ports" json:"ports"`
	LineNumber  int    `tf:"line_number" json:"lineNumber"`
	Description string `tf:"description" json:"description"`

	NotDest bool `tf:"not_dest" json:"notDest"`
}

type VNetObject struct {
	Name string `json:"name"`
	CIDR string `json:"cidr"`
}

type VNetGroup struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type VNetGroupMembership struct {
	Object string `json:"objectName"`
	Group  string `json:"groupName"`
}
