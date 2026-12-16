package tg

import (
	"encoding/json"
	"fmt"
	"sort"
)

type SNMPConfig struct {
	NodeID string `tf:"node_id" json:"-"`

	Enabled           bool   `tf:"enabled" json:"enabled"`
	EngineID          string `tf:"engine_id" json:"engineId"`
	Username          string `tf:"username" json:"username"`
	AuthProtocol      string `tf:"auth_protocol" json:"authProtocol"`
	AuthPassphrase    string `tf:"auth_passphrase" json:"authPassphrase"`
	PrivacyProtocol   string `tf:"privacy_protocol" json:"privacyProtocol"`
	PrivacyPassphrase string `tf:"privacy_passphrase" json:"privacyPassphrase"`
	Port              int    `tf:"port" json:"port"`
	Interface         string `tf:"interface" json:"interface"`
}

func (snmp *SNMPConfig) URL() string {
	return fmt.Sprintf("/node/%s/config/snmp", snmp.NodeID)
}

type GatewayRoute struct {
	Route  string `json:"route"`
	Dest   string `json:"dest"`
	Metric int    `json:"metric"`
}

type GatewayPath struct {
	ID      string `json:"id"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Node    string `json:"node"`
	Default bool   `json:"default"`
	Local   string `json:"local,omitempty"`
	Enabled bool   `json:"enabled"`
}

type GatewayClient struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type GatewayConfig struct {
	NodeID   string `json:"-"`
	Domain   string `json:"-"`
	Cluster  string `json:"-"`
	NodeName string `json:"-"`

	Enabled            bool   `json:"enabled"`
	Host               string `json:"host,omitempty"`
	Port               int    `json:"port,omitempty"`
	MaxMBPS            int    `json:"maxmbps,omitempty"`
	ConnectToPublic    bool   `json:"connectToPublic"`
	Type               string `json:"type,omitempty"`
	MonitorHops        bool   `json:"monitorHops,omitempty"`
	MaxClientWriteMBPS int    `json:"maxClientWriteMbps,omitempty"`

	UDPEnabled bool `json:"udpEnabled"`
	UDPPort    int  `json:"udpPort,omitempty"`

	Cert string `json:"cert,omitempty"`

	Clients []GatewayClient `json:"clients,omitempty"`
	Paths   []GatewayPath   `json:"paths,omitempty"`
	Routes  []GatewayRoute  `json:"routes,omitempty"`
}

type Service struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Enabled     bool   `json:"enabled"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Protocol    string `json:"protocol"`
	Description string `json:"description"`

	// V2-only fields. Server ignores these on V1 endpoints, so they stay
	// invisible to legacy tg_service. Both omitempty so V1 payloads round-trip
	// unchanged when the new V2 resources aren't in use.
	SourceInterface     string `json:"sourceInterface,omitempty"`
	SourceFromClusterIP bool   `json:"sourceFromClusterIP,omitempty"`
}

type ServicesConfig struct {
	Services []Service `json:"services"`
}

// UnmarshalJSON accepts both the V1 array shape ({"services":[...]})
// and the V2 items-map shape ({"items":{id:{...}}}) returned by upgraded
// nodes/clusters. Both normalize to the Services slice. Map entries with
// an empty inner ID inherit the map key as ID. Results are sorted by ID
// so callers see stable ordering across reads.
func (c *ServicesConfig) UnmarshalJSON(data []byte) error {
	var probe struct {
		Items    map[string]Service `json:"items"`
		Services []Service          `json:"services"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}
	if probe.Items != nil {
		services := make([]Service, 0, len(probe.Items))
		for id, svc := range probe.Items {
			if svc.ID == "" {
				svc.ID = id
			}
			services = append(services, svc)
		}
		sort.Slice(services, func(i, j int) bool { return services[i].ID < services[j].ID })
		c.Services = services
		return nil
	}
	c.Services = probe.Services
	return nil
}

type Connector struct {
	ID          string `json:"id"`
	Enabled     bool   `json:"enabled"`
	Node        string `json:"node"`
	Protocol    string `json:"protocol"`
	Port        int    `json:"port"`
	Service     string `json:"service"`
	RateLimit   int    `json:"maxmbps,omitempty"`
	Description string `json:"description"`
	NIC         string `json:"nic,omitempty"`
}

type ConnectorsConfig struct {
	Connectors []Connector `json:"connectors"`
}

// UnmarshalJSON accepts both the V1 array shape ({"connectors":[...]})
// and the V2 items-map shape ({"items":{id:{...}}}) returned by upgraded
// nodes/clusters. See ServicesConfig.UnmarshalJSON for normalization rules.
func (c *ConnectorsConfig) UnmarshalJSON(data []byte) error {
	var probe struct {
		Items      map[string]Connector `json:"items"`
		Connectors []Connector          `json:"connectors"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}
	if probe.Items != nil {
		connectors := make([]Connector, 0, len(probe.Items))
		for id, conn := range probe.Items {
			if conn.ID == "" {
				conn.ID = id
			}
			connectors = append(connectors, conn)
		}
		sort.Slice(connectors, func(i, j int) bool { return connectors[i].ID < connectors[j].ID })
		c.Connectors = connectors
		return nil
	}
	c.Connectors = probe.Connectors
	return nil
}

