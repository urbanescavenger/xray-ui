package singbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"xray-ui/database/model"
	"xray-ui/util/json_util"
)

const (
	minAnytlsPasswordLen    = 16
	maxPaddingSchemeLines   = 64
	maxPaddingSchemeBytes   = 4096
	maxPaddingSchemeLineLen = 256
	maxPaddingValue         = 65535
)

type InboundConfig struct {
	Type          string               `json:"type"`
	Tag           string               `json:"tag"`
	Listen        string               `json:"listen,omitempty"`
	ListenPort    int                  `json:"listen_port"`
	Users         json_util.RawMessage `json:"users,omitempty"`
	TLS           json_util.RawMessage `json:"tls,omitempty"`
	PaddingScheme json_util.RawMessage `json:"padding_scheme,omitempty"`
}

func (c *InboundConfig) Equals(other *InboundConfig) bool {
	return c.Type == other.Type &&
		c.Tag == other.Tag &&
		c.Listen == other.Listen &&
		c.ListenPort == other.ListenPort &&
		bytes.Equal(c.Users, other.Users) &&
		bytes.Equal(c.TLS, other.TLS) &&
		bytes.Equal(c.PaddingScheme, other.PaddingScheme)
}

// 面板侧 anytls settings 约定（与前端 Inbound.AnyTLSSettings 对齐）：
//   {"users":[{"name":"...","password":"..."}],"paddingScheme":[...]}
type anytlsSettingsPayload struct {
	Users         []anytlsUserPayload `json:"users"`
	PaddingScheme json.RawMessage     `json:"paddingScheme,omitempty"`
}

type anytlsUserPayload struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

type anytlsUser struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

// 面板侧 anytls stream 沿用 xray streamSettings 结构，便于复用前端证书双格式组件：
//   {"network":"tcp","security":"tls","tlsSettings":{
//       "serverName":"...","alpn":["h2","http/1.1"],
//       "certificates":[{"certificateFile":"...","keyFile":"..."} or {"certificate":[...],"key":[...]}]}}
type anytlsStreamPayload struct {
	TLSSettings *anytlsTLSSettingsPayload `json:"tlsSettings"`
}

type anytlsTLSSettingsPayload struct {
	ServerName   string                    `json:"serverName"`
	ALPN         []string                  `json:"alpn"`
	Certificates []anytlsCertificatePayload `json:"certificates"`
}

type anytlsCertificatePayload struct {
	CertificateFile string          `json:"certificateFile"`
	KeyFile         string          `json:"keyFile"`
	Certificate     json.RawMessage `json:"certificate"`
	Key             json.RawMessage `json:"key"`
}

// rawPEMText 兼容 certificate/key 为字符串或按行字符串数组两种写法。
func rawPEMText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text
	}
	var lines []string
	if err := json.Unmarshal(raw, &lines); err == nil {
		return strings.Join(lines, "\n")
	}
	return ""
}

// validatePaddingScheme 校验 anytls paddingScheme 的结构与取值范围。
// sing-box 的 padding_scheme 为字符串数组（Listable[string]），每行格式：
//   stop=<1-255>
//   <包序号 0-255>=<c|min-max>[,<c|min-max>...]
// 填充长度在协议里是 uint16，因此单个范围不得超过 65535。
func validatePaddingScheme(raw json.RawMessage) error {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var lines []string
	if err := json.Unmarshal(raw, &lines); err != nil {
		var single string
		if err2 := json.Unmarshal(raw, &single); err2 != nil {
			return fmt.Errorf("paddingScheme 必须是字符串或字符串数组")
		}
		lines = strings.Split(single, "\n")
	}
	if len(lines) > maxPaddingSchemeLines {
		return fmt.Errorf("paddingScheme 行数过多（最多 %d 行）", maxPaddingSchemeLines)
	}
	hasStop := false
	totalLen := 0
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		totalLen += len(line)
		if totalLen > maxPaddingSchemeBytes || len(line) > maxPaddingSchemeLineLen {
			return fmt.Errorf("paddingScheme 内容过长")
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("paddingScheme 行格式无效: %s", line)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "stop" {
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 || n > 255 {
				return fmt.Errorf("paddingScheme stop 无效: %s", line)
			}
			hasStop = true
			continue
		}
		idx, err := strconv.Atoi(key)
		if err != nil || idx < 0 || idx > 255 {
			return fmt.Errorf("paddingScheme 包序号无效: %s", line)
		}
		if value == "" {
			return fmt.Errorf("paddingScheme 缺少填充范围: %s", line)
		}
		for _, token := range strings.Split(value, ",") {
			token = strings.TrimSpace(token)
			if token == "c" {
				continue
			}
			parts := strings.SplitN(token, "-", 2)
			if len(parts) != 2 {
				return fmt.Errorf("paddingScheme 填充范围无效: %s", line)
			}
			minVal, minErr := strconv.Atoi(strings.TrimSpace(parts[0]))
			maxVal, maxErr := strconv.Atoi(strings.TrimSpace(parts[1]))
			if minErr != nil || maxErr != nil || minVal < 1 || maxVal < minVal || maxVal > maxPaddingValue {
				return fmt.Errorf("paddingScheme 填充范围无效: %s", line)
			}
		}
	}
	if !hasStop {
		return fmt.Errorf("paddingScheme 缺少有效的 stop= 行")
	}
	return nil
}

