package service

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"xray-ui/database/model"
	"xray-ui/logger"
	"xray-ui/singbox"
	"xray-ui/xray"

	"go.uber.org/atomic"
)

// sing-box 统计 API（experimental.v2ray_api）的回环端口从 11000 起分配。
// 面板旧默认 10086 会与 xray relay dokodemo 惯用的 10080-10099 撞号，
// 因此生成配置时除避开模板端口外，还会避开所有入站已占用的端口。
const (
	singboxStatsPortBase = 11000
	singboxStatsPortMax  = 11999
)

var sb *singbox.Process
var sbLock sync.Mutex
var isNeedSingboxRestart atomic.Bool
var singboxResult string

type SingboxService struct {
	inboundService InboundService
	settingService SettingService
}

func (s *SingboxService) IsSingboxRunning() bool {
	return sb != nil && sb.IsRunning()
}

func (s *SingboxService) GetSingboxErr() error {
	if sb == nil {
		return nil
	}
	return sb.GetErr()
}

func (s *SingboxService) GetSingboxResult() string {
	if singboxResult != "" {
		return singboxResult
	}
	if s.IsSingboxRunning() {
		return ""
	}
	if sb == nil {
		return ""
	}
	singboxResult = sb.GetResult()
	return singboxResult
}

func (s *SingboxService) GetSingboxVersion() string {
	if sb != nil {
		return sb.GetVersion()
	}
	if version := singbox.GetBinaryVersion(); version != "" {
		return version
	}
	return "Unknown"
}

func (s *SingboxService) GetSingboxConfig() (*singbox.Config, error) {
	templateConfig, err := s.settingService.GetSingboxConfigTemplate()
	if err != nil {
		return nil, err
	}

	config := &singbox.Config{}
	if err = json.Unmarshal([]byte(templateConfig), config); err != nil {
		return nil, err
	}
	if config.Inbounds == nil {
		config.Inbounds = make([]singbox.InboundConfig, 0)
	}

	inbounds, err := s.inboundService.GetAllInbounds()
	if err != nil {
		return nil, err
	}
	usedPorts := make(map[int]bool, len(inbounds))
	for _, inbound := range inbounds {
		if inbound.Port > 0 {
			usedPorts[inbound.Port] = true
		}
	}
	tags := make([]string, 0)
	for _, inbound := range inbounds {
		if !inbound.Enable || inbound.ResolvedCore() != model.CoreSingbox {
			continue
		}
		inboundConfig, err := singbox.FromModelInbound(inbound)
		if err != nil {
			return nil, err
		}
		config.Inbounds = append(config.Inbounds, *inboundConfig)
		tags = append(tags, inboundConfig.Tag)
	}

	if err = updateSingboxStatsInbounds(config, tags, usedPorts); err != nil {
		return nil, err
	}
	return config, nil
}

// updateSingboxStatsInbounds 把启用的 sing-box 入站 tag 写入 experimental.v2ray_api.stats.inbounds，
// 保留模板里其它 experimental 字段不被覆盖；统计端口的冲突规避见 resolveSingboxStatsListen。
func updateSingboxStatsInbounds(config *singbox.Config, tags []string, usedPorts map[int]bool) error {
	exp := map[string]interface{}{}
	if text := string(config.Experimental); text != "" && text != "null" {
		if err := json.Unmarshal(config.Experimental, &exp); err != nil {
			return err
		}
	}
	apiRaw, ok := exp["v2ray_api"].(map[string]interface{})
	if !ok {
		apiRaw = map[string]interface{}{}
		exp["v2ray_api"] = apiRaw
	}
	listen, _ := apiRaw["listen"].(string)
	apiRaw["listen"] = resolveSingboxStatsListen(listen, usedPorts)
	statsRaw, ok := apiRaw["stats"].(map[string]interface{})
	if !ok {
		statsRaw = map[string]interface{}{}
	}
	statsRaw["enabled"] = true
	statsRaw["inbounds"] = tags
	apiRaw["stats"] = statsRaw

	data, err := json.Marshal(exp)
	if err != nil {
		return err
	}
	config.Experimental = data
	return nil
}