type ZTNAConfig struct {
	NodeID      string `tf:"node_id" json:"-"`
	ClusterFQDN string `tf:"cluster_fqdn" json:"-"`

	Enabled bool   `tf:"enabled" json:"enabled"`
	Host    string `tf:"host" json:"host"`
	Port    int    `tf:"port" json:"port"`
	Cert    string `tf:"cert" json:"cert"`

	WireguardEndpoint string `tf:"wg_endpoint" json:"wireguardEndpoint"`
	WireguardPort     int    `tf:"wg_port" json:"wireguardPort"`
	WireguardEnabled  bool   `tf:"wg_enabled" json:"wireguardEnabled"`

	WireguardPrivateKey string `tf:"wg_key" json:"-"`
	WireguardPublicKey  string `tf:"wg_public_key" json:"-"`
}

type ClusterConfig struct {
	NodeID string `tf:"node_id" json:"-"`

	Enabled bool   `tf:"enabled" json:"enabled"`
	Host    string `tf:"host" json:"host"`
	Port    int    `tf:"port" json:"port"`

	StatusHost string `tf:"status_host" json:"statusHost,omitempty"`
	StatusPort int    `tf:"status_port" json:"statusPort,omitempty"`

	Active bool `tf:"-" json:"master"`
}

type NetworkTunnel struct {
	Enabled       bool   `json:"enabled"`
	Name          string `json:"name"`
	IKE           int    `json:"ike,omitempty"`
	IKECipher     string `json:"ikeCipher,omitempty"`
	IKEGroup      int    `json:"ikeGroup,omitempty"`
	RekeyInterval int    `json:"rekeyInterval,omitempty"`
	IP            string `json:"ip,omitempty"`
	Destination   string `json:"destination,omitempty"`
	IPSecCipher   string `json:"ipsecCipher,omitempty"`
	PSK           string `json:"psk,omitempty"`
	PublicKey     string `json:"publicKey,omitempty"`
	PresharedKey  string `json:"presharedKey,omitempty"`
	VRF           string `json:"vrf,omitempty"`
	Type          string `json:"type"`
	MTU           int    `json:"mtu"`
	NetworkID     int    `json:"networkId"`
	LocalID       string `json:"localId,omitempty"`
	RemoteID      string `json:"remoteId,omitempty"`
	DPDRetries    int    `json:"dpdRetries,omitempty"`
	DPDInterval   int    `json:"dpdInterval,omitempty"`
	IFace         string `json:"iface,omitempty"`
	PFS           int    `json:"pfs"` // TODO we should omit this when appropriate
	ReplayWindow  int    `json:"replayWindow,omitempty"`
	RemoteSubnet  string `json:"remoteSubnet,omitempty"`
	LocalSubnet   string `json:"localSubnet,omitempty"`
	Description   string `json:"description,omitempty"`
}

// GRE does not use the IPsec and VNet defaults networkId and pfs.
func (t NetworkTunnel) MarshalJSON() ([]byte, error) {
	type tunnel NetworkTunnel
	if t.Type != "gre" {
		return json.Marshal(tunnel(t))
	}
	return json.Marshal(struct {
		tunnel
		NetworkID int `json:"networkId,omitempty"`
		PFS       int `json:"pfs,omitempty"`
	}{tunnel: tunnel(t)})
}

type NetworkRoute struct {
	Route       string `json:"route"`
	Description string `json:"description,omitempty"`
	Next        string `json:"next,omitempty"`
}

type VLANRoute struct {
	Route       string `json:"route"`
	Next        string `json:"next,omitempty"`
	Description string `json:"description,omitempty"`
}

type SubInterface struct {
	VLANID        int         `json:"vlanID"`
	IP            string      `json:"ip"`
	Description   string      `json:"description,omitempty"`
	VRF           string      `json:"vrf,omitempty"`
	AdditionalIPs []string    `json:"addIps,omitempty"`
	Routes        []VLANRoute `json:"routes,omitempty"`
}

