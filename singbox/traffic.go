package singbox

import "xray-ui/xray"

// Traffic 与 xray 内核共用同一结构，便于 InboundService.AddTraffic 统一入账。
type Traffic = xray.Traffic
