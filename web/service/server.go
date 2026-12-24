package service

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"xray-ui/config"
	"xray-ui/database"
	"xray-ui/logger"
	"xray-ui/singbox"
	"xray-ui/util/common"
	"xray-ui/util/sys"
	"xray-ui/xray"

	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/host"
	"github.com/shirou/gopsutil/v3/load"
	"github.com/shirou/gopsutil/v3/mem"
	gopsutilnet "github.com/shirou/gopsutil/v3/net"
)

type ProcessState string

const (
	Running ProcessState = "running"
	Stop    ProcessState = "stop"
	Error   ProcessState = "error"
)

type Status struct {
	T   time.Time `json:"-"`
	Cpu float64   `json:"cpu"`
	Mem struct {
		Current uint64 `json:"current"`
		Total   uint64 `json:"total"`
	} `json:"mem"`
	Swap struct {
		Current uint64 `json:"current"`
		Total   uint64 `json:"total"`
	} `json:"swap"`
	Disk struct {
		Current uint64 `json:"current"`
		Total   uint64 `json:"total"`
	} `json:"disk"`
	Xray struct {
		State    ProcessState `json:"state"`
		ErrorMsg string       `json:"errorMsg"`
		Version  string       `json:"version"`
	} `json:"xray"`
	Singbox struct {
		State    ProcessState `json:"state"`
		ErrorMsg string       `json:"errorMsg"`
		Version  string       `json:"version"`
	} `json:"singbox"`
	Uptime   uint64    `json:"uptime"`
	Loads    []float64 `json:"loads"`
	TcpCount int       `json:"tcpCount"`
	UdpCount int       `json:"udpCount"`
	NetIO    struct {
		Up   uint64 `json:"up"`
		Down uint64 `json:"down"`
	} `json:"netIO"`
	NetTraffic struct {
		Sent uint64 `json:"sent"`
		Recv uint64 `json:"recv"`
	} `json:"netTraffic"`
}

type Release struct {
	TagName string `json:"tag_name"`
}

type ServerService struct {
	xrayService    XrayService
	singboxService SingboxService
	inboundService InboundService
}

func (s *ServerService) GetStatus(lastStatus *Status) *Status {
	now := time.Now()
	status := &Status{
		T: now,
	}

	percents, err := cpu.Percent(0, false)
	if err != nil {
		logger.Warning("get cpu percent failed:", err)
	} else {
		status.Cpu = percents[0]
	}

	upTime, err := host.Uptime()
	if err != nil {
		logger.Warning("get uptime failed:", err)
	} else {
		status.Uptime = upTime
	}

	memInfo, err := mem.VirtualMemory()
	if err != nil {
		logger.Warning("get virtual memory failed:", err)
	} else {
		status.Mem.Current = memInfo.Used
		status.Mem.Total = memInfo.Total
	}

	swapInfo, err := mem.SwapMemory()
	if err != nil {
		logger.Warning("get swap memory failed:", err)
	} else {
		status.Swap.Current = swapInfo.Used
		status.Swap.Total = swapInfo.Total
	}

	distInfo, err := disk.Usage("/")
	if err != nil {
		logger.Warning("get dist usage failed:", err)
	} else {
		status.Disk.Current = distInfo.Used
		status.Disk.Total = distInfo.Total
	}

	avgState, err := load.Avg()
	if err != nil {
		logger.Warning("get load avg failed:", err)
	} else {
		status.Loads = []float64{avgState.Load1, avgState.Load5, avgState.Load15}
	}

	ioStats, err := gopsutilnet.IOCounters(false)
	if err != nil {
		logger.Warning("get io counters failed:", err)
	} else if len(ioStats) > 0 {
		ioStat := ioStats[0]
		status.NetTraffic.Sent = ioStat.BytesSent
		status.NetTraffic.Recv = ioStat.BytesRecv

		if lastStatus != nil {
			duration := now.Sub(lastStatus.T)
			seconds := float64(duration) / float64(time.Second)
			up := uint64(float64(status.NetTraffic.Sent-lastStatus.NetTraffic.Sent) / seconds)
			down := uint64(float64(status.NetTraffic.Recv-lastStatus.NetTraffic.Recv) / seconds)
			status.NetIO.Up = up
			status.NetIO.Down = down
		}
	} else {
		logger.Warning("can not find io counters")
	}

	status.TcpCount, err = sys.GetTCPCount()
	if err != nil {
		logger.Warning("get tcp connections failed:", err)
	}

	status.UdpCount, err = sys.GetUDPCount()
	if err != nil {
		logger.Warning("get udp connections failed:", err)
	}

	if s.xrayService.IsXrayRunning() {
		status.Xray.State = Running
		status.Xray.ErrorMsg = ""
	} else {
		err := s.xrayService.GetXrayErr()
		if err != nil {
			status.Xray.State = Error
		} else {
			status.Xray.State = Stop
		}
		status.Xray.ErrorMsg = s.xrayService.GetXrayResult()
	}
	status.Xray.Version = s.xrayService.GetXrayVersion()

	if s.singboxService.IsSingboxRunning() {
		status.Singbox.State = Running
		status.Singbox.ErrorMsg = ""
	} else {
		err := s.singboxService.GetSingboxErr()
		if err != nil {
			status.Singbox.State = Error
		} else {
			status.Singbox.State = Stop
		}
		status.Singbox.ErrorMsg = s.singboxService.GetSingboxResult()
	}
	status.Singbox.Version = s.singboxService.GetSingboxVersion()

	return status
}

