package cli

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/bws/bws/internal/source"
	bwversion "github.com/bws/bws/internal/version"
	"github.com/bws/bws/internal/util"
)

// NewUpdateCommand returns the "update" command which downloads and replaces
// the bws binary from a configured serve source.
func NewUpdateCommand() *Command {
	return &Command{
		Name:        "update",
		Aliases:     []string{"upgrade", "up"},
		Description: "从配置的离线源更新 bws 到最新版本",
		Usage:       "bws update",
		Examples:    []string{"update"},
		Run:         runUpdate,
	}
}

// binListResponse mirrors the serve /api/v1/bin JSON listing.
type binListResponse struct {
	Status string    `json:"status"`
	Data   []binItem `json:"data"`
}

type binItem struct {
	Filename string `json:"filename"`
	Platform string `json:"platform"`
	Arch     string `json:"arch"`
	Version  string `json:"version"`
	Size     int64  `json:"size"`
}

func runUpdate(ctx *Context, args []string) error {
	remoteSource := strings.TrimRight(ctx.Cfg.Source.GetRemoteSource(), "/")
	if remoteSource == "" {
		return fmt.Errorf("请先配置离线源: bws config set source <url>")
	}

	// Fetch bin listing from serve
	ctx.Printf("正在检查更新 (来源: %s)...\n", remoteSource)
	bins, err := fetchBinList(remoteSource)
	if err != nil {
		return fmt.Errorf("获取可用版本失败: %w", err)
	}
	if len(bins) == 0 {
		return fmt.Errorf("服务端 bin 目录中没有可用的版本文件")
	}

	// Find latest matching platform+arch
	curPlatform := strings.ToLower(string(source.CurrentPlatform()))
	curArch := strings.ToLower(string(source.CurrentArch()))

	best := pickLatestBin(bins)
	if best == nil {
		return fmt.Errorf("未找到匹配当前平台 (%s/%s) 的二进制文件", curPlatform, curArch)
	}

	// Compare versions
	currentVersion := bwversion.ClientVersion
	cmp := bwversion.Compare(best.Version, currentVersion)
	if cmp <= 0 {
		ctx.Printf("当前已是最新版本 (%s)\n", currentVersion)
		return nil
	}

	ctx.Printf("发现新版本: %s → %s (%s)\n", currentVersion, best.Version, util.FormatSize(best.Size))
	return applyUpdate(ctx, remoteSource, best)
}

// pickLatestBin returns the newest binary matching the current platform/arch,
// or nil when the listing has no compatible entry.
func pickLatestBin(bins []binItem) *binItem {
	curPlatform := strings.ToLower(string(source.CurrentPlatform()))
	curArch := strings.ToLower(string(source.CurrentArch()))

	var best *binItem
	for i := range bins {
		b := &bins[i]
		if b.Platform != curPlatform || b.Arch != curArch {
			continue
		}
		if best == nil || bwversion.Compare(b.Version, best.Version) > 0 {
			best = b
		}
	}
	return best
}

// applyUpdate downloads the given binary from serve and replaces the running
// client executable. Both zip archives and bare binaries are accepted.
func applyUpdate(ctx *Context, remoteSource string, best *binItem) error {
	downloadURL := fmt.Sprintf("%s/api/v1/bin/%s", remoteSource, best.Filename)
	ctx.Printf("正在下载 %s ...\n", downloadURL)

	tmpFile, err := downloadToTemp(downloadURL)
	if err != nil {
		return fmt.Errorf("下载失败: %w", err)
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName)
	defer tmpFile.Close()

	// 下载内容可能是 zip 包，也可能是裸二进制：统一转换为可直接替换的可执行文件。
	binaryPath, err := prepareUpdateBinary(tmpFile)
	if err != nil {
		return err
	}
	if binaryPath != tmpName {
		defer os.Remove(binaryPath)
	}

	// Replace current binary
	if err := replaceBinary(binaryPath); err != nil {
		return fmt.Errorf("替换二进制失败: %w", err)
	}

	ctx.Printf("更新成功! 下次启动将使用新版本 %s\n", best.Version)
	return nil
}

// zipMagic 是 zip 文件头，用于判断下载内容是否为 zip 包（不依赖扩展名）。
var zipMagic = []byte("PK\x03\x04")

