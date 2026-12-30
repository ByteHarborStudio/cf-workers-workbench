package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	releasePage     = "https://github.com/ByteHarborStudio/cf-workers-workbench/releases"
	releaseAPI      = "https://api.github.com/repos/ByteHarborStudio/cf-workers-workbench/releases/latest"
	maxPackageBytes = 128 << 20
)

//go:embed wails.json
var updateConfig []byte

var releaseVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

type SoftwareRelease struct {
	Version   string `json:"version"`
	Notes     string `json:"notes"`
	AssetName string `json:"asset_name"`
	Available bool   `json:"available"`
	digest    string
	size      int64
}

type githubRelease struct {
	Tag    string `json:"tag_name"`
	Body   string `json:"body"`
	Assets []struct {
		Name   string `json:"name"`
		Digest string `json:"digest"`
		Size   int64  `json:"size"`
	} `json:"assets"`
}

func softwareVersion() string {
	var config struct {
		Info struct {
			Version string `json:"productVersion"`
		} `json:"info"`
	}
	_ = json.Unmarshal(updateConfig, &config)
	return config.Info.Version
}

func versionIsNewer(candidate, current string) bool {
	if !releaseVersion.MatchString(candidate) || !releaseVersion.MatchString(current) {
		return false
	}
	currentParts := strings.Split(current, ".")
	for i, part := range strings.Split(candidate, ".") {
		a, _ := strconv.Atoi(part)
		b, _ := strconv.Atoi(currentParts[i])
		if a != b {
			return a > b
		}
	}
	return false
}

func updatePackageName(version, system, arch string) string {
	switch arch {
	case "amd64":
		arch = "x64"
	case "arm64":
	default:
		return ""
	}
	switch system {
	case "windows":
		if arch == "x64" {
			return "Yunxianxia-" + version + "-win-x64.zip"
		}
	case "darwin":
		return "Yunxianxia-" + version + "-macos-" + arch + ".zip"
	case "linux":
		return "Yunxianxia-" + version + "-linux-" + arch + ".tar.gz"
	}
	return ""
}

func softwareReleaseFor(github githubRelease, current, system, arch string) SoftwareRelease {
	version := strings.TrimPrefix(github.Tag, "v")
	result := SoftwareRelease{Version: version, Notes: github.Body, Available: versionIsNewer(version, current)}
	if !result.Available {
		return result
	}
	name := updatePackageName(version, system, arch)
	for _, asset := range github.Assets {
		digest := strings.TrimPrefix(asset.Digest, "sha256:")
		hash, err := hex.DecodeString(digest)
		if name != "" && asset.Name == name && digest != asset.Digest && err == nil &&
			len(hash) == sha256.Size && asset.Size > 0 && asset.Size <= maxPackageBytes {
			result.AssetName = asset.Name
			result.digest = strings.ToLower(digest)
			result.size = asset.Size
			break
		}
	}
	return result
}

func latestSoftwareRelease(ctx context.Context) (SoftwareRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseAPI, nil)
	if err != nil {
		return SoftwareRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	client := http.Client{Timeout: 12 * time.Second}
	response, err := client.Do(req)
	if err != nil {
		return SoftwareRelease{}, fmt.Errorf("无法连接 GitHub，请检查网络后重试")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return SoftwareRelease{}, fmt.Errorf("GitHub 暂无法返回发布信息（HTTP %d）", response.StatusCode)
	}
	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&release); err != nil {
		return SoftwareRelease{}, fmt.Errorf("无法读取 GitHub 发布信息")
	}
	if !strings.HasPrefix(release.Tag, "v") || !releaseVersion.MatchString(strings.TrimPrefix(release.Tag, "v")) {
		return SoftwareRelease{}, fmt.Errorf("无法识别最新正式版的版本号")
	}
	return softwareReleaseFor(release, softwareVersion(), goruntime.GOOS, goruntime.GOARCH), nil
}

func (a *App) CheckSoftwareUpdate() (SoftwareRelease, error) {
	return latestSoftwareRelease(a.appContext())
}

func (a *App) OpenSoftwareReleases() {
	runtime.BrowserOpenURL(a.ui, releasePage)
}

func (a *App) DownloadSoftwareUpdate(version string) (string, error) {
	releaseOperation, err := a.begin()
	if err != nil {
		return "", err
	}
	defer releaseOperation()
	release, err := latestSoftwareRelease(a.appContext())
	if err != nil {
		return "", err
	}
	if release.Version != version || release.AssetName == "" {
		return "", fmt.Errorf("发布信息已变化，请重新检查软件更新")
	}
	destination, err := runtime.SaveFileDialog(a.ui, runtime.SaveDialogOptions{
		Title: "保存云线匣更新包", DefaultFilename: release.AssetName, CanCreateDirectories: true,
	})
	if err != nil || destination == "" {
		return "", err
	}
	if err := downloadRelease(a.appContext(), release, destination); err != nil {
		return "", err
	}
	a.updatePath = destination
	return destination, nil
}

func (a *App) OpenSoftwareUpdateFolder() error {
	releaseOperation, err := a.begin()
	if err != nil {
		return err
	}
	defer releaseOperation()
	if !filepath.IsAbs(a.updatePath) {
		return fmt.Errorf("请先下载更新包")
	}
	opener := "xdg-open"
	switch goruntime.GOOS {
	case "windows":
		opener = "explorer.exe"
	case "darwin":
		opener = "open"
	}
	command := exec.Command(opener, filepath.Dir(a.updatePath))
	if err := command.Start(); err != nil {
		return fmt.Errorf("无法打开下载目录，请使用下方显示的文件位置")
	}
	go func() { _ = command.Wait() }()
	return nil
}

func downloadRelease(ctx context.Context, release SoftwareRelease, destination string) error {
	url := releasePage + "/download/v" + release.Version + "/" + release.AssetName
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	client := http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			host := req.URL.Host
			if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil ||
				(host != "github.com" && host != "release-assets.githubusercontent.com" && host != "objects.githubusercontent.com") {
				return fmt.Errorf("更新包跳转地址无效")
			}
			return nil
		},
	}
	response, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("无法下载更新包，请检查网络后重试")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("更新包暂不可下载（HTTP %d）", response.StatusCode)
	}
	return saveVerifiedRelease(response.Body, release, destination)
}

func saveVerifiedRelease(source io.Reader, release SoftwareRelease, destination string) error {
	temp, err := os.CreateTemp(filepath.Dir(destination), ".yunxianxia-update-*")
	if err != nil {
		return fmt.Errorf("无法在选定目录写入更新包")
	}
	defer os.Remove(temp.Name())
	digest := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(temp, digest), io.LimitReader(source, release.size+1))
	closeErr := temp.Close()
	if copyErr != nil || closeErr != nil {
		return fmt.Errorf("写入更新包失败")
	}
	if written != release.size || hex.EncodeToString(digest.Sum(nil)) != release.digest {
		return fmt.Errorf("更新包完整性校验失败，请重新检查更新")
	}
	if err := os.Rename(temp.Name(), destination); err != nil {
		return fmt.Errorf("无法保存到选定位置，请选择其他文件名或目录")
	}
	return nil
}
