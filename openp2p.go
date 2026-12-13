package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	stdruntime "runtime"
	"strings"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

const openP2PReleaseAPI = "https://api.github.com/repos/openp2p-cn/openp2p/releases/latest"

type githubRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		URL    string `json:"browser_download_url"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

func findOpenP2P() string {
	name := "openp2p"
	if stdruntime.GOOS == "windows" {
		name += ".exe"
	}
	if path, err := exec.LookPath(name); err == nil {
		absolute, absErr := filepath.Abs(path)
		if absErr == nil && validateOpenP2P(absolute) == nil {
			return absolute
		}
	}
	if dir, err := os.UserConfigDir(); err == nil {
		candidate := filepath.Join(dir, "BakaRemote", "openp2p", name)
		if fileExists(candidate) {
			return candidate
		}
		versions, _ := filepath.Glob(filepath.Join(dir, "BakaRemote", "openp2p", "*", name))
		for i := len(versions) - 1; i >= 0; i-- {
			if validateOpenP2P(versions[i]) == nil {
				return versions[i]
			}
		}
	}
	return ""
}

func openP2PVersion(binary string) string {
	_ = binary
	return "已就绪"
}

func validateOpenP2P(binary string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-h")
	setHiddenWindow(cmd)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return errors.New("验证 OpenP2P 客户端超时")
	}
	if len(output) > 128*1024 || !strings.Contains(strings.ToLower(string(output)), "usage:") || !strings.Contains(string(output), "-peernode") || !strings.Contains(string(output), "-token") {
		return errors.New("所选文件不是兼容的 OpenP2P 命令行客户端")
	}
	if err != nil {
		// OpenP2P prints help and exits with a nonzero status when no command is provided.
		return nil
	}
	return nil
}

func downloadOpenP2P() (string, error) {
	if stdruntime.GOOS != "windows" || stdruntime.GOARCH != "amd64" {
		return "", errors.New("自动安装目前提供 Windows x64 客户端，请手动选择其他平台的 OpenP2P 可执行文件")
	}
	client := &http.Client{Timeout: 90 * time.Second}
	request, _ := http.NewRequest(http.MethodGet, openP2PReleaseAPI, nil)
	request.Header.Set("User-Agent", "BakaRemote")
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("查询 OpenP2P 官方版本失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub Release API 返回状态 %s", response.Status)
	}
	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(response.Body, 4*1024*1024)).Decode(&release); err != nil {
		return "", fmt.Errorf("读取 Release 信息失败：%w", err)
	}
	assetName := "openp2p-" + strings.TrimPrefix(release.TagName, "v") + ".windows-amd64.zip"
	if !validReleaseTag(release.TagName) {
		return "", errors.New("OpenP2P Release 版本标签格式无效")
	}
	var asset *struct {
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		URL    string `json:"browser_download_url"`
		Digest string `json:"digest"`
	}
	for i := range release.Assets {
		if release.Assets[i].Name == assetName {
			asset = &release.Assets[i]
			break
		}
	}
	if asset == nil {
		return "", fmt.Errorf("官方 Release 中没有找到 %s", assetName)
	}
	assetURL, err := url.Parse(asset.URL)
	if err != nil || assetURL.Scheme != "https" || assetURL.Host != "github.com" {
		return "", errors.New("OpenP2P 安装包链接不是受信任的 GitHub HTTPS 地址")
	}
	if asset.Size < 1024 || asset.Size > 80*1024*1024 {
		return "", errors.New("官方安装包大小异常")
	}
	request, _ = http.NewRequest(http.MethodGet, asset.URL, nil)
	request.Header.Set("User-Agent", "BakaRemote")
	response, err = client.Do(request)
	if err != nil {
		return "", fmt.Errorf("下载 OpenP2P 失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载 OpenP2P 失败：%s", response.Status)
	}
	archiveData, err := io.ReadAll(io.LimitReader(response.Body, asset.Size+1))
	if err != nil {
		return "", fmt.Errorf("读取 OpenP2P 安装包失败：%w", err)
	}
	if int64(len(archiveData)) != asset.Size {
		return "", errors.New("OpenP2P 安装包大小校验失败")
	}
	if !strings.HasPrefix(asset.Digest, "sha256:") {
		return "", errors.New("官方 Release 未提供 SHA-256 摘要，取消安装")
	}
	hash := sha256.Sum256(archiveData)
	if hex.EncodeToString(hash[:]) != strings.TrimPrefix(asset.Digest, "sha256:") {
		return "", errors.New("OpenP2P 安装包 SHA-256 校验失败")
	}
	archive, err := zip.NewReader(bytes.NewReader(archiveData), int64(len(archiveData)))
	if err != nil {
		return "", fmt.Errorf("打开 OpenP2P 安装包失败：%w", err)
	}
	for _, file := range archive.File {
		if filepath.Base(file.Name) != "openp2p.exe" || file.FileInfo().IsDir() {
			continue
		}
		configDir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		tag := strings.TrimPrefix(release.TagName, "v")
		dir := filepath.Join(configDir, "BakaRemote", "openp2p", filepath.Clean(tag))
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
		destination := filepath.Join(dir, "openp2p.exe")
		if fileExists(destination) {
			if err := validateOpenP2P(destination); err == nil {
				return destination, nil
			}
		}
		if err := extractVerifiedFile(file, destination); err != nil {
			return "", err
		}
		return destination, nil
	}
	return "", errors.New("OpenP2P 官方安装包中缺少 openp2p.exe")
}

func validReleaseTag(tag string) bool {
	tag = strings.TrimPrefix(tag, "v")
	if tag == "" || len(tag) > 64 {
		return false
	}
	if tag == "." || tag == ".." || strings.HasPrefix(tag, ".") {
		return false
	}
	for _, char := range tag {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || char == '.' || char == '-' || char == '_') {
			return false
		}
	}
	return true
}

func extractVerifiedFile(file *zip.File, destination string) error {
	if file.UncompressedSize64 > 64*1024*1024 {
		return errors.New("OpenP2P 执行文件大小异常")
	}
	reader, err := file.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	temp := destination + ".tmp"
	out, err := os.OpenFile(temp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(out, io.LimitReader(reader, int64(file.UncompressedSize64)+1))
	closeErr := out.Close()
	if copyErr != nil {
		os.Remove(temp)
		return copyErr
	}
	if closeErr != nil {
		os.Remove(temp)
		return closeErr
	}
	if uint64(written) != file.UncompressedSize64 {
		os.Remove(temp)
		return errors.New("OpenP2P 执行文件解压校验失败")
	}
	if err := replaceFile(temp, destination); err != nil {
		removeOpenP2PBinary(temp)
		return err
	}
	return nil
}

func pickOpenP2P(ctx context.Context) (string, error) {
	name := "OpenP2P executable"
	if stdruntime.GOOS == "windows" {
		name = "openp2p.exe"
	}
	return wailsruntime.OpenFileDialog(ctx, wailsruntime.OpenDialogOptions{Title: "选择 OpenP2P 客户端", Filters: []wailsruntime.FileFilter{{DisplayName: name, Pattern: "openp2p*"}}})
}
