package job

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"xray-ui/logger"
	"xray-ui/web/service"
)

const (
	// logRotateKeep is the number of daily rotated files kept per log.
	logRotateKeep = 30
	// logRotateDateLayout is used both in the rotated file name and to detect
	// that the log of the current day has already been rotated.
	logRotateDateLayout = "20060102"
)

var logRotateLock sync.Mutex

// LogRotateJob performs a daily copy-truncate rotation of the core logs
// configured in the xray template. Xray opens its log files with O_APPEND, so
// truncating them in place is safe and the core does not need to be restarted.
// Rotated files are gzip compressed and the newest logRotateKeep are kept.
type LogRotateJob struct {
}

func NewLogRotateJob() *LogRotateJob {
	return &LogRotateJob{}
}

type coreLogConfig struct {
	Log struct {
		Access string `json:"access"`
		Error  string `json:"error"`
	} `json:"log"`
}

func (j *LogRotateJob) Run() {
	logRotateLock.Lock()
	defer logRotateLock.Unlock()

	settingService := service.SettingService{}
	template, err := settingService.GetXrayConfigTemplate()
	if err != nil {
		logger.Warning("log rotate: read xray template failed:", err)
		return
	}

	var config coreLogConfig
	if err := json.Unmarshal([]byte(template), &config); err != nil {
		logger.Warning("log rotate: parse xray template failed:", err)
		return
	}

	for _, path := range []string{config.Log.Error, config.Log.Access} {
		if err := rotateLogFile(path); err != nil {
			logger.Warningf("log rotate: %s failed: %v", path, err)
		}
	}
}

func rotateLogFile(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	switch strings.ToLower(path) {
	case "none", "stdout", "stderr":
		return nil
	}

	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.IsDir() || info.Size() == 0 {
		return nil
	}

	// Skip when this log was already rotated today. The glob also matches the
	// timestamped names used by the legacy shell rotation script, so the two
	// do not rotate the same log twice.
	date := time.Now().Format(logRotateDateLayout)
	if matches, _ := filepath.Glob(path + "." + date + "*"); len(matches) > 0 {
		return nil
	}

	dest := path + "." + date + ".gz"
	if err := gzipCopy(path, dest); err != nil {
		os.Remove(dest)
		return err
	}
	if err := os.Truncate(path, 0); err != nil {
		return err
	}
	cleanOldRotated(path, logRotateKeep)
	logger.Infof("log rotate: %s -> %s", path, filepath.Base(dest))
	return nil
}

func gzipCopy(src string, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer out.Close()

	zw := gzip.NewWriter(out)
	if _, err := io.Copy(zw, in); err != nil {
		zw.Close()
		return err
	}
	return zw.Close()
}

func cleanOldRotated(path string, keep int) {
	matches, err := filepath.Glob(path + ".*.gz")
	if err != nil || len(matches) <= keep {
		return
	}
	sort.Slice(matches, func(i, j int) bool {
		si, errI := os.Stat(matches[i])
		sj, errJ := os.Stat(matches[j])
		if errI != nil || errJ != nil {
			return matches[i] > matches[j]
		}
		return si.ModTime().After(sj.ModTime())
	})
	for _, old := range matches[keep:] {
		if err := os.Remove(old); err != nil {
			logger.Warningf("log rotate: remove %s failed: %v", old, err)
		}
	}
}