func (s *ServerService) GetXrayVersions() ([]string, error) {
	url := "https://api.github.com/repos/XTLS/Xray-core/releases"
	resp, err := common.HttpGetWithDNSFallback(url)
	if err != nil {
		return nil, err
	}

	defer resp.Body.Close()
	buffer := bytes.NewBuffer(make([]byte, 8192))
	buffer.Reset()
	_, err = buffer.ReadFrom(resp.Body)
	if err != nil {
		return nil, err
	}

	releases := make([]Release, 0)
	err = json.Unmarshal(buffer.Bytes(), &releases)
	if err != nil {
		return nil, err
	}
	versions := make([]string, 0, len(releases))
	for _, release := range releases {
		versions = append(versions, release.TagName)
	}
	return versions, nil
}

func (s *ServerService) StopXrayService() (string error) {

	err := s.xrayService.StopXray()
	if err != nil {
		logger.Error("stop xray failed:", err)
		return err
	}

	return nil
}

func (s *ServerService) RestartXrayService() (string error) {

	s.xrayService.StopXray()
	defer func() {
		err := s.xrayService.RestartXray(true)
		if err != nil {
			logger.Error("start xray failed:", err)
		}
	}()

	return nil
}

func (s *ServerService) StopSingboxService() error {
	if err := s.singboxService.StopSingbox(); err != nil {
		logger.Error("stop sing-box failed:", err)
		return err
	}
	return nil
}

func (s *ServerService) RestartSingboxService() error {
	if err := s.singboxService.StopSingbox(); err != nil {
		logger.Debug("stop sing-box before restart:", err)
	}
	defer func() {
		if err := s.singboxService.RestartSingbox(true); err != nil {
			logger.Error("start sing-box failed:", err)
		}
	}()
	return nil
}

// sing-box 版本列表来自本仓库带 singbox-v* 标签的 Release（CI 带 with_v2ray_api 标签构建）。
func (s *ServerService) GetSingboxVersions() ([]string, error) {
	url := "https://api.github.com/repos/urbanescavenger/xray-ui/releases?per_page=50"
	resp, err := common.HttpGetWithDNSFallback(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	buffer := bytes.NewBuffer(make([]byte, 8192))
	buffer.Reset()
	if _, err = buffer.ReadFrom(resp.Body); err != nil {
		return nil, err
	}

	releases := make([]Release, 0)
	if err = json.Unmarshal(buffer.Bytes(), &releases); err != nil {
		return nil, err
	}
	versions := make([]string, 0)
	for _, release := range releases {
		if strings.HasPrefix(release.TagName, "singbox-") {
			versions = append(versions, strings.TrimPrefix(release.TagName, "singbox-"))
		}
	}
	return versions, nil
}

func singboxAssetArch() (string, error) {
	switch runtime.GOARCH {
	case "amd64":
		return "amd64", nil
	case "arm64":
		return "arm64", nil
	case "386":
		return "386", nil
	case "arm":
		return "armv7", nil
	case "s390x":
		return "s390x", nil
	default:
		return "", fmt.Errorf("sing-box 不支持当前架构: %s", runtime.GOARCH)
	}
}

func extractSingboxBinary(r io.Reader, dst string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if filepath.Base(hdr.Name) != "sing-box" {
			continue
		}
		_ = os.Remove(dst)
		file, err := os.OpenFile(dst, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0755)
		if err != nil {
			return err
		}
		if _, copyErr := io.Copy(file, tr); copyErr != nil {
			file.Close()
			return copyErr
		}
		return file.Close()
	}
	return fmt.Errorf("压缩包中未找到 sing-box 二进制")
}