type NetworkInterface struct {
	NIC                string         `json:"nic"`
	VRF                string         `json:"vrf,omitempty"`
	Routes             []NetworkRoute `json:"routes,omitempty"`
	CloudRoutes        []NetworkRoute `json:"cloudRoutes,omitempty"`
	ClusterRouteTables []string       `json:"clusterRouteTables,omitempty"`
	SubInterfaces      []SubInterface `json:"subInterfaces,omitempty"`
	ClusterIP          string         `json:"clusterIP,omitempty"`
	DHCP               bool           `json:"dhcp,omitempty"`
	Gateway            string         `json:"gateway,omitempty"`
	IP                 string         `json:"ip,omitempty"`
	Mode               string         `json:"mode,omitempty"`
	DNS                []string       `json:"dns,omitempty"`
	Duplex             string         `json:"duplex,omitempty"`
	Speed              int            `json:"speed,omitempty"`
	MTU                int            `json:"mtu,omitempty"`
}

type VRFACL struct {
	Action      string `json:"action"`
	Description string `json:"description"`
	Protocol    string `json:"protocol"`
	Source      string `json:"source"`
	Dest        string `json:"dest"`
	Line        int    `json:"line"`
}

type VRFRoute struct {
	Dest        string `json:"dest"`
	Dev         string `json:"dev"`
	Description string `json:"description"`
	Metric      int    `json:"metric"`
}

type VRFNAT struct {
	Source     string `json:"source,omitempty"`
	Dest       string `json:"dest,omitempty"`
	Masquerade bool   `json:"masquerade"`
	ToSource   string `json:"toSource,omitempty"`
	ToDest     string `json:"toDest,omitempty"`
}

type VRFRule struct {
	Protocol    string `json:"protocol"`
	Line        int    `json:"line"`
	Action      string `json:"action"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source,omitempty"`
	VRF         string `json:"vrf,omitempty"`
	Dest        string `json:"dest,omitempty"`
	In          string `json:"in,omitempty"`
	IFace       string `json:"iface,omitempty"`
	SNAT        bool   `json:"snat,omitempty"`
	Ports       string `json:"ports,omitempty"`
	DNAT        string `json:"dnat,omitempty"`
}

type VRF struct {
	Name       string     `json:"name"`
	Forwarding bool       `json:"forwarding"`
	ACLs       []VRFACL   `json:"acls,omitempty"`
	Routes     []VRFRoute `json:"routes,omitempty"`
	NATs       []VRFNAT   `json:"nats,omitempty"`
	Rules      []VRFRule  `json:"rules,omitempty"`
}

type NetworkConfig struct {
	DarkMode   *bool `json:"darkMode,omitempty"`
	Forwarding *bool `json:"forwarding,omitempty"`

	Tunnels []NetworkTunnel `json:"tunnels,omitempty"`

	Interfaces []NetworkInterface `json:"interfaces,omitempty"`

	VRFs []VRF `json:"vrfs,omitempty"`
}

type PublicKey struct {
	CRV string `json:"crv"`
	KID string `json:"kid"`
	KTY string `json:"kty"`
	X   string `json:"x"`
}

type Device struct {
	Vendor  string   `json:"vendor"`
	Model   string   `json:"model"`
	MAC     string   `json:"mac"`
	LAN     []string `json:"lan"`
	WANType string   `json:"wan_type"`
	WAN     string   `json:"wan"`
}

type Node struct {
	UID     string               `json:"uid"`
	State   string               `json:"state"`
	Name    string               `json:"name"`
	FQDN    string               `json:"fqdn"`
	Domain  string               `json:"domain"`
	Cluster string               `json:"cluster"`
	Keys    map[string]PublicKey `json:"keys"`
	Tags    map[string]string    `json:"tags"`
	Online  bool                 `json:"online"`
	Device  Device               `json:"device"`
	Config  struct {
		Gateway    GatewayConfig    `json:"gateway"`
		SNMP       SNMPConfig       `json:"snmp"`
		ZTNA       ZTNAConfig       `json:"apigw"`
		Cluster    ClusterConfig    `json:"cluster"`
		Network    NetworkConfig    `json:"network"`
		Services   ServicesConfig   `json:"services"`
		Connectors ConnectorsConfig `json:"connectors"`
	} `json:"config"`
	Shadow struct {
		Reported map[string]any `json:"reported"`
	} `json:"shadow"`
}

// NodeState exists to allow for the simple PUT API
// that gets mad if you send a whole node config to it.
type NodeState struct {
	State string `json:"state"`
}

type Org struct {
	UID    string `tf:"uid" json:"uid"`
	Domain string `tf:"domain" json:"domain"`
	Name   string `tf:"name" json:"name"`
}
