package job

import (
	"xray-ui/logger"
	"xray-ui/web/service"
)

type SingboxTrafficJob struct {
	singboxService service.SingboxService
	inboundService service.InboundService
}

func NewSingboxTrafficJob() *SingboxTrafficJob {
	return new(SingboxTrafficJob)
}

func (j *SingboxTrafficJob) Run() {
	if !j.singboxService.IsSingboxRunning() {
		return
	}
	traffics, err := j.singboxService.GetSingboxTraffic()
	if err != nil {
		logger.Warning("get sing-box traffic failed:", err)
		return
	}
	err = j.inboundService.AddTraffic(traffics)
	if err != nil {
		logger.Warning("add sing-box traffic failed:", err)
	}
}