const maxSingboxArchiveSize = 256 << 20

func fetchSingboxChecksum(url string) (string, error) {
	resp, err := common.HttpGetWithDNSFallback(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return "", fmt.Errorf("校验和文件为空")
	}
	sum := strings.ToLower(fields[0])
	if len(sum) != 64 {
		return "", fmt.Errorf("校验和格式无效")
	}
	if _, err = hex.DecodeString(sum); err != nil {
		return "", fmt.Errorf("校验和格式无效: %v", err)
	}
	return sum, nil
}

func (s *ServerService) UpdateSingbox(version string) error {
	version = strings.TrimPrefix(strings.TrimSpace(version), "singbox-")
	if version == "" {
		return fmt.Errorf("sing-box 版本不能为空")
	}
	arch, err := singboxAssetArch()
	if err != nil {
		return err
	}
	ver := strings.TrimPrefix(version, "v")
	assetName := fmt.Sprintf("sing-box-%s-linux-%s.tar.gz", ver, arch)
	baseURL := fmt.Sprintf("https://github.com/urbanescavenger/xray-ui/releases/download/singbox-%s/", version)

	expectedSum, err := fetchSingboxChecksum(baseURL + assetName + ".sha256")
	if err != nil {
		return fmt.Errorf("获取 sing-box 校验和失败: %w", err)
	}

	resp, err := common.HttpGetWithDNSFallback(baseURL + assetName)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// 先完整下载到临时文件并校验，校验通过前不动现有内核和二进制
	archive, err := os.CreateTemp("", "sing-box-*.tar.gz")
	if err != nil {
		return err
	}
	archivePath := archive.Name()
	defer os.Remove(archivePath)

	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(archive, hasher), io.LimitReader(resp.Body, maxSingboxArchiveSize+1))
	closeErr := archive.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written > maxSingboxArchiveSize {
		return fmt.Errorf("sing-box 压缩包超过大小上限（%d 字节）", maxSingboxArchiveSize)
	}
	actualSum := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualSum, expectedSum) {
		return fmt.Errorf("sing-box 校验和不匹配: 期望 %s，实际 %s", expectedSum, actualSum)
	}

	archiveFile, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer archiveFile.Close()

	binDir := filepath.Dir(singbox.GetBinaryPath())
	if err = os.MkdirAll(binDir, 0700); err != nil {
		return err
	}
	// 解压到同目录临时文件，自检通过后再原子替换，失败时保留旧二进制
	tmpExe, err := os.CreateTemp(binDir, ".sing-box-new-*")
	if err != nil {
		return err
	}
	tmpExePath := tmpExe.Name()
	tmpExe.Close()
	_ = os.Remove(tmpExePath)
	defer os.Remove(tmpExePath)
	if err = extractSingboxBinary(archiveFile, tmpExePath); err != nil {
		return err
	}
	if err = os.Chmod(tmpExePath, 0755); err != nil {
		return err
	}
	if out, checkErr := exec.Command(tmpExePath, "version").CombinedOutput(); checkErr != nil {
		return fmt.Errorf("sing-box 二进制自检失败: %v: %s", checkErr, strings.TrimSpace(string(out)))
	}

	if err := s.singboxService.StopSingbox(); err != nil {
		logger.Debug("stop sing-box before update:", err)
	}
	defer func() {
		if err := s.singboxService.RestartSingbox(true); err != nil {
			logger.Error("start sing-box failed:", err)
		}
	}()

	return os.Rename(tmpExePath, singbox.GetBinaryPath())
}

