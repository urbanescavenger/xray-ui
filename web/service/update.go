package service

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"xray-ui/config"
	"xray-ui/logger"
	"xray-ui/util/common"
)

// The updater understands the three ways xray-ui is deployed:
//
//   docker   - the panel runs in a container; only the image can be updated
//   openwrt  - installed as a LuCI package (ipk/apk); update through apk/opkg
//   systemd  - installed by xray-ui.sh; replace the release tarball in place
//
// Status and lock files keep the same names as the old app-update.sh so the
// LuCI rpcd wrapper and the panel web UI can share one update task.
const (
	updateRepo       = "urbanescavenger/xray-ui"
	updateAPI        = "https://api.github.com/repos/" + updateRepo + "/releases/latest"
	updateStatusFile = "/tmp/xray-ui-update.status"
	updateLockFile   = "/tmp/xray-ui-update.lock"
	updateLogFile    = "/tmp/xray-ui-update.log"
)

type UpdateStatus struct {
	Environment      string `json:"environment"`
	EnvironmentLabel string `json:"environmentLabel"`
	Current          string `json:"current"`
	Latest           string `json:"latest"`
	Available        bool   `json:"available"`
	Updating         bool   `json:"updating"`
	State            string `json:"state"`
	Message          string `json:"message"`
	Note             string `json:"note"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

type githubRelease struct {
	TagName string        `json:"tag_name"`
	Assets  []githubAsset `json:"assets"`
}

var releaseCache struct {
	sync.Mutex
	at      time.Time
	release *githubRelease
}

// DetectUpdateEnvironment reports how this xray-ui instance was installed.
func DetectUpdateEnvironment() string {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return "docker"
	}
	if _, err := os.Stat("/run/.containerenv"); err == nil {
		return "docker"
	}
	if os.Getenv("XRAY_UI_RUNTIME") == "docker" {
		return "docker"
	}
	if exe, err := os.Executable(); err == nil {
		switch {
		case strings.HasPrefix(exe, "/usr/lib/xray-ui"):
			return "openwrt"
		case strings.HasPrefix(exe, "/usr/local/xray-ui"):
			return "systemd"
		}
	}
	if _, err := os.Stat("/etc/openwrt_release"); err == nil {
		return "openwrt"
	}
	if _, err := os.Stat("/etc/systemd/system/xray-ui.service"); err == nil {
		return "systemd"
	}
	return "unknown"
}

func updateEnvLabel(env string) string {
	switch env {
	case "docker":
		return "Docker 容器"
	case "openwrt":
		return "OpenWrt 软件包"
	case "systemd":
		return "脚本安装 (systemd)"
	default:
		return "未知环境"
	}
}

func updateEnvNote(env string) string {
	switch env {
	case "docker":
		return "Docker 部署无法在容器内替换程序（重建容器后改动会丢失），请在宿主机更新镜像：\n\n" +
			"docker pull urbanescavenger/xray-ui:latest\n" +
			"docker rm -f xray-ui\n" +
			"docker run -d --net=host -v /etc/xray-ui:/etc/xray-ui --restart=unless-stopped --name xray-ui urbanescavenger/xray-ui:latest\n\n" +
			"使用 docker compose 时执行：docker compose pull && docker compose up -d"
	case "openwrt":
		return "通过 apk/opkg 安装 GitHub Release 中对应架构的软件包，安装完成后自动重启服务。"
	case "systemd":
		return "下载 GitHub Release 的 xray-ui-linux-<arch>.tar.gz，替换面板、内核和服务单元后重启 systemd 服务。"
	default:
		return "无法识别当前安装方式，不能自动更新。"
	}
}

func readUpdateStatusFile() map[string]string {
	out := make(map[string]string)
	data, err := os.ReadFile(updateStatusFile)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		i := strings.IndexByte(line, '=')
		if i <= 0 {
			continue
		}
		out[line[:i]] = line[i+1:]
	}
	return out
}

func writeUpdateStatus(state, message, current, latest, env string) {
	message = strings.ReplaceAll(message, "\n", " ")
	data := fmt.Sprintf("state=%s\nmessage=%s\ncurrent=%s\nlatest=%s\nenvironment=%s\n",
		state, message, current, latest, env)
	tmp := updateStatusFile + ".tmp"
	if err := os.WriteFile(tmp, []byte(data), 0644); err == nil {
		_ = os.Rename(tmp, updateStatusFile)
	}
}

func updateLockPID() int {
	data, err := os.ReadFile(updateLockFile)
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	return pid
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	// The PID may have been reused; make sure it is still an xray-ui updater.
	if data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid)); err == nil {
		cmdline := strings.ReplaceAll(string(data), "\x00", " ")
		return strings.Contains(cmdline, "xray-ui") && strings.Contains(cmdline, "update")
	}
	return true
}

func updateRunning() bool {
	return processAlive(updateLockPID())
}

func acquireUpdateLock() error {
	pid := updateLockPID()
	if pid > 0 && pid != os.Getpid() && processAlive(pid) {
		return errors.New("已有更新任务正在进行")
	}
	return os.WriteFile(updateLockFile, []byte(strconv.Itoa(os.Getpid())), 0644)
}

func releaseUpdateLock() {
	if updateLockPID() == os.Getpid() {
		_ = os.Remove(updateLockFile)
	}
}

// GetUpdateStatus returns the state of the last update and whether one is
// currently running.
func GetUpdateStatus() UpdateStatus {
	env := DetectUpdateEnvironment()
	kv := readUpdateStatusFile()

	current := config.GetVersion()
	if current == "" {
		current = kv["current"]
	}
	latest := strings.TrimPrefix(kv["latest"], "v")
	state := kv["state"]
	message := kv["message"]
	updating := updateRunning()

	if updating {
		state = "updating"
		if message == "" {
			message = "正在更新"
		}
	} else if state == "updating" {
		// The updater died (or the service was restarted mid-update).
		state = "error"
		if message == "" {
			message = "更新进程已退出，请检查日志"
		}
	}
	if state == "" {
		state = "idle"
	}

	st := UpdateStatus{
		Environment:      env,
		EnvironmentLabel: updateEnvLabel(env),
		Current:          current,
		Latest:           latest,
		Updating:         updating,
		State:            state,
		Message:          message,
		Note:             updateEnvNote(env),
	}
	if state != "done" && latest != "" {
		st.Available = versionLess(current, latest)
	}
	return st
}

// CheckPanelUpdate queries the latest GitHub release and records the result.
func CheckPanelUpdate() (UpdateStatus, error) {
	st := GetUpdateStatus()
	if st.Updating {
		return st, nil
	}

	rel, err := fetchLatestRelease()
	if err != nil {
		writeUpdateStatus("error", "检查更新失败: "+err.Error(), st.Current, st.Latest, st.Environment)
		return GetUpdateStatus(), err
	}

	latest := strings.TrimPrefix(rel.TagName, "v")
	st.Latest = latest
	st.Available = versionLess(st.Current, latest)

	if !st.Available {
		st.State = "latest"
		st.Message = "当前已是最新版本"
		writeUpdateStatus(st.State, st.Message, st.Current, st.Latest, st.Environment)
		return st, nil
	}

	if st.Environment == "docker" {
		st.State = "available"
		st.Message = "发现新版本 " + latest + "，请在宿主机更新镜像"
		writeUpdateStatus(st.State, st.Message, st.Current, st.Latest, st.Environment)
		return st, nil
	}

	if _, err := selectAsset(rel, st.Environment, latest); err != nil {
		st.Available = false
		st.State = "error"
		st.Message = err.Error()
		writeUpdateStatus(st.State, st.Message, st.Current, st.Latest, st.Environment)
		return st, nil
	}

	st.State = "available"
	st.Message = "发现新版本 " + latest
	writeUpdateStatus(st.State, st.Message, st.Current, st.Latest, st.Environment)
	return st, nil
}

// StartPanelUpdate launches a detached updater process so that it survives a
// service restart. It returns as soon as the process has been spawned.
func StartPanelUpdate() error {
	env := DetectUpdateEnvironment()
	switch env {
	case "docker":
		return errors.New("Docker 部署不支持在容器内更新，请按说明在宿主机更新镜像")
	case "unknown":
		return errors.New("无法识别运行环境，不能自动更新")
	}
	if updateRunning() {
		return errors.New("已有更新任务正在进行")
	}
	return spawnUpdater(env)
}

// RunUpdateSync performs the update in the current process. It is used by the
// "xray-ui update install" command (and therefore by the LuCI wrapper).
func RunUpdateSync() error {
	if err := acquireUpdateLock(); err != nil {
		return err
	}
	defer releaseUpdateLock()
	return runUpdateWithStatus(DetectUpdateEnvironment())
}

func spawnUpdater(env string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if abs, err := filepath.Abs(exe); err == nil {
		exe = abs
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}

	// A transient systemd unit is not part of the panel service cgroup, so it
	// survives the restart that follows the update.
	if env == "systemd" {
		if p := findCommand("systemd-run", "/bin/systemd-run", "/usr/bin/systemd-run"); p != "" {
			cmd := exec.Command(p, "--quiet", "--no-block", "--collect",
				"--unit=xray-ui-updater", exe, "update", "install")
			if err := cmd.Start(); err == nil {
				if err := cmd.Wait(); err == nil {
					return nil
				}
			}
		}
	}

	logFile, err := os.OpenFile(updateLogFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	defer logFile.Close()

	cmd := exec.Command(exe, "update", "install")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	// The child writes the lock itself once "update install" starts. Writing it
	// here could overwrite a lock held by a concurrent LuCI updater.
	return cmd.Process.Release()
}

func runUpdateWithStatus(env string) error {
	current := config.GetVersion()
	logger.Infof("update: environment=%s current=%s", env, current)
	writeUpdateStatus("updating", "正在检查最新版本", current, "", env)

	rel, err := fetchLatestRelease()
	if err != nil {
		writeUpdateStatus("error", "检查更新失败: "+err.Error(), current, "", env)
		return err
	}
	latest := strings.TrimPrefix(rel.TagName, "v")
	logger.Infof("update: latest=%s", latest)

	if !versionLess(current, latest) {
		writeUpdateStatus("done", "当前已是最新版本 "+current, current, latest, env)
		return nil
	}

	if env == "docker" {
		err := errors.New("Docker 部署请在宿主机更新镜像")
		writeUpdateStatus("error", err.Error(), current, latest, env)
		return err
	}

	asset, err := selectAsset(rel, env, latest)
	if err != nil {
		writeUpdateStatus("error", err.Error(), current, latest, env)
		return err
	}

	logger.Infof("update: downloading %s", asset.Name)
	writeUpdateStatus("updating", "正在下载 "+asset.Name, current, latest, env)
	tmpDir, err := os.MkdirTemp("", "xray-ui-update-")
	if err != nil {
		writeUpdateStatus("error", "创建临时目录失败: "+err.Error(), current, latest, env)
		return err
	}
	defer os.RemoveAll(tmpDir)

	pkg := filepath.Join(tmpDir, asset.Name)
	if err := downloadFile(asset.BrowserDownloadURL, pkg); err != nil {
		writeUpdateStatus("error", "下载失败: "+err.Error(), current, latest, env)
		return err
	}

	writeUpdateStatus("updating", "正在安装更新", current, latest, env)
	switch env {
	case "openwrt":
		err = installOpenWrt(pkg)
	case "systemd":
		err = installSystemd(pkg, tmpDir, latest)
	default:
		err = fmt.Errorf("不支持的环境: %s", env)
	}
	if err != nil {
		writeUpdateStatus("error", err.Error(), current, latest, env)
		return err
	}

	logger.Infof("update: installed %s, restarting", latest)
	writeUpdateStatus("done", "已更新到 "+latest+"，正在重启服务", latest, latest, env)
	if err := restartService(env); err != nil {
		writeUpdateStatus("done", "已更新到 "+latest+"，请手动重启服务: "+err.Error(), latest, latest, env)
	}
	return nil
}

func fetchLatestRelease() (*githubRelease, error) {
	releaseCache.Lock()
	if releaseCache.release != nil && time.Since(releaseCache.at) < time.Minute {
		rel := releaseCache.release
		releaseCache.Unlock()
		return rel, nil
	}
	releaseCache.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, updateAPI, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "xray-ui-updater")

	resp, err := common.NewHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("GitHub API 返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	rel := &githubRelease{}
	if err := json.NewDecoder(resp.Body).Decode(rel); err != nil {
		return nil, err
	}
	if rel.TagName == "" {
		return nil, errors.New("GitHub 未返回版本号")
	}

	releaseCache.Lock()
	releaseCache.release = rel
	releaseCache.at = time.Now()
	releaseCache.Unlock()
	return rel, nil
}

func downloadFile(url, dest string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "xray-ui-updater")

	resp, err := common.NewHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("下载失败: HTTP %d", resp.StatusCode)
	}

	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()

	if _, err := io.Copy(f, resp.Body); err != nil {
		return err
	}
	return f.Sync()
}

func selectAsset(rel *githubRelease, env, latest string) (*githubAsset, error) {
	switch env {
	case "openwrt":
		if apkPath() != "" {
			arch := openwrtArch()
			// Only x86_64 APKs are published so far. Keep the check explicit so
			// an aarch64 router never tries to install an x86_64 package.
			if arch != "x86_64" && arch != "amd64" {
				return nil, fmt.Errorf("当前架构 %s 暂无 APK 更新包（目前仅发布 x86_64 APK）", arch)
			}
			a := findAsset(rel, regexp.MustCompile(`^luci-app-xray-ui-.*\.apk$`))
			if a == nil {
				return nil, errors.New("Release 中没有找到 APK 更新包")
			}
			return a, nil
		}
		arch := openwrtArch()
		a := findAsset(rel, regexp.MustCompile(`^luci-app-xray-ui_.*_`+regexp.QuoteMeta(arch)+`\.ipk$`))
		if a == nil {
			return nil, fmt.Errorf("Release 中没有找到架构 %s 的 ipk 更新包", arch)
		}
		return a, nil
	case "systemd":
		name := "xray-ui-linux-" + releasePlatform() + ".tar.gz"
		a := findAsset(rel, regexp.MustCompile(`^`+regexp.QuoteMeta(name)+`$`))
		if a == nil {
			return nil, fmt.Errorf("Release 中没有找到 %s", name)
		}
		return a, nil
	}
	return nil, fmt.Errorf("不支持的环境: %s", env)
}

func findAsset(rel *githubRelease, re *regexp.Regexp) *githubAsset {
	for i := range rel.Assets {
		if re.MatchString(rel.Assets[i].Name) {
			return &rel.Assets[i]
		}
	}
	return nil
}

func installOpenWrt(pkg string) error {
	// Stop the panel so the package manager can replace the running binary.
	// The updater is a separate process, so it keeps running.
	_ = exec.Command("/etc/init.d/xray-ui", "stop").Run()
	time.Sleep(time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	var out []byte
	var err error
	if apk := apkPath(); apk != "" {
		out, err = exec.CommandContext(ctx, apk, "add", "--allow-untrusted", pkg).CombinedOutput()
	} else if opkg := opkgPath(); opkg != "" {
		out, err = exec.CommandContext(ctx, opkg, "install", pkg).CombinedOutput()
	} else {
		err = errors.New("未找到 apk 或 opkg")
	}

	if err != nil {
		// Bring the old version back up on failure.
		_ = exec.Command("/etc/init.d/xray-ui", "start").Run()
		return fmt.Errorf("安装更新包失败: %v: %s", err, trimCommandOutput(out))
	}
	return nil
}

func installSystemd(pkg, tmpDir, latest string) error {
	extractDir := filepath.Join(tmpDir, "extract")
	if err := extractTarGz(pkg, extractDir); err != nil {
		return fmt.Errorf("解压更新包失败: %v", err)
	}

	newBin := findFile(extractDir, "xray-ui")
	if newBin == "" {
		return errors.New("更新包中未找到 xray-ui")
	}
	if err := os.Chmod(newBin, 0755); err != nil {
		return err
	}
	out, err := exec.Command(newBin, "-v").Output()
	if err != nil {
		return fmt.Errorf("新程序无法运行: %v", err)
	}
	newVer := strings.TrimSpace(string(out))
	if newVer == "" {
		return errors.New("新程序无法运行: 版本输出为空")
	}
	if latest != "" && newVer != latest {
		return fmt.Errorf("更新包版本 %s 与 Release %s 不一致", newVer, latest)
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if abs, err := filepath.Abs(exe); err == nil {
		exe = abs
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)

	// Keep one backup of the previous binary per version.
	backup := filepath.Join(dir, "xray-ui.bak-"+config.GetVersion())
	if _, err := os.Stat(backup); os.IsNotExist(err) {
		tmpBackup := backup + ".new"
		if err := copyFile(exe, tmpBackup); err == nil {
			_ = os.Chmod(tmpBackup, 0755)
			if err := os.Rename(tmpBackup, backup); err != nil {
				_ = os.Remove(tmpBackup)
			}
		} else {
			_ = os.Remove(tmpBackup)
		}
	}

	if err := replaceFile(newBin, exe, 0755); err != nil {
		return fmt.Errorf("替换面板程序失败: %v", err)
	}

	// The release tarball names ARM cores xray-linux-armv7/6/5, while the
	// panel expects xray-linux-arm (Go's GOARCH).
	platform := releasePlatform()
	if src := findFile(extractDir, "xray-linux-"+platform); src != "" {
		dst := filepath.Join(dir, "bin", "xray-linux-"+runtime.GOARCH)
		if err := replaceFile(src, dst, 0755); err != nil {
			logger.Warning("replace xray core failed:", err)
		}
	}
	if src := findFile(extractDir, "sing-box-linux-"+platform); src != "" {
		dst := filepath.Join(dir, "bin", "sing-box-linux-"+runtime.GOARCH)
		if err := replaceFile(src, dst, 0755); err != nil {
			logger.Warning("replace sing-box core failed:", err)
		}
	}
	for _, name := range []string{"geoip.dat", "geosite.dat"} {
		if src := findFile(extractDir, name); src != "" {
			dst := filepath.Join(dir, "bin", name)
			if err := replaceFile(src, dst, 0644); err != nil {
				logger.Warning("replace "+name+" failed:", err)
			}
		}
	}

	// Keep the systemd unit in sync with the release, matching the shell
	// updater. A local change is overwritten on purpose.
	if src := findFile(extractDir, "xray-ui.service"); src != "" {
		unit := "/etc/systemd/system/xray-ui.service"
		if err := replaceFile(src, unit, 0644); err != nil {
			logger.Warning("replace systemd unit failed:", err)
		} else if systemctl := findCommand("systemctl", "/bin/systemctl", "/usr/bin/systemctl"); systemctl != "" {
			if err := exec.Command(systemctl, "daemon-reload").Run(); err != nil {
				logger.Warning("systemctl daemon-reload failed:", err)
			}
		}
	}
	return nil
}

func replaceFile(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	tmp := dst + ".new"
	if err := copyFile(src, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// Rename replaces the directory entry atomically. The old inode stays
	// alive for the process that is still running, so this also works for the
	// panel binary and the Xray core.
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func extractTarGz(src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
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

		name := filepath.Clean(hdr.Name)
		if name == "." || name == "" {
			continue
		}
		// Refuse absolute paths and traversal entries.
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
			continue
		}

		target := filepath.Join(dst, name)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode).Perm()
			if mode == 0 {
				mode = 0644
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		}
	}
	return nil
}

func findFile(root, name string) string {
	var found string
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || found != "" {
			return nil
		}
		if !info.IsDir() && info.Name() == name {
			found = path
		}
		return nil
	})
	return found
}

func restartService(env string) error {
	switch env {
	case "openwrt":
		cmd := exec.Command("/etc/init.d/xray-ui", "restart")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	case "systemd":
		systemctl := findCommand("systemctl", "/bin/systemctl", "/usr/bin/systemctl")
		if systemctl == "" {
			return errors.New("systemctl not found")
		}
		// --no-block queues the restart and returns immediately; the updater
		// may be running inside the service cgroup and get stopped with it.
		cmd := exec.Command(systemctl, "--no-block", "restart", "xray-ui")
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Wait()
	}
	return nil
}

func openwrtArch() string {
	if data, err := os.ReadFile("/etc/openwrt_release"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if !strings.HasPrefix(line, "DISTRIB_ARCH=") {
				continue
			}
			v := strings.TrimSpace(strings.TrimPrefix(line, "DISTRIB_ARCH="))
			v = strings.Trim(v, `'"`)
			if v != "" {
				return v
			}
		}
	}
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64_generic"
	case "arm":
		return "arm_cortex-a7_neon-vfpv4"
	case "386":
		return "i386"
	}
	return runtime.GOARCH
}

