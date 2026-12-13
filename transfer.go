package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type TransferRequest struct {
	PeerID             string `json:"peerId"`
	Direction          string `json:"direction"`
	Username           string `json:"username"`
	Password           string `json:"password"`
	LocalPath          string `json:"localPath"`
	RemotePath         string `json:"remotePath"`
	TrustedFingerprint string `json:"trustedFingerprint"`
}

type TransferResult struct {
	FileName   string `json:"fileName"`
	Bytes      int64  `json:"bytes"`
	RemotePath string `json:"remotePath"`
	Direction  string `json:"direction"`
}

func pickTransferFile(ctx context.Context) (string, error) {
	return runtime.OpenFileDialog(ctx, runtime.OpenDialogOptions{Title: "选择上传文件", Filters: []runtime.FileFilter{{DisplayName: "所有文件", Pattern: "*"}}})
}

func pickTransferSavePath(ctx context.Context, remotePath string) (string, error) {
	name := filepath.Base(strings.ReplaceAll(remotePath, `\`, "/"))
	if name == "." || name == "/" || name == "" {
		name = "download"
	}
	return runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{Title: "保存远程文件", DefaultFilename: name, CanCreateDirectories: true})
}

func transferFile(ctx context.Context, manager *TunnelManager, binary, token, node string, peer Peer, request TransferRequest) (TransferResult, error) {
	request.Username = strings.TrimSpace(request.Username)
	if err := validateTransferRequest(peer, request); err != nil {
		return TransferResult{}, err
	}
	defer func() { request.Password = "" }()
	status, err := manager.Start(binary, token, ConnectRequest{PeerNode: peer.NodeName, Protocol: "tcp", TargetHost: peer.Host, TargetPort: peer.Port, LocalPort: peer.LocalPort, LocalNode: node})
	if err != nil {
		return TransferResult{}, err
	}
	defer manager.Stop()
	address := status.LocalAddress
	deadline := time.NewTimer(45 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		conn, err := net.DialTimeout("tcp", address, 250*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			break
		}
		select {
		case <-ctx.Done():
			return TransferResult{}, ctx.Err()
		case <-deadline.C:
			return TransferResult{}, fmt.Errorf("等待 OpenP2P SSH 通道就绪超时：%w", err)
		case <-ticker.C:
		}
	}
	if err := ctx.Err(); err != nil {
		return TransferResult{}, err
	}
	hostKeyCallback, err := systemKnownHostsCallback(peer.NodeName, peer.Host, request.TrustedFingerprint)
	if err != nil {
		return TransferResult{}, err
	}
	config := &ssh.ClientConfig{User: request.Username, Auth: []ssh.AuthMethod{ssh.PasswordCallback(func() (string, error) { password := request.Password; request.Password = ""; return password, nil })}, HostKeyCallback: hostKeyCallback, Timeout: 12 * time.Second}
	dialer := &net.Dialer{Timeout: 12 * time.Second}
	connection, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		request.Password = ""
		return TransferResult{}, fmt.Errorf("连接本机 SFTP 隧道失败：%w", err)
	}
	stopClose := context.AfterFunc(ctx, func() { _ = connection.Close() })
	defer stopClose()
	_ = connection.SetDeadline(time.Now().Add(12 * time.Second))
	sshConnection, channels, requests, err := ssh.NewClientConn(connection, address, config)
	request.Password = ""
	config.Auth = nil
	if err != nil {
		return TransferResult{}, fmt.Errorf("SSH/SFTP 连接失败：%w。请确认目标主机密钥已写入 known_hosts，且 SSH 密码正确", err)
	}
	stopClose()
	_ = connection.SetDeadline(time.Time{})
	if err := ctx.Err(); err != nil {
		_ = sshConnection.Close()
		return TransferResult{}, err
	}
	client := ssh.NewClient(sshConnection, channels, requests)
	defer client.Close()
	stopSFTPSetup := context.AfterFunc(ctx, func() { _ = client.Close() })
	sftpClient, err := sftp.NewClient(client, sftp.MaxPacket(1<<15))
	stopSFTPSetup()
	if err != nil {
		return TransferResult{}, fmt.Errorf("创建 SFTP 会话失败：%w", err)
	}
	defer sftpClient.Close()
	if request.Direction == "upload" {
		return uploadFile(ctx, sftpClient, request)
	}
	return downloadFile(ctx, sftpClient, request)
}

func validateTransferRequest(peer Peer, request TransferRequest) error {
	if strings.TrimSpace(request.Username) == "" || len(request.Username) > 128 {
		return errors.New("SSH 用户名不能为空，且最多 128 个字符")
	}
	if strings.ContainsAny(request.Username+request.RemotePath+request.Password, "\r\n\x00") {
		return errors.New("SFTP 字段包含不支持的控制字符")
	}
	if len(request.Password) == 0 || len(request.Password) > 1024 {
		return errors.New("请输入 SSH 密码，最长 1024 个字符")
	}
	if request.Direction != "upload" && request.Direction != "download" {
		return errors.New("传输方向无效")
	}
	if request.RemotePath == "" || len(request.RemotePath) > 4096 {
		return errors.New("远程路径不能为空，且最多 4096 个字符")
	}
	if request.Direction == "upload" && (request.LocalPath == "" || !fileExists(request.LocalPath)) {
		return errors.New("请选择有效的本地上传文件")
	}
	if request.Direction == "download" && request.LocalPath == "" {
		return errors.New("请选择本地保存路径")
	}
	if request.TrustedFingerprint != "" && (len(request.TrustedFingerprint) > 128 || !strings.HasPrefix(request.TrustedFingerprint, "SHA256:")) {
		return errors.New("主机指纹格式应为 SSH SHA256: 前缀")
	}
	if peer.Protocol != "tcp" || peer.Port != 22 {
		return errors.New("SFTP 需要 TCP/22 SSH 设备配置")
	}
	return validateConnectRequest(ConnectRequest{PeerNode: peer.NodeName, Protocol: "tcp", TargetHost: peer.Host, TargetPort: peer.Port, LocalPort: peer.LocalPort})
}

func systemKnownHostsCallback(peerNode, peerHost, trustedFingerprint string) (ssh.HostKeyCallback, error) {
	knownHostsPath := filepath.Join(os.Getenv("USERPROFILE"), ".ssh", "known_hosts")
	if os.Getenv("USERPROFILE") == "" {
		if current, err := user.Current(); err == nil {
			knownHostsPath = filepath.Join(current.HomeDir, ".ssh", "known_hosts")
		}
	}
	if knownHostsPath == filepath.Join(".ssh", "known_hosts") {
		return nil, errors.New("找不到当前用户主目录")
	}
	if _, err := os.Stat(knownHostsPath); err != nil {
		return fingerprintCallback(trustedFingerprint, true), nil
	}
	callback, err := knownhosts.New(knownHostsPath)
	if err != nil {
		return nil, fmt.Errorf("读取 SSH known_hosts 失败：%w", err)
	}
	addresses := []string{net.JoinHostPort(peerNode, "22"), net.JoinHostPort(peerHost, "22")}
	return func(_ string, remote net.Addr, key ssh.PublicKey) error {
		var recordedMismatch error
		for _, address := range addresses {
			err := callback(address, remote, key)
			if err == nil {
				return nil
			}
			var keyError *knownhosts.KeyError
			if !errors.As(err, &keyError) {
				return err
			}
			if len(keyError.Want) > 0 && recordedMismatch == nil {
				recordedMismatch = err
			}
		}
		if recordedMismatch != nil {
			return recordedMismatch
		}
		return fingerprintCallback(trustedFingerprint, false)("", remote, key)
	}, nil
}

func fingerprintCallback(trustedFingerprint string, missingFile bool) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fingerprint := ssh.FingerprintSHA256(key)
		if strings.TrimSpace(trustedFingerprint) != "" && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(trustedFingerprint)), []byte(fingerprint)) == 1 {
			return nil
		}
		if missingFile {
			return fmt.Errorf("当前用户尚未配置 known_hosts。请通过独立可信渠道核对主机指纹 %s，再将完整指纹粘贴到确认栏。确认只作用于本次连接", fingerprint)
		}
		return fmt.Errorf("SSH 主机尚未信任。请通过独立可信渠道核对 SHA256 指纹 %s，然后在指纹确认栏粘贴该完整指纹并重试；此确认只对本次传输生效", fingerprint)
	}
}

func uploadFile(ctx context.Context, client *sftp.Client, request TransferRequest) (TransferResult, error) {
	input, err := os.Open(request.LocalPath)
	if err != nil {
		return TransferResult{}, err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return TransferResult{}, err
	}
	if !info.Mode().IsRegular() {
		return TransferResult{}, errors.New("当前仅支持传输普通文件")
	}
	if info.Size() > 20*1024*1024*1024 {
		return TransferResult{}, errors.New("单文件最大传输体积为 20 GiB")
	}
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return TransferResult{}, err
	}
	temporaryRemote := request.RemotePath + ".bakaremote-" + hex.EncodeToString(nonce[:]) + ".tmp"
	remote, err := client.OpenFile(temporaryRemote, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return TransferResult{}, fmt.Errorf("无法创建远程目标文件：%w", err)
	}
	stopRemoteClose := context.AfterFunc(ctx, func() { _ = remote.Close() })
	written, copyErr := copyWithContext(ctx, remote, input)
	stopRemoteClose()
	closeErr := remote.Close()
	if copyErr != nil {
		_ = client.Remove(temporaryRemote)
		return TransferResult{}, copyErr
	}
	if closeErr != nil {
		_ = client.Remove(temporaryRemote)
		return TransferResult{}, closeErr
	}
	if err := ctx.Err(); err != nil {
		_ = client.Remove(temporaryRemote)
		return TransferResult{}, err
	}
	if err := client.PosixRename(temporaryRemote, request.RemotePath); err != nil {
		_ = client.Remove(temporaryRemote)
		return TransferResult{}, fmt.Errorf("文件已传输到临时远程文件，但服务器原子替换失败：%w", err)
	}
	return TransferResult{FileName: info.Name(), Bytes: written, RemotePath: request.RemotePath, Direction: "upload"}, nil
}

func downloadFile(ctx context.Context, client *sftp.Client, request TransferRequest) (TransferResult, error) {
	remote, err := client.Open(request.RemotePath)
	if err != nil {
		return TransferResult{}, fmt.Errorf("无法打开远程文件：%w", err)
	}
	defer remote.Close()
	stopRemoteClose := context.AfterFunc(ctx, func() { _ = remote.Close() })
	defer stopRemoteClose()
	info, err := remote.Stat()
	if err != nil {
		return TransferResult{}, err
	}
	if !info.Mode().IsRegular() {
		return TransferResult{}, errors.New("当前仅支持下载普通文件")
	}
	if info.Size() > 20*1024*1024*1024 {
		return TransferResult{}, errors.New("单文件最大传输体积为 20 GiB")
	}
	if err := os.MkdirAll(filepath.Dir(request.LocalPath), 0700); err != nil {
		return TransferResult{}, err
	}
	output, err := os.CreateTemp(filepath.Dir(request.LocalPath), ".bakaremote-download-*")
	if err != nil {
		return TransferResult{}, err
	}
	temp := output.Name()
	defer os.Remove(temp)
	written, copyErr := copyWithContext(ctx, output, remote)
	syncErr := output.Sync()
	closeErr := output.Close()
	if copyErr != nil {
		return TransferResult{}, copyErr
	}
	if syncErr != nil {
		return TransferResult{}, syncErr
	}
	if closeErr != nil {
		return TransferResult{}, closeErr
	}
	if written != info.Size() {
		return TransferResult{}, errors.New("下载文件大小与远端报告不符，未替换目标文件")
	}
	if err := replaceFile(temp, request.LocalPath); err != nil {
		return TransferResult{}, err
	}
	return TransferResult{FileName: info.Name(), Bytes: written, RemotePath: request.RemotePath, Direction: "download"}, nil
}

func copyWithContext(ctx context.Context, destination io.Writer, source io.Reader) (int64, error) {
	buffer := make([]byte, 128*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, readErr := source.Read(buffer)
		if n > 0 {
			written, writeErr := destination.Write(buffer[:n])
			total += int64(written)
			if writeErr != nil {
				return total, writeErr
			}
			if written != n {
				return total, io.ErrShortWrite
			}
		}
		if readErr == io.EOF {
			return total, nil
		}
		if readErr != nil {
			return total, readErr
		}
	}
}