func (s *ServerService) downloadXRay(version string) (string, error) {
	osName := runtime.GOOS
	arch := runtime.GOARCH
	switch osName {
	case "darwin":
		osName = "macos"
	}

	switch arch {
	case "amd64":
		arch = "64"
	case "arm64":
		arch = "arm64-v8a"
	}

	fileName := fmt.Sprintf("Xray-%s-%s.zip", osName, arch)
	url := fmt.Sprintf("https://github.com/XTLS/Xray-core/releases/download/%s/%s", version, fileName)
	resp, err := common.HttpGetWithDNSFallback(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	os.Remove(fileName)
	file, err := os.Create(fileName)
	if err != nil {
		return "", err
	}
	defer file.Close()

	_, err = io.Copy(file, resp.Body)
	if err != nil {
		return "", err
	}

	return fileName, nil
}

func (s *ServerService) UpdateXray(version string) error {
	zipFileName, err := s.downloadXRay(version)
	if err != nil {
		return err
	}

	zipFile, err := os.Open(zipFileName)
	if err != nil {
		return err
	}
	defer func() {
		zipFile.Close()
		os.Remove(zipFileName)
	}()

	stat, err := zipFile.Stat()
	if err != nil {
		return err
	}
	reader, err := zip.NewReader(zipFile, stat.Size())
	if err != nil {
		return err
	}

	// xray 未运行时 StopXray 会返回错误，这是正常情况，不应阻断更新流程
	if err := s.xrayService.StopXray(); err != nil {
		logger.Debug("stop xray before xray update:", err)
	}
	defer func() {
		if err := s.xrayService.RestartXray(true); err != nil {
			logger.Error("start xray failed:", err)
		}
	}()

	copyZipFile := func(zipName string, fileName string) error {
		zipFile, err := reader.Open(zipName)
		if err != nil {
			return err
		}
		os.Remove(fileName)
		file, err := os.OpenFile(fileName, os.O_CREATE|os.O_RDWR|os.O_TRUNC, fs.ModePerm)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.Copy(file, zipFile)
		return err
	}

	err = copyZipFile("xray", xray.GetBinaryPath())
	if err != nil {
		return err
	}
	// err = copyZipFile("geosite.dat", xray.GetGeositePath())
	// if err != nil {
	// 	return err
	// }
	// err = copyZipFile("geoip.dat", xray.GetGeoipPath())
	// if err != nil {
	// 	return err
	// }

	return nil

}

func (s *ServerService) GetLatestVersion() (string, error) {
	url := "https://api.github.com/repos/Loyalsoldier/v2ray-rules-dat/releases/latest"
	resp, err := common.HttpGetWithDNSFallback(url)
	if err != nil {
		return "", err
	}

	defer resp.Body.Close()
	buffer := bytes.NewBuffer(make([]byte, 8192))
	buffer.Reset()
	_, err = buffer.ReadFrom(resp.Body)
	if err != nil {
		return "", err
	}

	var release struct {
		TagName string `json:"tag_name"`
	}

	err = json.Unmarshal(buffer.Bytes(), &release)
	if err != nil {
		return "", err
	}

	return release.TagName, nil
}

func (s *ServerService) GetGeoipVersions() ([]string, error) {
	url := "https://api.github.com/repos/Loyalsoldier/v2ray-rules-dat/releases"
	resp, err := common.HttpGetWithDNSFallback(url)
	if err != nil {
		return nil, err
	}

	defer resp.Body.Close()
	buffer := bytes.NewBuffer(make([]byte, 8192))
	buffer.Reset()
	_, err = buffer.ReadFrom(resp.Body)
	if err != nil {
		return nil, err
	}

	releases := make([]Release, 0)
	err = json.Unmarshal(buffer.Bytes(), &releases)
	if err != nil {
		return nil, err
	}
	versions := make([]string, 0, len(releases))
	for _, release := range releases {
		versions = append(versions, release.TagName)
	}
	return versions, nil
}

func (s *ServerService) downloadGeoip(version string) (string, error) {

	fileName := fmt.Sprintf("geoip.dat")
	url := fmt.Sprintf("https://github.com/Loyalsoldier/v2ray-rules-dat/releases/download/%s/%s", version, fileName)
	resp, err := common.HttpGetWithDNSFallback(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	os.Remove(fileName)
	file, err := os.Create(xray.GetGeoipPath())
	if err != nil {
		return "", err
	}
	defer file.Close()

	_, err = io.Copy(file, resp.Body)
	if err != nil {
		return "", err
	}

	return fileName, nil
}

func (s *ServerService) downloadGeosite(version string) (string, error) {

	fileName := fmt.Sprintf("geosite.dat")
	url := fmt.Sprintf("https://github.com/Loyalsoldier/v2ray-rules-dat/releases/download/%s/%s", version, fileName)
	resp, err := common.HttpGetWithDNSFallback(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	os.Remove(fileName)
	file, err := os.Create(xray.GetGeositePath())
	if err != nil {
		return "", err
	}
	defer file.Close()

	_, err = io.Copy(file, resp.Body)
	if err != nil {
		return "", err
	}

	return fileName, nil
}

func (s *ServerService) updateGeoData(version string) error {
	if _, err := s.downloadGeoip(version); err != nil {
		return err
	}
	if _, err := s.downloadGeosite(version); err != nil {
		return err
	}
	return nil
}

func (s *ServerService) UpdateGeoip(version string, restart bool) error {
	if err := s.updateGeoData(version); err != nil {
		return err
	}

	if !restart {
		return nil
	}

	// xray 未运行时 StopXray 会返回错误，这是正常情况，不应阻断安装流程
	if err := s.xrayService.StopXray(); err != nil {
		logger.Debug("stop xray before geoip restart:", err)
	}

	defer func() {
		if err := s.xrayService.RestartXray(true); err != nil {
			logger.Error("restart xray failed:", err)
		}
	}()

	return nil
}

func (s *ServerService) UpdateGeoipip(version string) error {
	err := s.updateGeoData(version)
	if err != nil {
		return err
	}
	return nil
}

// func (s *ServerService) UpdateGeosite(version string) error {
// 	_, err := s.downloadGeosite(version)
// 	if err != nil {
// 		return err
// 	}

// 	s.xrayService.StopXray()
// 	defer func() {
// 		err := s.xrayService.RestartXray(true)
// 		if err != nil {
// 			logger.Error("start xray failed:", err)
// 		}
// 	}()

// 	return nil

// }

// func (s *ServerService) UpdateGeositeip(version string) error {
// 	_, err := s.downloadGeosite(version)
// 	if err != nil {
// 		return err
// 	}
// 	return nil
// }

func (s *ServerService) GetConfigJson() (interface{}, error) {
	// Open the file for reading
	file, err := os.Open(xray.GetConfigPath())
	if err != nil {
		return nil, err
	}
	defer file.Close()

	// Read the file contents
	fileContents, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}

	var jsonData interface{}
	err = json.Unmarshal(fileContents, &jsonData)
	if err != nil {
		return nil, err
	}

	return jsonData, nil
}

func (s *ServerService) GetDb() ([]byte, error) {
	// Open the file for reading
	file, err := os.Open(config.GetDBPath())
	if err != nil {
		return nil, err
	}
	defer file.Close()

	// Read the file contents
	fileContents, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}

	return fileContents, nil
}

func (s *ServerService) ImportDB(file multipart.File) error {
	// Check if the file is a SQLite database
	isValidDb, err := database.IsSQLiteDB(file)
	if err != nil {
		return common.NewErrorf("Error checking db file format: %v", err)
	}
	if !isValidDb {
		return common.NewError("Invalid db file format")
	}

	// Reset the file reader to the beginning
	_, err = file.Seek(0, 0)
	if err != nil {
		return common.NewErrorf("Error resetting file reader: %v", err)
	}

	// Save the file as temporary file
	tempPath := fmt.Sprintf("%s.temp", config.GetDBPath())
	// Remove the existing fallback file (if any) before creating one
	_, err = os.Stat(tempPath)
	if err == nil {
		errRemove := os.Remove(tempPath)
		if errRemove != nil {
			return common.NewErrorf("Error removing existing temporary db file: %v", errRemove)
		}
	}
	// Create the temporary file
	tempFile, err := os.Create(tempPath)
	if err != nil {
		return common.NewErrorf("Error creating temporary db file: %v", err)
	}
	defer tempFile.Close()

	// Remove temp file before returning
	defer os.Remove(tempPath)

	// Save uploaded file to temporary file
	_, err = io.Copy(tempFile, file)
	if err != nil {
		return common.NewErrorf("Error saving db: %v", err)
	}

	// Check if we can init db or not
	err = database.InitDB(tempPath)
	if err != nil {
		return common.NewErrorf("Error checking db: %v", err)
	}

	// Stop Xray
	s.StopXrayService()

	// Backup the current database for fallback
	fallbackPath := fmt.Sprintf("%s.backup", config.GetDBPath())
	// Remove the existing fallback file (if any)
	_, err = os.Stat(fallbackPath)
	if err == nil {
		errRemove := os.Remove(fallbackPath)
		if errRemove != nil {
			return common.NewErrorf("Error removing existing fallback db file: %v", errRemove)
		}
	}
	// Move the current database to the fallback location
	err = os.Rename(config.GetDBPath(), fallbackPath)
	if err != nil {
		return common.NewErrorf("Error backing up temporary db file: %v", err)
	}

	// Remove the temporary file before returning
	defer os.Remove(fallbackPath)

	// Move temp to DB path
	err = os.Rename(tempPath, config.GetDBPath())
	if err != nil {
		errRename := os.Rename(fallbackPath, config.GetDBPath())
		if errRename != nil {
			return common.NewErrorf("Error moving db file and restoring fallback: %v", errRename)
		}
		return common.NewErrorf("Error moving db file: %v", err)
	}

	// Migrate DB
	err = database.InitDB(config.GetDBPath())
	if err != nil {
		errRename := os.Rename(fallbackPath, config.GetDBPath())
		if errRename != nil {
			return common.NewErrorf("Error migrating db and restoring fallback: %v", errRename)
		}
		return common.NewErrorf("Error migrating db: %v", err)
	}

	// Start Xray
	err = s.RestartXrayService()
	if err != nil {
		return common.NewErrorf("Imported DB but Failed to start Xray: %v", err)
	}

	return nil
}

func (s *ServerService) GetNewVlessEnc() (any, error) {
	cmd := exec.Command(xray.GetBinaryPath(), "vlessenc")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}

	lines := strings.Split(out.String(), "\n")
	var auths []map[string]string
	var current map[string]string

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Authentication:") {
			if current != nil {
				auths = append(auths, current)
			}
			current = map[string]string{
				"label": strings.TrimSpace(strings.TrimPrefix(line, "Authentication:")),
			}
		} else if strings.HasPrefix(line, `"decryption"`) || strings.HasPrefix(line, `"encryption"`) {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 && current != nil {
				key := strings.Trim(parts[0], `" `)
				val := strings.Trim(parts[1], `" `)
				current[key] = val
			}
		}
	}

	if current != nil {
		auths = append(auths, current)
	}

	return map[string]any{
		"auths": auths,
	}, nil
}