func releasePlatform() string {
	switch runtime.GOARCH {
	case "amd64", "arm64", "386", "s390x":
		return runtime.GOARCH
	case "arm":
		m := unameMachine()
		switch {
		case strings.HasPrefix(m, "armv6"):
			return "armv6"
		case strings.HasPrefix(m, "armv5"):
			return "armv5"
		default:
			return "armv7"
		}
	default:
		return runtime.GOARCH
	}
}

func unameMachine() string {
	name := findCommand("uname", "/bin/uname", "/usr/bin/uname")
	if name == "" {
		return ""
	}
	out, err := exec.Command(name, "-m").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func apkPath() string {
	return findCommand("apk", "/sbin/apk", "/usr/bin/apk", "/bin/apk")
}

func opkgPath() string {
	return findCommand("opkg", "/bin/opkg", "/usr/bin/opkg")
}

func findCommand(names ...string) string {
	for _, name := range names {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	for _, name := range names {
		if st, err := os.Stat(name); err == nil && !st.IsDir() {
			return name
		}
	}
	return ""
}

func trimCommandOutput(out []byte) string {
	s := strings.TrimSpace(string(out))
	if r := []rune(s); len(r) > 500 {
		s = string(r[len(r)-500:])
	}
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.ReplaceAll(s, "\n", " ")
}

func versionLess(a, b string) bool {
	av := parseVersion(a)
	bv := parseVersion(b)
	if len(bv) == 0 {
		return false
	}
	n := len(av)
	if len(bv) > n {
		n = len(bv)
	}
	for i := 0; i < n; i++ {
		var x, y int
		if i < len(av) {
			x = av[i]
		}
		if i < len(bv) {
			y = bv[i]
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func parseVersion(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	parts := strings.FieldsFunc(v, func(r rune) bool {
		return r < '0' || r > '9'
	})
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err == nil {
			out = append(out, n)
		}
	}
	return out
}
