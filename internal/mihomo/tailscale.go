package mihomo

import (
	"context"
	"net/url"
)

// TailscalePeer is one device in the tailnet of a built-in Tailscale node.
type TailscalePeer struct {
	ID             string   `json:"id,omitempty"`
	Hostname       string   `json:"hostname"`
	DNSName        string   `json:"dnsName,omitempty"`
	OS             string   `json:"os,omitempty"`
	IPs            []string `json:"ips"`
	Online         bool     `json:"online"`
	LastSeen       string   `json:"lastSeen,omitempty"`
	LastHandshake  string   `json:"lastHandshake,omitempty"`
	ExitNode       bool     `json:"exitNode,omitempty"`
	ExitNodeOption bool     `json:"exitNodeOption,omitempty"`
	Self           bool     `json:"self,omitempty"`
	User           string   `json:"user,omitempty"`
}

// TailscaleStatus is the state of one built-in Tailscale node and every
// device in its tailnet.
type TailscaleStatus struct {
	Name           string          `json:"name"`
	BackendState   string          `json:"backendState"`
	AuthURL        string          `json:"authUrl,omitempty"`
	Version        string          `json:"version,omitempty"`
	MagicDNSSuffix string          `json:"magicDNSSuffix,omitempty"`
	TailnetName    string          `json:"tailnetName,omitempty"`
	Health         []string        `json:"health,omitempty"`
	Self           *TailscalePeer  `json:"self,omitempty"`
	Peers          []TailscalePeer `json:"peers"`
}

// TailscaleStatus asks the core for the Tailscale node called name: its
// backend state and the devices in its tailnet.
func (c *Client) TailscaleStatus(ctx context.Context, name string) (TailscaleStatus, error) {
	path := "/tailscale"
	if name != "" {
		path += "?name=" + url.QueryEscape(name)
	}
	var out TailscaleStatus
	if err := c.do(ctx, "GET", path, nil, &out); err != nil {
		return TailscaleStatus{}, err
	}
	if out.Peers == nil {
		out.Peers = []TailscalePeer{}
	}
	return out, nil
}