func (s *ServerService) GetNewEchCert(sni string) (any, error) {
	cmd := exec.Command(xray.GetBinaryPath(), "tls", "ech", "--serverName", sni)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}

	lines := strings.Split(out.String(), "\n")
	if len(lines) < 4 {
		return nil, common.NewError("invalid ech cert")
	}

	return map[string]any{
		"echServerKeys": strings.TrimSpace(lines[3]),
		"echConfigList": strings.TrimSpace(lines[1]),
	}, nil
}

func (s *ServerService) GetNewUUID() (map[string]string, error) {
	newUUID, err := uuid.NewRandom()
	if err != nil {
		return nil, fmt.Errorf("failed to generate UUID: %w", err)
	}

	return map[string]string{
		"uuid": newUUID.String(),
	}, nil
}

func (s *ServerService) GetNewmlkem768() (any, error) {
	// Run the command
	cmd := exec.Command(xray.GetBinaryPath(), "mlkem768")
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if err != nil {
		return nil, err
	}

	lines := strings.Split(out.String(), "\n")

	SeedLine := strings.Split(lines[0], ":")
	ClientLine := strings.Split(lines[1], ":")

	seed := strings.TrimSpace(SeedLine[1])
	client := strings.TrimSpace(ClientLine[1])

	keyPair := map[string]any{
		"seed":   seed,
		"client": client,
	}

	return keyPair, nil
}
