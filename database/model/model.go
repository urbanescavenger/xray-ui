package model

import (
	"fmt"
	"strings"
	"xray-ui/util/json_util"
	"xray-ui/xray"
)

type Protocol string

const (
	VMess       Protocol = "vmess"
	VLESS       Protocol = "vless"
	Dokodemo    Protocol = "Dokodemo-door"
	Http        Protocol = "http"
	Trojan      Protocol = "trojan"
	Shadowsocks Protocol = "shadowsocks"
	Hysteria    Protocol = "hysteria"
	Anytls      Protocol = "anytls"
)

const (
	CoreXray    = "xray"
	CoreSingbox = "singbox"
)

type User struct {
	Id       int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Username string `json:"username"`
	Password string `json:"password"`
}
type VersionStatus struct {
	Id      int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Version string `json:"version"`
}
type Inbound struct {
	Id         int    `json:"id" form:"id" gorm:"primaryKey;autoIncrement"`
	UserId     int    `json:"-"`
	Up         int64  `json:"up" form:"up"`
	Down       int64  `json:"down" form:"down"`
	Total      int64  `json:"total" form:"total"`
	Remark     string `json:"remark" form:"remark"`
	Enable     bool   `json:"enable" form:"enable"`
	ExpiryTime int64  `json:"expiryTime" form:"expiryTime"`

	// config part
	Listen         string   `json:"listen" form:"listen"`
	Port           int      `json:"port" form:"port" gorm:"unique"`
	Protocol       Protocol `json:"protocol" form:"protocol"`
	Core           string   `json:"core" form:"core" gorm:"default:xray"`
	Settings       string   `json:"settings" form:"settings"`
	StreamSettings string   `json:"streamSettings" form:"streamSettings"`
	Tag            string   `json:"tag" form:"tag" gorm:"unique"`
	Sniffing       string   `json:"sniffing" form:"sniffing"`
}

// CoreForProtocol returns which proxy core serves the given protocol.
// anytls is only available in sing-box; every other protocol stays on xray.
func CoreForProtocol(p Protocol) string {
	if p == Anytls {
		return CoreSingbox
	}
	return CoreXray
}

// ResolvedCore returns the effective core for the inbound. The core is derived
// from the protocol so that legacy rows (empty Core) and mismatched values are
// always routed to a core that can actually serve the protocol.
func (i *Inbound) ResolvedCore() string {
	return CoreForProtocol(i.Protocol)
}

func (i *Inbound) NormalizeCore() {
	i.Core = i.ResolvedCore()
}

func (i *Inbound) IsSingbox() bool {
	return i.ResolvedCore() == CoreSingbox
}

func (i *Inbound) GenXrayInboundConfig() *xray.InboundConfig {
	listen := i.Listen
	if listen != "" {
		listen = fmt.Sprintf("\"%v\"", listen)
	}
	return &xray.InboundConfig{
		Listen:         json_util.RawMessage(listen),
		Port:           i.Port,
		Protocol:       string(i.Protocol),
		Settings:       json_util.RawMessage(i.Settings),
		StreamSettings: json_util.RawMessage(i.StreamSettings),
		Tag:            i.Tag,
		Sniffing:       json_util.RawMessage(i.Sniffing),
	}
}

// IsXrayProtocol reports whether the protocol is supported by the xray core.
func IsXrayProtocol(p Protocol) bool {
	switch p {
	case VMess, VLESS, Dokodemo, Http, Trojan, Shadowsocks, Hysteria:
		return true
	default:
		return false
	}
}

// NormalizeTag keeps tags consistent with the panel convention.
func (i *Inbound) NormalizeTag() {
	if strings.TrimSpace(i.Tag) == "" {
		i.Tag = fmt.Sprintf("inbound-%v", i.Port)
	}
}

type Setting struct {
	Id    int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Key   string `json:"key" form:"key"`
	Value string `json:"value" form:"value"`
}
