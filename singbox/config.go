package singbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"xray-ui/util/json_util"
)

type Config struct {
	Log          json_util.RawMessage `json:"log,omitempty"`
	DNS          json_util.RawMessage `json:"dns,omitempty"`
	Inbounds     []InboundConfig      `json:"inbounds"`
	Outbounds    json_util.RawMessage `json:"outbounds,omitempty"`
	Route        json_util.RawMessage `json:"route,omitempty"`
	Experimental json_util.RawMessage `json:"experimental,omitempty"`
}

// ValidateTemplateConfig 校验面板设置里的 sing-box 模板配置，强制要求：
//   - route.rules 中存在嗅探动作（否则按域名分流/拦截规则失效）
//   - route.rules 中存在拦截内网地址的规则（否则代理客户端可访问服务器内网/本机服务）
//   - v2ray_api.listen 仅监听回环地址（统计 gRPC 无鉴权）
func ValidateTemplateConfig(templateConfig string) error {
	cfg := &Config{}
	if err := json.Unmarshal([]byte(templateConfig), cfg); err != nil {
		return fmt.Errorf("sing-box 模板配置 JSON 无效: %w", err)
	}

	if len(cfg.Experimental) > 0 && strings.TrimSpace(string(cfg.Experimental)) != "null" {
		exp := struct {
			V2RayAPI *struct {
				Listen string `json:"listen"`
			} `json:"v2ray_api"`
		}{}
		if err := json.Unmarshal(cfg.Experimental, &exp); err != nil {
			return fmt.Errorf("sing-box 模板 experimental 配置无效: %w", err)
		}
		if exp.V2RayAPI != nil {
			listen := strings.TrimSpace(exp.V2RayAPI.Listen)
			if listen == "" {
				return fmt.Errorf("sing-box 模板 v2ray_api.listen 不能为空，请填写回环地址（如 127.0.0.1:10086）")
			}
			if !isLoopbackListen(listen) {
				return fmt.Errorf("sing-box 模板 v2ray_api.listen 必须监听回环地址（如 127.0.0.1:10086），当前为: %s", listen)
			}
		}
	}

	route := struct {
		Rules []map[string]json.RawMessage `json:"rules"`
	}{}
	if len(cfg.Route) > 0 && strings.TrimSpace(string(cfg.Route)) != "null" {
		if err := json.Unmarshal(cfg.Route, &route); err != nil {
			return fmt.Errorf("sing-box 模板 route 配置无效: %w", err)
		}
	}

	hasSniff := false
	hasRejectPrivate := false
	for _, rule := range route.Rules {
		action := rawJSONString(rule["action"])
		outbound := rawJSONString(rule["outbound"])
		ipIsPrivate := rawJSONBool(rule["ip_is_private"])
		if action == "sniff" {
			hasSniff = true
		}
		if ipIsPrivate && (action == "reject" || outbound == "block") {
			hasRejectPrivate = true
		}
	}
	if !hasSniff {
		return fmt.Errorf("sing-box 模板 route.rules 缺少嗅探动作，请在规则最前面添加 {\"action\": \"sniff\"}（可加 timeout）")
	}
	if !hasRejectPrivate {
		return fmt.Errorf("sing-box 模板 route.rules 缺少内网地址拦截规则，请添加 {\"ip_is_private\": true, \"action\": \"reject\"}")
	}
	return nil
}

func rawJSONString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

func rawJSONBool(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false
	}
	return b
}

func isLoopbackListen(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		host = strings.Trim(listen, "[]")
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c *Config) Equals(other *Config) bool {
	if len(c.Inbounds) != len(other.Inbounds) {
		return false
	}
	for i := range c.Inbounds {
		if !c.Inbounds[i].Equals(&other.Inbounds[i]) {
			return false
		}
	}
	return bytes.Equal(c.DNS, other.DNS) &&
		bytes.Equal(c.Log, other.Log) &&
		bytes.Equal(c.Outbounds, other.Outbounds) &&
		bytes.Equal(c.Route, other.Route) &&
		bytes.Equal(c.Experimental, other.Experimental)
}