// FromModelInbound converts a panel inbound into a sing-box anytls inbound.
func FromModelInbound(i *model.Inbound) (*InboundConfig, error) {
	if i.Protocol != model.Anytls {
		return nil, fmt.Errorf("sing-box 内核暂只支持 anytls 协议，当前为: %s", i.Protocol)
	}

	settings := anytlsSettingsPayload{}
	if text := strings.TrimSpace(i.Settings); text != "" && text != "null" {
		if err := json.Unmarshal([]byte(text), &settings); err != nil {
			return nil, fmt.Errorf("解析 anytls settings 失败: %w", err)
		}
	}

	users := make([]anytlsUser, 0, len(settings.Users))
	for _, u := range settings.Users {
		password := strings.TrimSpace(u.Password)
		if password == "" {
			continue
		}
		if len(password) < minAnytlsPasswordLen {
			name := strings.TrimSpace(u.Name)
			if name == "" {
				name = "user"
			}
			return nil, fmt.Errorf("anytls 入站端口 %d 用户 %s 的密码过短，至少需要 %d 位字符", i.Port, name, minAnytlsPasswordLen)
		}
		name := strings.TrimSpace(u.Name)
		if name == "" {
			name = "user"
		}
		users = append(users, anytlsUser{Name: name, Password: password})
	}
	if len(users) == 0 {
		return nil, fmt.Errorf("anytls 入站端口 %d 至少需要一个非空密码的用户", i.Port)
	}
	if len(settings.PaddingScheme) > 0 && strings.TrimSpace(string(settings.PaddingScheme)) != "null" {
		if err := validatePaddingScheme(settings.PaddingScheme); err != nil {
			return nil, fmt.Errorf("anytls 入站端口 %d %w", i.Port, err)
		}
	}
	usersJSON, err := json.Marshal(users)
	if err != nil {
		return nil, err
	}

	stream := anytlsStreamPayload{}
	if text := strings.TrimSpace(i.StreamSettings); text != "" && text != "null" {
		if err := json.Unmarshal([]byte(text), &stream); err != nil {
			return nil, fmt.Errorf("解析 anytls streamSettings 失败: %w", err)
		}
	}
	if stream.TLSSettings == nil {
		return nil, fmt.Errorf("anytls 入站端口 %d 缺少 TLS 配置", i.Port)
	}
	if len(stream.TLSSettings.Certificates) == 0 {
		return nil, fmt.Errorf("anytls 入站端口 %d 缺少证书配置", i.Port)
	}
	if len(stream.TLSSettings.Certificates) > 1 {
		return nil, fmt.Errorf("anytls 入站端口 %d 目前只支持单证书配置，当前配置了 %d 个", i.Port, len(stream.TLSSettings.Certificates))
	}
	cert := stream.TLSSettings.Certificates[0]

	tlsObj := map[string]interface{}{
		"enabled":     true,
		"min_version": "1.3",
	}
	if sni := strings.TrimSpace(stream.TLSSettings.ServerName); sni != "" {
		tlsObj["server_name"] = sni
	}
	alpn := make([]string, 0, len(stream.TLSSettings.ALPN))
	for _, item := range stream.TLSSettings.ALPN {
		if v := strings.TrimSpace(item); v != "" {
			alpn = append(alpn, v)
		}
	}
	if len(alpn) > 0 {
		tlsObj["alpn"] = alpn
	}

	certFile := strings.TrimSpace(cert.CertificateFile)
	keyFile := strings.TrimSpace(cert.KeyFile)
	if certFile != "" || keyFile != "" {
		// 路径模式：证书和密钥都必须是文件路径
		if certFile == "" || keyFile == "" {
			return nil, fmt.Errorf("anytls 入站端口 %d 路径模式下证书文件路径和密钥文件路径都必须填写", i.Port)
		}
		tlsObj["certificate_path"] = certFile
		tlsObj["key_path"] = keyFile
	} else {
		certPEM := rawPEMText(cert.Certificate)
		keyPEM := rawPEMText(cert.Key)
		if strings.TrimSpace(certPEM) == "" || strings.TrimSpace(keyPEM) == "" {
			return nil, fmt.Errorf("anytls 入站端口 %d 需要填写证书/密钥文件路径，或证书/密钥内容", i.Port)
		}
		tlsObj["certificate"] = certPEM
		tlsObj["key"] = keyPEM
	}

	tlsJSON, err := json.Marshal(tlsObj)
	if err != nil {
		return nil, err
	}

	tag := strings.TrimSpace(i.Tag)
	if tag == "" {
		tag = fmt.Sprintf("inbound-%d", i.Port)
	}

	listen := strings.TrimSpace(i.Listen)
	if listen == "" {
		// 面板“监听 IP 留空=全网卡”的语义；sing-box 空 listen 默认只绑 127.0.0.1
		listen = "0.0.0.0"
	}

	inbound := &InboundConfig{
		Type:       "anytls",
		Tag:        tag,
		Listen:     listen,
		ListenPort: i.Port,
		Users:      usersJSON,
		TLS:        tlsJSON,
	}
	if len(settings.PaddingScheme) > 0 && strings.TrimSpace(string(settings.PaddingScheme)) != "null" {
		inbound.PaddingScheme = json_util.RawMessage(settings.PaddingScheme)
	}
	return inbound, nil
}
