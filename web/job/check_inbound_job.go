package job

import (
	"xray-ui/logger"
	"xray-ui/web/service"
)

type CheckInboundJob struct {
	xrayService    service.XrayService
	singboxService service.SingboxService
	inboundService service.InboundService
}

func NewCheckInboundJob() *CheckInboundJob {
	return new(CheckInboundJob)
}

func (j *CheckInboundJob) Run() {
	count, err := j.inboundService.DisableInvalidInbounds()
	if err != nil {
		logger.Warning("disable invalid inbounds err:", err)
	} else if count > 0 {
		logger.Debugf("disabled %v inbounds", count)
		j.xrayService.SetToNeedRestart()
		j.singboxService.SetToNeedRestart()
	}
}
