package xray

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"xray-ui/util/json_util"
)

// vless / vmess 出站的写法在 2025~2026 之间换过一次血，下面这张表是拿官方二进制
// 实测出来的（每个格子都用 `xray run -test` 跑完整配置构建，不是看文档猜的）：
//
//	版本         vless 扁平   vless vnext   vmess 扁平   vmess vnext
//	v25.9.5        不支持        支持          不支持        支持
//	v25.9.11       支持          支持          不支持        支持
//	v25.10.15      支持          支持          支持          支持
//	v26.11.9       支持          支持          支持          支持
//	v26.12.22      支持        已移除         支持        已移除
//
// 即：扁平写法（address / port / id 直接写在 settings 里）vless 从 v25.9.11 起、
// vmess 从 v25.10.15 起才认识；嵌套的 settings.vnext 从 v26.12.22 起被上游移除
// （2026-11-27 #7505）。两边都认的重叠区只有 v25.10.15 ~ v26.11.9。
//
// 面板自己只生成入站，outbounds 整段是模板原样透传的，所以这里只负责在两头顶上
// 报错：新内核配旧写法、老内核配新写法，都会让内核拒绝启动或建出空出站：
//
//	The feature VMess outbound "settings.vnext" has been removed and migrated to
//	flat "settings" ("address", "port", ... directly in "settings").
//	infra/conf: 0 VMess receiver configured
var (
	legacyVNextRemovedIn = [3]int{26, 12, 22}
	flatSettingsSince    = map[string][3]int{
		"vless": {25, 9, 11},
		"vmess": {25, 10, 15},
	}
)

var binaryVersionRegex = regexp.MustCompile(`^\s*Xray\s+v?([0-9][0-9.]*)`)

// GetBinaryVersion 返回当前内核版本（如 "26.12.31"），取不到时返回空串。
// 与 Process.GetVersion 不同，它不需要进程在运行，因此可以在（重）启动内核之前调用。
func GetBinaryVersion() string {
	out, err := exec.Command(GetBinaryPath(), "-version").Output()
	if err != nil {
		return ""
	}
	if match := binaryVersionRegex.FindSubmatch(out); len(match) >= 2 {
		return string(match[1])
	}
	return ""
}

// parseVersion 把 "26.12.31" 解析成 [26 12 31]，段数不足时补零（"1.8" -> [1 8 0]）。
func parseVersion(text string) ([3]int, bool) {
	var version [3]int
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(text, "v")
	text = strings.TrimPrefix(text, "V")
	if text == "" {
		return version, false
	}
	parts := strings.Split(text, ".")
	if len(parts) > len(version) {
		parts = parts[:len(version)]
	}
	for i, part := range parts {
		number, err := strconv.Atoi(part)
		if err != nil || number < 0 {
			return version, false
		}
		version[i] = number
	}
	return version, true
}

func compareVersion(a, b [3]int) int {
	for i := 0; i < len(a); i++ {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func formatVersion(v [3]int) string {
	return fmt.Sprintf("v%d.%d.%d", v[0], v[1], v[2])
}

// CheckOutboundCompatibility 检查每个 vmess/vless 出站的写法和当前内核是否匹配，
// 不匹配时返回一条说清怎么改的错误。coreVersion 传空串表示现场探测已安装的内核。
//
// 内核版本取不到时一律放行：宁可不报，也不能把本来能跑的配置挡在门外。
func CheckOutboundCompatibility(outbounds json_util.RawMessage, coreVersion string) error {
	if len(outbounds) == 0 {
		return nil
	}
	var list []struct {
		Tag      string                     `json:"tag"`
		Protocol string                     `json:"protocol"`
		Settings map[string]json.RawMessage `json:"settings"`
	}
	if err := json.Unmarshal(outbounds, &list); err != nil {
		// outbounds 本身不是合法数组，交给内核和原有校验去报，这里不添乱
		return nil
	}
	if strings.TrimSpace(coreVersion) == "" {
		coreVersion = GetBinaryVersion()
	}
	version, known := parseVersion(coreVersion)
	if !known {
		return nil
	}

	var legacy, flatTooOld []string
	for i, outbound := range list {
		protocol := strings.ToLower(strings.TrimSpace(outbound.Protocol))
		flatSince, ok := flatSettingsSince[protocol]
		if !ok {
			continue
		}
		tag := strings.TrimSpace(outbound.Tag)
		if tag == "" {
			tag = fmt.Sprintf("outbounds[%d]", i)
		}
		if _, hasVNext := outbound.Settings["vnext"]; hasVNext {
			if compareVersion(version, legacyVNextRemovedIn) >= 0 {
				legacy = append(legacy, fmt.Sprintf("%s(%s)", tag, protocol))
			}
			continue
		}
		if _, hasAddress := outbound.Settings["address"]; hasAddress {
			if compareVersion(version, flatSince) < 0 {
				flatTooOld = append(flatTooOld, fmt.Sprintf("%s(%s 需 ≥ %s)", tag, protocol, formatVersion(flatSince)))
			}
		}
	}

	switch {
	case len(legacy) > 0:
		return fmt.Errorf("出站 %s 仍在用嵌套的 settings.vnext 写法，Xray-core %s 起已将它移除，"+
			"内核会直接拒绝启动。请改成扁平写法：把 vnext[0] 的 address、port 和 users[0] 的 id"+
			"（vless 还要 encryption、flow）直接写进该出站的 settings，例如 "+
			`"settings": {"address": "example.com", "port": 443, "id": "<uuid>", "encryption": "none"}`+
			"；示例见 media/xray.json",
			strings.Join(legacy, ", "), formatVersion(legacyVNextRemovedIn))
	case len(flatTooOld) > 0:
		return fmt.Errorf("出站 %s 用的是扁平写法，但当前内核 %s 太老：扁平出站 vless 从 v25.9.11 起、"+
			"vmess 从 v25.10.15 起才支持，老内核会忽略这些字段并建出空出站"+
			`（报 "0 VMess receiver configured" 之类）。请升级内核，或把该出站改回 settings.vnext 写法`,
			strings.Join(flatTooOld, ", "), coreVersion)
	}
	return nil
}