// prepareUpdateBinary converts the downloaded zip package into a runnable bws
// binary. Only zip packages are supported: the archive is unpacked (picking
// bws.exe on Windows, bws elsewhere) and made executable on Unix, because
// temporary files default to 0600.
func prepareUpdateBinary(download *os.File) (string, error) {
	head := make([]byte, len(zipMagic))
	n, err := download.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("读取下载文件失败: %w", err)
	}
	if n != len(zipMagic) || !bytes.Equal(head, zipMagic) {
		return "", fmt.Errorf("更新包不是 zip 格式（bin 目录仅支持 bws_<version>_<platform>_<arch>.zip）")
	}
	return extractBinaryFromZip(download)
}

// extractBinaryFromZip unpacks the bws binary from a downloaded zip archive
// and returns the path to a temporary executable file.
func extractBinaryFromZip(zipFile *os.File) (string, error) {
	fi, err := zipFile.Stat()
	if err != nil {
		return "", fmt.Errorf("读取 zip 信息失败: %w", err)
	}
	zr, err := zip.NewReader(zipFile, fi.Size())
	if err != nil {
		return "", fmt.Errorf("解析 zip 失败: %w", err)
	}

	// Prefer the platform's default binary name; otherwise fall back to the
	// first file in the archive.
	want := "bws"
	if runtime.GOOS == "windows" {
		want = "bws.exe"
	}
	var entry *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Base(f.Name), want) {
			entry = f
			break
		}
		if entry == nil {
			entry = f
		}
	}
	if entry == nil {
		return "", fmt.Errorf("zip 包中没有可执行文件")
	}

	rc, err := entry.Open()
	if err != nil {
		return "", fmt.Errorf("打开 zip 内文件失败: %w", err)
	}
	defer rc.Close()

	out, err := os.CreateTemp(filepath.Dir(zipFile.Name()), "bws-update-bin-*")
	if err != nil {
		return "", fmt.Errorf("创建临时文件失败: %w", err)
	}
	if _, err := io.Copy(out, rc); err != nil {
		out.Close()
		os.Remove(out.Name())
		return "", fmt.Errorf("解压失败: %w", err)
	}
	if err := out.Close(); err != nil {
		os.Remove(out.Name())
		return "", fmt.Errorf("写入解压文件失败: %w", err)
	}

	if runtime.GOOS != "windows" {
		if err := os.Chmod(out.Name(), 0o755); err != nil {
			os.Remove(out.Name())
			return "", fmt.Errorf("设置可执行权限失败: %w", err)
		}
	}
	return out.Name(), nil
}

// updateCheckInterval 是自动检查客户端更新的最小间隔。
const updateCheckInterval = 24 * time.Hour

// updateCheckTimeout 限制自动检查的 HTTP 耗时，避免拖慢命令启动。
const updateCheckTimeout = 3 * time.Second

// CheckAndPromptUpdate 每天最多检查一次 serve 上的客户端新版本。
// 发现新版本时提示用户选择是否立即更新；用户拒绝则仅在下次检查前不再提醒。
// 调用方需确保处于交互环境（stdin/stdout 均为终端）。
func CheckAndPromptUpdate(ctx *Context, stateFile string) {
	if ctx == nil || ctx.Cfg == nil || ctx.Cfg.Source == nil || stateFile == "" {
		return
	}
	remoteSource := strings.TrimRight(ctx.Cfg.Source.GetRemoteSource(), "/")
	if remoteSource == "" {
		return
	}

	now := time.Now()
	if !updateCheckDue(stateFile, now) {
		return
	}
	// 先记录检查时间：即便服务端不可用导致检查失败，也避免每次启动都重试。
	if err := writeUpdateCheckTime(stateFile, now); err != nil && ctx.Logger != nil {
		ctx.Logger.Debug("[update] 记录更新检查时间失败: %v", err)
	}

	bins, err := fetchBinListWithClient(remoteSource, &http.Client{Timeout: updateCheckTimeout})
	if err != nil {
		if ctx.Logger != nil {
			ctx.Logger.Debug("[update] 自动检查更新失败: %v", err)
		}
		return
	}

	best := pickLatestBin(bins)
	if best == nil {
		return
	}

	currentVersion := bwversion.ClientVersion
	if bwversion.Compare(best.Version, currentVersion) <= 0 {
		return
	}

	fmt.Fprintf(ctx.Stderr, "发现新版本: %s → %s\n", currentVersion, best.Version)
	if !ctx.Confirm("是否立即更新？") {
		fmt.Fprintln(ctx.Stderr, "已跳过更新，可稍后执行 'bws update'。")
		return
	}
	if err := applyUpdate(ctx, remoteSource, best); err != nil {
		fmt.Fprintf(ctx.Stderr, "更新失败: %v\n", err)
	}
}