// resolveSingboxStatsListen 决定最终写入 experimental.v2ray_api.listen 的地址：
// 模板端口没被占用且当前能绑定就沿用，否则从 11000 起挑第一个可用端口。
// 统计 API 无鉴权，主机部分始终沿用模板里的回环地址（保存模板时已校验）。
func resolveSingboxStatsListen(templateListen string, usedPorts map[int]bool) string {
	host := "127.0.0.1"
	templatePort := 0
	if listen := strings.TrimSpace(templateListen); listen != "" {
		if h, p, err := net.SplitHostPort(listen); err == nil {
			// 老模板可能绕过保存校验写了非回环地址，统计 API 无鉴权，这里强制收回回环
			if isLoopbackHost(h) {
				host = h
			}
			if n, err := strconv.Atoi(p); err == nil {
				templatePort = n
			}
		}
	}
	if templatePort > 0 && singboxStatsPortUsable(host, templatePort, usedPorts) {
		return net.JoinHostPort(host, strconv.Itoa(templatePort))
	}
	for port := singboxStatsPortBase; port <= singboxStatsPortMax; port++ {
		if !singboxStatsPortUsable(host, port, usedPorts) {
			continue
		}
		if templatePort > 0 {
			logger.Infof("sing-box 统计端口 %v 被占用，自动改用 %v", templatePort, port)
		}
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
	if templatePort <= 0 {
		templatePort = singboxStatsPortBase
	}
	return net.JoinHostPort(host, strconv.Itoa(templatePort))
}

// singboxStatsPortUsable 判断端口能否给统计 API 用：未被入站占用，且此刻能绑定。
// 正在运行的 sing-box 自己占着的端口视为可用——重启时会先释放。
func singboxStatsPortUsable(host string, port int, usedPorts map[int]bool) bool {
	if usedPorts[port] {
		return false
	}
	if sb != nil && sb.IsRunning() && sb.GetAPIPort() == port {
		return true
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = listener.Close()
	return true
}

func isLoopbackHost(host string) bool {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *SingboxService) GetSingboxTraffic() ([]*xray.Traffic, error) {
	if !s.IsSingboxRunning() {
		return nil, errors.New("sing-box is not running")
	}
	return sb.GetTraffic(true)
}

func (s *SingboxService) RestartSingbox(isForce bool) error {
	sbLock.Lock()
	defer sbLock.Unlock()
	logger.Debug("restart sing-box, force:", isForce)

	config, err := s.GetSingboxConfig()
	if err != nil {
		return err
	}

	if len(config.Inbounds) == 0 {
		if sb != nil && sb.IsRunning() {
			if stopErr := sb.Stop(); stopErr != nil {
				logger.Debug("stop idle sing-box failed:", stopErr)
			}
			sb = nil
		}
		return nil
	}

	if _, statErr := os.Stat(singbox.GetBinaryPath()); statErr != nil {
		return nil
	}

	if sb != nil && sb.IsRunning() {
		if !isForce && sb.GetConfig().Equals(config) {
			logger.Debug("not need to restart sing-box")
			return nil
		}
	}

	// 先让 sing-box 自己校验新配置，校验不通过就保留当前运行中的核心
	if err = singbox.CheckConfig(config); err != nil {
		return err
	}

	if sb != nil && sb.IsRunning() {
		if stopErr := sb.Stop(); stopErr != nil {
			logger.Debug("stop sing-box before restart failed:", stopErr)
		}
	}

	sb = singbox.NewProcess(config)
	singboxResult = ""
	return sb.Start()
}

func (s *SingboxService) StopSingbox() error {
	sbLock.Lock()
	defer sbLock.Unlock()
	logger.Debug("stop sing-box")
	if s.IsSingboxRunning() {
		return sb.Stop()
	}
	return errors.New("sing-box is not running")
}

func (s *SingboxService) SetToNeedRestart() {
	isNeedSingboxRestart.Store(true)
}

func (s *SingboxService) IsNeedRestartAndSetFalse() bool {
	return isNeedSingboxRestart.CompareAndSwap(true, false)
}
