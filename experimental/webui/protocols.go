package webui

import (
	C "github.com/sagernet/sing-box/constant"
)

// ProtocolInfo describes a sing-box outbound or endpoint protocol along with a starter JSON template.
type ProtocolInfo struct {
	Type        string         `json:"type"`
	DisplayName string         `json:"display_name"`
	Category    string         `json:"category"` // "outbound", "endpoint", "group", "builtin"
	Template    map[string]any `json:"template"`
}

// EndpointTypes is the set of protocol types configured under the top-level "endpoints" array in sing-box.
var EndpointTypes = map[string]bool{
	C.TypeWireGuard:     true,
	C.TypeTailscale:     true,
	C.TypeMASQUEClient:  true,
	C.TypeIKEv2Client:   true,
	C.TypeSSTPClient:    true,
	C.TypeOpenConnect:   true,
	C.TypeOpenVPNClient: true,
}

// IsEndpointType reports whether the given protocol type belongs in "endpoints" rather than "outbounds".
func IsEndpointType(protocolType string) bool {
	return EndpointTypes[protocolType]
}

// SupportedProtocols returns metadata and starter templates for all sing-box outbound and endpoint protocols.
func SupportedProtocols() []ProtocolInfo {
	return []ProtocolInfo{
		{
			Type:        C.TypeVLESS,
			DisplayName: "VLESS",
			Category:    "outbound",
			Template: map[string]any{
				"type":        C.TypeVLESS,
				"tag":         "vless-node",
				"server":      "example.com",
				"server_port": 443,
				"uuid":        "00000000-0000-0000-0000-000000000000",
				"flow":        "xtls-rprx-vision",
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "www.microsoft.com",
					"utls": map[string]any{
						"enabled":     true,
						"fingerprint": "chrome",
					},
					"reality": map[string]any{
						"enabled":    true,
						"public_key": "",
						"short_id":   "",
					},
				},
			},
		},
		{
			Type:        C.TypeVMess,
			DisplayName: "VMess",
			Category:    "outbound",
			Template: map[string]any{
				"type":        C.TypeVMess,
				"tag":         "vmess-node",
				"server":      "example.com",
				"server_port": 443,
				"uuid":        "00000000-0000-0000-0000-000000000000",
				"security":    "auto",
				"alter_id":    0,
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "example.com",
				},
				"transport": map[string]any{
					"type": "ws",
					"path": "/ws",
				},
			},
		},
		{
			Type:        C.TypeTrojan,
			DisplayName: "Trojan",
			Category:    "outbound",
			Template: map[string]any{
				"type":        C.TypeTrojan,
				"tag":         "trojan-node",
				"server":      "example.com",
				"server_port": 443,
				"password":    "your-password",
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "example.com",
				},
			},
		},
		{
			Type:        C.TypeShadowsocks,
			DisplayName: "Shadowsocks",
			Category:    "outbound",
			Template: map[string]any{
				"type":        C.TypeShadowsocks,
				"tag":         "ss-node",
				"server":      "example.com",
				"server_port": 8388,
				"method":      "2022-blake3-aes-128-gcm",
				"password":    "your-password",
			},
		},
		{
			Type:        C.TypeHysteria2,
			DisplayName: "Hysteria2",
			Category:    "outbound",
			Template: map[string]any{
				"type":        C.TypeHysteria2,
				"tag":         "hy2-node",
				"server":      "example.com",
				"server_port": 443,
				"password":    "your-password",
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "example.com",
				},
			},
		},
		{
			Type:        C.TypeHysteria,
			DisplayName: "Hysteria",
			Category:    "outbound",
			Template: map[string]any{
				"type":        C.TypeHysteria,
				"tag":         "hysteria-node",
				"server":      "example.com",
				"server_port": 443,
				"up_mbps":     50,
				"down_mbps":   100,
				"auth_str":    "your-auth-string",
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "example.com",
				},
			},
		},
		{
			Type:        C.TypeTUIC,
			DisplayName: "TUIC",
			Category:    "outbound",
			Template: map[string]any{
				"type":               C.TypeTUIC,
				"tag":                "tuic-node",
				"server":             "example.com",
				"server_port":        443,
				"uuid":               "00000000-0000-0000-0000-000000000000",
				"password":           "your-password",
				"congestion_control": "bbr",
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "example.com",
					"alpn":        []string{"h3"},
				},
			},
		},
		{
			Type:        C.TypeAnyTLS,
			DisplayName: "AnyTLS",
			Category:    "outbound",
			Template: map[string]any{
				"type":        C.TypeAnyTLS,
				"tag":         "anytls-node",
				"server":      "example.com",
				"server_port": 443,
				"password":    "your-password",
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "example.com",
				},
			},
		},
		{
			Type:        C.TypeShadowTLS,
			DisplayName: "ShadowTLS",
			Category:    "outbound",
			Template: map[string]any{
				"type":        C.TypeShadowTLS,
				"tag":         "shadowtls-node",
				"server":      "example.com",
				"server_port": 443,
				"version":     3,
				"password":    "your-password",
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "www.microsoft.com",
				},
			},
		},
		{
			Type:        C.TypeNaive,
			DisplayName: "Naive",
			Category:    "outbound",
			Template: map[string]any{
				"type":        C.TypeNaive,
				"tag":         "naive-node",
				"server":      "example.com",
				"server_port": 443,
				"username":    "user",
				"password":    "password",
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "example.com",
				},
			},
		},
		{
			Type:        C.TypeSnell,
			DisplayName: "Snell",
			Category:    "outbound",
			Template: map[string]any{
				"type":        C.TypeSnell,
				"tag":         "snell-node",
				"server":      "example.com",
				"server_port": 443,
				"psk":         "your-psk",
				"version":     4,
			},
		},
		{
			Type:        C.TypeSOCKS,
			DisplayName: "SOCKS",
			Category:    "outbound",
			Template: map[string]any{
				"type":        C.TypeSOCKS,
				"tag":         "socks-node",
				"server":      "127.0.0.1",
				"server_port": 1080,
				"version":     "5",
			},
		},
		{
			Type:        C.TypeHTTP,
			DisplayName: "HTTP",
			Category:    "outbound",
			Template: map[string]any{
				"type":        C.TypeHTTP,
				"tag":         "http-node",
				"server":      "127.0.0.1",
				"server_port": 8080,
			},
		},
		{
			Type:        C.TypeSSH,
			DisplayName: "SSH",
			Category:    "outbound",
			Template: map[string]any{
				"type":        C.TypeSSH,
				"tag":         "ssh-node",
				"server":      "example.com",
				"server_port": 22,
				"user":        "root",
				"password":    "your-password",
			},
		},
		{
			Type:        C.TypeTor,
			DisplayName: "Tor",
			Category:    "outbound",
			Template: map[string]any{
				"type": C.TypeTor,
				"tag":  "tor-node",
			},
		},
		{
			Type:        C.TypeWireGuard,
			DisplayName: "WireGuard (Endpoint)",
			Category:    "endpoint",
			Template: map[string]any{
				"type":        C.TypeWireGuard,
				"tag":         "wg-ep",
				"address":     []string{"10.0.0.2/32"},
				"private_key": "YOUR_PRIVATE_KEY",
				"peers": []map[string]any{
					{
						"address":    "example.com",
						"port":       51820,
						"public_key": "PEER_PUBLIC_KEY",
						"allowed_ips": []string{
							"0.0.0.0/0",
							"::/0",
						},
					},
				},
			},
		},
		{
			Type:        C.TypeTailscale,
			DisplayName: "Tailscale (Endpoint)",
			Category:    "endpoint",
			Template: map[string]any{
				"type":     C.TypeTailscale,
				"tag":      "ts-ep",
				"auth_key": "tskey-auth-...",
				"hostname": "sing-box-gateway",
			},
		},
		{
			Type:        C.TypeMASQUEClient,
			DisplayName: "MASQUE Client (Endpoint)",
			Category:    "endpoint",
			Template: map[string]any{
				"type":        C.TypeMASQUEClient,
				"tag":         "masque-ep",
				"server":      "example.com",
				"server_port": 443,
			},
		},
		{
			Type:        C.TypeOpenVPNClient,
			DisplayName: "OpenVPN Client (Endpoint)",
			Category:    "endpoint",
			Template: map[string]any{
				"type":        C.TypeOpenVPNClient,
				"tag":         "openvpn-ep",
				"server":      "example.com",
				"server_port": 1194,
			},
		},
		{
			Type:        C.TypeOpenConnect,
			DisplayName: "OpenConnect (Endpoint)",
			Category:    "endpoint",
			Template: map[string]any{
				"type":        C.TypeOpenConnect,
				"tag":         "openconnect-ep",
				"server":      "example.com",
				"server_port": 443,
			},
		},
		{
			Type:        C.TypeIKEv2Client,
			DisplayName: "IKEv2 Client (Endpoint)",
			Category:    "endpoint",
			Template: map[string]any{
				"type":        C.TypeIKEv2Client,
				"tag":         "ikev2-ep",
				"server":      "example.com",
				"server_port": 500,
			},
		},
		{
			Type:        C.TypeSSTPClient,
			DisplayName: "SSTP Client (Endpoint)",
			Category:    "endpoint",
			Template: map[string]any{
				"type":        C.TypeSSTPClient,
				"tag":         "sstp-ep",
				"server":      "example.com",
				"server_port": 443,
			},
		},
		{
			Type:        C.TypeSelector,
			DisplayName: "Selector Group",
			Category:    "group",
			Template: map[string]any{
				"type":      C.TypeSelector,
				"tag":       "proxy",
				"outbounds": []string{"direct"},
				"default":   "direct",
			},
		},
		{
			Type:        C.TypeURLTest,
			DisplayName: "URLTest Group",
			Category:    "group",
			Template: map[string]any{
				"type":      C.TypeURLTest,
				"tag":       "auto",
				"outbounds": []string{},
				"url":       "https://www.gstatic.com/generate_204",
				"interval":  "3m",
			},
		},
		{
			Type:        C.TypeDirect,
			DisplayName: "Direct",
			Category:    "builtin",
			Template: map[string]any{
				"type": C.TypeDirect,
				"tag":  "direct",
			},
		},
		{
			Type:        C.TypeBlock,
			DisplayName: "Block",
			Category:    "builtin",
			Template: map[string]any{
				"type": C.TypeBlock,
				"tag":  "block",
			},
		},
	}
}