// updateCheckDue reports whether the last recorded check is at least
// updateCheckInterval old (or the record is missing/unreadable).
func updateCheckDue(stateFile string, now time.Time) bool {
	data, err := os.ReadFile(stateFile)
	if err != nil {
		return true
	}
	last, err := time.Parse(time.RFC3339, strings.TrimSpace(string(data)))
	if err != nil {
		return true
	}
	return now.Sub(last) >= updateCheckInterval
}

// writeUpdateCheckTime records the current check time.
func writeUpdateCheckTime(stateFile string, now time.Time) error {
	if err := os.MkdirAll(filepath.Dir(stateFile), 0o755); err != nil {
		return err
	}
	return os.WriteFile(stateFile, []byte(now.Format(time.RFC3339)), 0o644)
}

// fetchBinList requests the bin directory listing from a serve server.
func fetchBinList(baseURL string) ([]binItem, error) {
	return fetchBinListWithClient(baseURL, http.DefaultClient)
}

// fetchBinListWithClient is fetchBinList using the given HTTP client, which
// lets the automatic update check apply its own timeout.
func fetchBinListWithClient(baseURL string, client *http.Client) ([]binItem, error) {
	resp, err := client.Get(baseURL + "/api/v1/bin")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("服务端返回状态码 %d", resp.StatusCode)
	}

	var result binListResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("解析响应失败: %w", err)
	}
	if result.Status != "ok" {
		return nil, fmt.Errorf("服务端返回异常状态: %s", result.Status)
	}
	return result.Data, nil
}

// downloadToTemp downloads a URL to a temporary file and returns the open file.
func downloadToTemp(url string) (*os.File, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载返回状态码 %d", resp.StatusCode)
	}

	tmpFile, err := os.CreateTemp("", "bws-update-*")
	if err != nil {
		return nil, err
	}

	_, err = io.Copy(tmpFile, resp.Body)
	if err != nil {
		tmpFile.Close()
		os.Remove(tmpFile.Name())
		return nil, err
	}

	if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
		tmpFile.Close()
		os.Remove(tmpFile.Name())
		return nil, err
	}

	return tmpFile, nil
}

// replaceBinary replaces the currently running executable with newPath.
func replaceBinary(newPath string) error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取当前可执行文件路径失败: %w", err)
	}
	exePath, err = filepath.EvalSymlinks(exePath)
	if err != nil {
		return fmt.Errorf("解析可执行文件路径失败: %w", err)
	}

	baseDir := filepath.Dir(exePath)
	baseName := filepath.Base(exePath)

	// Determine backup path: bws_old.exe (Windows) or bws.old (Unix)
	var oldBackup string
	if runtime.GOOS == "windows" {
		ext := filepath.Ext(baseName)
		oldBackup = filepath.Join(baseDir, strings.TrimSuffix(baseName, ext)+"_old"+ext)
	} else {
		oldBackup = filepath.Join(baseDir, baseName+".old")
	}

	// Clean up stale backup from a previous update
	_ = os.Remove(oldBackup)

	// Rename the current binary out of the way.  On both Windows and Linux
	// the kernel allows renaming (or unlinking) a running binary because
	// it holds a reference to the underlying inode.
	if err := os.Rename(exePath, oldBackup); err != nil {
		return fmt.Errorf("重命名旧版本失败: %w", err)
	}

	// Write the new binary to the original location.
	if err := copyFile(newPath, exePath); err != nil {
		// Attempt rollback
		_ = os.Rename(oldBackup, exePath)
		return fmt.Errorf("复制新版本失败: %w", err)
	}

	// Success – remove the old backup
	_ = os.Remove(oldBackup)
	return nil
}

// copyFile copies src to dst, preserving the source file's permission bits.
func copyFile(src, dst string) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	// Get permissions from source
	srcInfo, err := srcFile.Stat()
	if err != nil {
		return err
	}

	dstFile, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, srcInfo.Mode())
	if err != nil {
		return err
	}
	defer dstFile.Close()

	if _, err := io.Copy(dstFile, srcFile); err != nil {
		return err
	}

	return dstFile.Sync()
}
