package job

import "xray-ui/web/service"

type CheckSingboxRunningJob struct {
	singboxService service.SingboxService

	checkTime int
}

func NewCheckSingboxRunningJob() *CheckSingboxRunningJob {
	return new(CheckSingboxRunningJob)
}

func (j *CheckSingboxRunningJob) Run() {
	if j.singboxService.IsSingboxRunning() {
		j.checkTime = 0
		return
	}
	j.checkTime++
	if j.checkTime < 2 {
		return
	}
	j.singboxService.SetToNeedRestart()
}
