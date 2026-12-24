package service

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"xray-ui/database/model"
	"xray-ui/logger"
	"xray-ui/singbox"
	"xray-ui/xray"

	"go.uber.org/atomic"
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
	if sb == nil {
		return "Unknown"
	}
	return sb.GetVersion()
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

	if err = updateSingboxStatsInbounds(config, tags); err != nil {
		return nil, err
	}
	return config, nil
}

// updateSingboxStatsInbounds 把启用的 sing-box 入站 tag 写入 experimental.v2ray_api.stats.inbounds，
// 保留模板里其它 experimental 字段不被覆盖。
func updateSingboxStatsInbounds(config *singbox.Config, tags []string) error {
	exp := map[string]interface{}{}
	if text := string(config.Experimental); text != "" && text != "null" {
		if err := json.Unmarshal(config.Experimental, &exp); err != nil {
			return err
		}
	}
	apiRaw, ok := exp["v2ray_api"].(map[string]interface{})
	if !ok {
		apiRaw = map[string]interface{}{"listen": "127.0.0.1:10086"}
		exp["v2ray_api"] = apiRaw
	}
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
