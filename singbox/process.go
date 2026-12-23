package singbox

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"xray-ui/util/common"

	"github.com/Workiva/go-datastructures/queue"
	statsservice "github.com/xtls/xray-core/app/stats/command"
	"google.golang.org/grpc"
)

var trafficRegex = regexp.MustCompile("(inbound|outbound)>>>([^>]+)>>>traffic>>>(downlink|uplink)")
var versionRegex = regexp.MustCompile(`sing-box version\s+([^\s]+)`)

// sing-box 的 v2ray_api 使用 v2ray 的 stats 服务名，与 xray 的 grpc 路径不同，
// 但消息字段完全一致，因此复用 xray 生成的 protobuf 消息，仅手写方法路径。
const singboxQueryStatsMethod = "/v2ray.core.app.stats.command.StatsService/QueryStats"

func GetBinaryName() string {
	return fmt.Sprintf("sing-box-%s-%s", runtime.GOOS, runtime.GOARCH)
}

func GetBinaryPath() string {
	return "bin/" + GetBinaryName()
}

func GetConfigPath() string {
	return "bin/sing-box-config.json"
}

func stopProcess(p *Process) {
	p.Stop()
}

type Process struct {
	*process
}

func NewProcess(config *Config) *Process {
	p := &Process{newProcess(config)}
	runtime.SetFinalizer(p, stopProcess)
	return p
}

type process struct {
	cmd *exec.Cmd

	version string
	apiPort int

	config  *Config
	lines   *queue.Queue
	exitErr error
}

func newProcess(config *Config) *process {
	return &process{
		version: "Unknown",
		config:  config,
		lines:   queue.New(100),
	}
}

func (p *process) IsRunning() bool {
	if p.cmd == nil || p.cmd.Process == nil {
		return false
	}
	if p.cmd.ProcessState == nil {
		return true
	}
	return false
}

func (p *process) GetErr() error {
	return p.exitErr
}

func (p *process) GetResult() string {
	if p.lines.Empty() && p.exitErr != nil {
		return p.exitErr.Error()
	}
	items, _ := p.lines.TakeUntil(func(item interface{}) bool {
		return true
	})
	lines := make([]string, 0, len(items))
	for _, item := range items {
		lines = append(lines, item.(string))
	}
	return strings.Join(lines, "\n")
}

func (p *process) GetVersion() string {
	return p.version
}

func (p *Process) GetAPIPort() int {
	return p.apiPort
}

func (p *Process) GetConfig() *Config {
	return p.config
}

func (p *process) refreshAPIPort() {
	exp := struct {
		V2RayAPI *struct {
			Listen string `json:"listen"`
		} `json:"v2ray_api"`
	}{}
	if len(p.config.Experimental) > 0 {
		_ = json.Unmarshal(p.config.Experimental, &exp)
	}
	if exp.V2RayAPI == nil || strings.TrimSpace(exp.V2RayAPI.Listen) == "" {
		return
	}
	_, portStr, err := net.SplitHostPort(strings.TrimSpace(exp.V2RayAPI.Listen))
	if err != nil {
		return
	}
	if port, err := strconv.Atoi(portStr); err == nil {
		p.apiPort = port
	}
}

func (p *process) refreshVersion() {
	cmd := exec.Command(GetBinaryPath(), "version")
	data, err := cmd.Output()
	if err != nil {
		p.version = "Unknown"
		return
	}
	if match := versionRegex.FindSubmatch(data); len(match) >= 2 {
		p.version = string(match[1])
		return
	}
	p.version = "Unknown"
}

func (p *process) Start() (err error) {
	if p.IsRunning() {
		return errors.New("sing-box is already running")
	}

	defer func() {
		if err != nil {
			p.exitErr = err
		}
	}()

	data, err := json.MarshalIndent(p.config, "", "  ")
	if err != nil {
		return common.NewErrorf("生成 sing-box 配置文件失败: %v", err)
	}
	configPath := GetConfigPath()
	configDir := filepath.Dir(configPath)
	if err = os.MkdirAll(configDir, fs.ModePerm); err != nil {
		return common.NewErrorf("创建配置目录失败: %v", err)
	}
	if err = os.WriteFile(configPath, data, 0644); err != nil {
		return common.NewErrorf("写入配置文件失败: %v", err)
	}

	cmd := exec.Command(GetBinaryPath(), "run", "-c", configPath)
	p.cmd = cmd

	stdReader, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	errReader, err := cmd.StderrPipe()
	if err != nil {
		return err
	}

	capture := func(readerCloser interface {
		Read([]byte) (int, error)
		Close() error
	}) {
		defer func() {
			common.Recover("")
			readerCloser.Close()
		}()
		reader := bufio.NewReaderSize(readerCloser, 8192)
		for {
			line, _, readErr := reader.ReadLine()
			if readErr != nil {
				return
			}
			if p.lines.Len() >= 100 {
				p.lines.Get(1)
			}
			p.lines.Put(string(line))
		}
	}
	go capture(stdReader)
	go capture(errReader)

	go func() {
		if runErr := cmd.Run(); runErr != nil {
			p.exitErr = runErr
		}
	}()

	p.refreshVersion()
	p.refreshAPIPort()

	return nil
}

func (p *process) Stop() error {
	if !p.IsRunning() {
		return errors.New("sing-box is not running")
	}
	return p.cmd.Process.Signal(syscall.SIGTERM)
}

func (p *process) GetTraffic(reset bool) ([]*Traffic, error) {
	if p.apiPort == 0 {
		return nil, common.NewError("sing-box api port wrong:", p.apiPort)
	}
	conn, err := grpc.Dial(fmt.Sprintf("127.0.0.1:%v", p.apiPort), grpc.WithInsecure())
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second*10)
	defer cancel()
	request := &statsservice.QueryStatsRequest{
		Reset_: reset,
	}
	resp := &statsservice.QueryStatsResponse{}
	if err := conn.Invoke(ctx, singboxQueryStatsMethod, request, resp); err != nil {
		return nil, err
	}

	tagTrafficMap := map[string]*Traffic{}
	traffics := make([]*Traffic, 0)
	for _, stat := range resp.GetStat() {
		matchs := trafficRegex.FindStringSubmatch(stat.Name)
		if len(matchs) < 4 {
			continue
		}
		isInbound := matchs[1] == "inbound"
		tag := matchs[2]
		isDown := matchs[3] == "downlink"
		if tag == "api" {
			continue
		}
		traffic, ok := tagTrafficMap[tag]
		if !ok {
			traffic = &Traffic{
				IsInbound: isInbound,
				Tag:       tag,
			}
			tagTrafficMap[tag] = traffic
			traffics = append(traffics, traffic)
		}
		if isDown {
			traffic.Down = stat.Value
		} else {
			traffic.Up = stat.Value
		}
	}

	return traffics, nil
}
