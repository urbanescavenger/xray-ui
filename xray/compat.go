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

// Xray-core 在 2026-11-27 的 #7505（Config: Remove legacy nested format in every
// proxy outbound）里移除了 vmess/vless 出站的嵌套容器 settings.vnext，只接受扁平
// 写法（address / port / id ... 直接写在 settings 里）。这个改动最早出现在
// v26.12.22 这个发行版里（v26.11.9 发布于移除之前），模板里如果还留着 vnext，
// 内核启动后立刻退出，日志只有一行：
//
//	The feature VMess outbound "settings.vnext" has been removed and migrated to
//	flat "settings" ("address", "port", ... directly in "settings").
//
// 面板自己只生成入站：outbounds 整段是模板原样透传的，所以这种写法只可能来自手抄或
// 复制的模板（media/xray.json 这个示例此前一直是旧写法）。提前检查能把「内核起不
// 来」变成一条说清怎么改的报错。
//
// 阈值只用来决定「要不要报错」：vnext 在更老的内核上仍然合法，扁平写法则从
// v25.10.15（2025-09-11 #5124）起就支持，两种写法的支持区间只在 25.10.15 ~ 26.11.9
// 之间重叠。
var legacyVNextRemovedIn = [3]int{26, 12, 22}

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

// supportsLegacyVNext 判断该版本的内核是否还接受已被移除的 vnext 容器。
// 版本未知（二进制缺失、输出无法解析）时按「支持」处理，避免误伤旧内核或挡住恢复路径。
func supportsLegacyVNext(coreVersion string) bool {
	version, ok := parseVersion(coreVersion)
	if !ok {
		return true
	}
	for i := 0; i < len(legacyVNextRemovedIn); i++ {
		if version[i] != legacyVNextRemovedIn[i] {
			return version[i] < legacyVNextRemovedIn[i]
		}
	}
	return false
}

// legacyVNextOutbounds 列出仍然带 settings.vnext 的 vmess/vless 出站，
// 以 "tag(protocol)" 的形式返回，便于直接写进报错信息。
func legacyVNextOutbounds(outbounds json_util.RawMessage) []string {
	if len(outbounds) == 0 {
		return nil
	}
	var list []struct {
		Tag      string          `json:"tag"`
		Protocol string          `json:"protocol"`
		Settings json.RawMessage `json:"settings"`
	}
	if err := json.Unmarshal(outbounds, &list); err != nil {
		return nil
	}
	var found []string
	for i, outbound := range list {
		protocol := strings.ToLower(strings.TrimSpace(outbound.Protocol))
		if protocol != "vmess" && protocol != "vless" {
			continue
		}
		if len(outbound.Settings) == 0 || string(outbound.Settings) == "null" {
			continue
		}
		var settings struct {
			VNext json.RawMessage `json:"vnext"`
		}
		if err := json.Unmarshal(outbound.Settings, &settings); err != nil {
			continue
		}
		if len(settings.VNext) == 0 || string(settings.VNext) == "null" {
			continue
		}
		tag := strings.TrimSpace(outbound.Tag)
		if tag == "" {
			tag = fmt.Sprintf("outbounds[%d]", i)
		}
		found = append(found, fmt.Sprintf("%s(%s)", tag, protocol))
	}
	return found
}

// CheckOutboundCompatibility 在 outbounds 仍使用已被内核移除的 vnext 写法时返回一条
// 可操作的错误。coreVersion 传空串表示现场探测已安装的内核版本。
func CheckOutboundCompatibility(outbounds json_util.RawMessage, coreVersion string) error {
	found := legacyVNextOutbounds(outbounds)
	if len(found) == 0 {
		return nil
	}
	if strings.TrimSpace(coreVersion) == "" {
		coreVersion = GetBinaryVersion()
	}
	if supportsLegacyVNext(coreVersion) {
		return nil
	}
	return fmt.Errorf("出站 %s 仍在使用 Xray-core %s 已移除的 settings.vnext 写法，内核会直接拒绝启动。"+
		"请把 vnext[0] 里的 address、port 和 users[0] 里的 id（vless 还带 encryption、flow）直接写进该出站的 settings，"+
		`例如 "settings": {"address": "example.com", "port": 443, "id": "<uuid>", "encryption": "none"}；`+
		"示例见 media/xray.json", strings.Join(found, ", "), coreVersion)
}
