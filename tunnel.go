package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ConnectRequest struct {
	PeerNode   string `json:"peerNode"`
	Protocol   string `json:"protocol"`
	TargetHost string `json:"targetHost"`
	TargetPort int    `json:"targetPort"`
	LocalPort  int    `json:"localPort"`
	LocalNode  string `json:"-"`
}

type TunnelStatus struct {
	Running       bool   `json:"running"`
	Connected     bool   `json:"connected"`
	PeerNode      string `json:"peerNode"`
	Protocol      string `json:"protocol"`
	TargetAddress string `json:"targetAddress"`
	LocalAddress  string `json:"localAddress"`
	StartedAt     string `json:"startedAt,omitempty"`
	Log           string `json:"log,omitempty"`
}

type TunnelManager struct {
	mu           sync.Mutex
	stopping     bool
	stopDone     chan struct{}
	cmd          *exec.Cmd
	workDir      string
	done         chan struct{}
	status       TunnelStatus
	cancel       context.CancelFunc
	log          strings.Builder
	secret       string
	listenMarker string
}

func NewTunnelManager() *TunnelManager { return &TunnelManager{} }

func (m *TunnelManager) Done() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.done
}

func (m *TunnelManager) Status() *TunnelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	status := m.status
	status.Log = m.log.String()
	return &status
}

func (m *TunnelManager) WaitConnected(ctx context.Context, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		m.mu.Lock()
		connected := m.status.Connected
		running := m.cmd != nil
		lastLog := ""
		if m.log.Len() > 0 {
			lines := strings.Split(m.log.String(), "\n")
			lastLog = lines[len(lines)-1]
		}
		m.mu.Unlock()
		if connected {
			return nil
		}
		if !running {
			if lastLog != "" {
				return fmt.Errorf("OpenP2P 隧道进程已退出：%s", lastLog)
			}
			return errors.New("OpenP2P 隧道进程已退出")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errors.New("等待 OpenP2P 远端服务隧道就绪超时")
		case <-ticker.C:
		}
	}
}

func (m *TunnelManager) Start(binary, token string, request ConnectRequest) (TunnelStatus, error) {
	request.PeerNode = strings.TrimSpace(request.PeerNode)
	request.Protocol = strings.ToLower(strings.TrimSpace(request.Protocol))
	request.TargetHost = strings.TrimSpace(request.TargetHost)
	if err := validateConnectRequest(request); err != nil {
		return *m.Status(), err
	}
	if request.LocalNode == "" || len(request.LocalNode) < 8 || len(request.LocalNode) > 31 {
		return *m.Status(), errors.New("本机节点名称需为 8–31 位")
	}
	if err := checkLocalPort(request.Protocol, request.LocalPort); err != nil {
		return *m.Status(), err
	}
	m.mu.Lock()
	if m.stopping {
		m.mu.Unlock()
		return *m.Status(), errors.New("OpenP2P 会话正在关闭")
	}
	if m.cmd != nil {
		m.mu.Unlock()
		return *m.Status(), errors.New("已有远程连接，请先断开")
	}
	m.log.Reset()
	m.secret = token
	m.listenMarker = fmt.Sprintf("listen on port %s:%d start", request.Protocol, request.LocalPort)
	args := []string{"-node", uniqueNode(request.LocalNode), "-sharebandwidth", "0", "-appname", "BakaRemote-" + strconv.Itoa(request.LocalPort), "-peernode", request.PeerNode, "-dstip", request.TargetHost, "-dstport", strconv.Itoa(request.TargetPort), "-srcport", strconv.Itoa(request.LocalPort), "-protocol", request.Protocol, "-whitelist", "localhost"}
	cmd := exec.Command(binary, args...)
	cmd.Env = openP2PEnvironment(token)
	workDir, err := makeWorkDir()
	if err != nil {
		m.secret = ""
		m.mu.Unlock()
		return m.status, err
	}
	sessionBinary, err := copyOpenP2PToSession(binary, workDir)
	if err != nil {
		m.secret = ""
		_ = os.RemoveAll(workDir)
		m.mu.Unlock()
		return m.status, err
	}
	cmd.Path = sessionBinary
	cmd.Args[0] = sessionBinary
	cmd.Dir = workDir
	setHiddenWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = os.RemoveAll(workDir)
		m.mu.Unlock()
		return m.status, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = os.RemoveAll(workDir)
		m.mu.Unlock()
		return m.status, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := cmd.Start(); err != nil {
		cancel()
		_ = os.RemoveAll(workDir)
		m.mu.Unlock()
		return m.status, fmt.Errorf("启动 OpenP2P 失败：%w", err)
	}
	m.cmd, m.cancel, m.workDir = cmd, cancel, workDir
	done := make(chan struct{})
	m.done = done
	m.status = TunnelStatus{Running: true, PeerNode: request.PeerNode, Protocol: request.Protocol, TargetAddress: net.JoinHostPort(request.TargetHost, strconv.Itoa(request.TargetPort)), LocalAddress: net.JoinHostPort("127.0.0.1", strconv.Itoa(request.LocalPort)), StartedAt: time.Now().Format(time.RFC3339)}
	m.mu.Unlock()
	go m.readOutput(ctx, stdout)
	go m.readOutput(ctx, stderr)
	go func() {
		defer close(done)
		err := cmd.Wait()
		cancel()
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.cmd == cmd {
			m.cmd = nil
			m.workDir = ""
			m.secret = ""
			m.status.Connected = false
			if err != nil {
				m.appendLogLocked("OpenP2P 已退出：" + err.Error())
			}
			m.status.Running = false
		}
		_ = os.RemoveAll(workDir)
	}()
	return *m.Status(), nil
}

func (m *TunnelManager) readOutput(ctx context.Context, source interface{ Read([]byte) (int, error) }) {
	scanner := bufio.NewScanner(source)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return
		default:
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		m.mu.Lock()
		m.appendLogLocked(line)
		m.mu.Unlock()
	}
}

func (m *TunnelManager) appendLogLocked(line string) {
	if m.secret != "" {
		line = strings.ReplaceAll(line, m.secret, "[REDACTED]")
	}
	if m.log.Len() > 7000 {
		m.log.Reset()
	}
	if m.log.Len() > 0 {
		m.log.WriteByte('\n')
	}
	if len(line) > 1000 {
		line = line[:1000]
	}
	m.log.WriteString(line)
	if m.status.Protocol == "p2p" && strings.Contains(strings.ToLower(line), "login ok") {
		m.status.Connected = true
	}
	if m.listenMarker != "" && strings.Contains(strings.ToLower(line), m.listenMarker) {
		m.status.Connected = true
	}
}

func (m *TunnelManager) Stop() (TunnelStatus, error) {
	m.mu.Lock()
	if m.stopping {
		stopDone := m.stopDone
		m.mu.Unlock()
		<-stopDone
		return *m.Status(), nil
	}
	cmd, cancel, done := m.cmd, m.cancel, m.done
	if cmd == nil || cmd.Process == nil {
		m.status.Running = false
		m.status.Connected = false
		status := m.status
		m.mu.Unlock()
		return status, nil
	}
	m.stopping = true
	m.stopDone = make(chan struct{})
	stopDone := m.stopDone
	m.cmd = nil
	m.status.Running = false
	m.status.Connected = false
	workDir := m.workDir
	m.workDir = ""
	m.secret = ""
	if cancel != nil {
		cancel()
	}
	m.mu.Unlock()
	err := cmd.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		err = nil
	}
	if done != nil {
		<-done
	}
	_ = os.RemoveAll(workDir)
	m.mu.Lock()
	m.cancel = nil
	m.done = nil
	m.stopping = false
	m.stopDone = nil
	close(stopDone)
	status := m.status
	status.Log = m.log.String()
	m.mu.Unlock()
	return status, err
}

func uniqueNode(base string) string {
	var randomBytes [4]byte
	if _, err := rand.Read(randomBytes[:]); err != nil {
		return normalizeNodeName(base + "-client-" + strconv.FormatInt(time.Now().UnixNano()%100000000, 36))
	}
	suffix := hex.EncodeToString(randomBytes[:])
	prefix := normalizeNodeName(base)
	if len(prefix) > 20 {
		prefix = prefix[:20]
	}
	return strings.Trim(prefix+"-"+suffix, "-")
}

func makeWorkDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir = filepath.Join(dir, "BakaRemote", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return os.MkdirTemp(dir, "openp2p-")
}

func copyOpenP2PToSession(source, workDir string) (string, error) {
	input, err := os.Open(source)
	if err != nil {
		return "", fmt.Errorf("打开 OpenP2P 可执行文件失败：%w", err)
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 128*1024*1024 {
		return "", errors.New("OpenP2P 可执行文件大小或类型异常")
	}
	name := "openp2p" + filepath.Ext(source)
	if name == "." || name == string(filepath.Separator) || name == "" {
		return "", errors.New("OpenP2P 可执行文件名无效")
	}
	destination := filepath.Join(workDir, name)
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return "", fmt.Errorf("创建隔离的 OpenP2P 会话程序失败：%w", err)
	}
	written, copyErr := io.Copy(output, io.LimitReader(input, info.Size()+1))
	syncErr := output.Sync()
	closeErr := output.Close()
	if copyErr != nil {
		_ = os.Remove(destination)
		return "", copyErr
	}
	if syncErr != nil {
		_ = os.Remove(destination)
		return "", syncErr
	}
	if closeErr != nil {
		_ = os.Remove(destination)
		return "", closeErr
	}
	if written != info.Size() {
		_ = os.Remove(destination)
		return "", errors.New("OpenP2P 会话程序复制校验失败")
	}
	return destination, nil
}

func cleanupStaleWorkDirs() {
	dir, err := os.UserConfigDir()
	if err != nil {
		return
	}
	entries, err := os.ReadDir(filepath.Join(dir, "BakaRemote", "sessions"))
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "openp2p-") {
			_ = os.RemoveAll(filepath.Join(dir, "BakaRemote", "sessions", entry.Name()))
		}
	}
}

func openP2PEnvironment(token string) []string {
	environment := os.Environ()
	filtered := make([]string, 0, len(environment)+1)
	for _, entry := range environment {
		key, _, ok := strings.Cut(entry, "=")
		if ok && (strings.EqualFold(key, "OPENP2P_TOKEN") || strings.EqualFold(key, "BAKA_REMOTE_BOOTSTRAP_TOKEN")) {
			continue
		}
		filtered = append(filtered, entry)
	}
	return append(filtered, "OPENP2P_TOKEN="+token)
}

func (m *TunnelManager) StartHost(binary, token, node string) (TunnelStatus, error) {
	if len(node) < 8 || len(node) > 31 {
		return *m.Status(), errors.New("本机节点名称需为 8–31 位")
	}
	m.mu.Lock()
	if m.stopping {
		m.mu.Unlock()
		return *m.Status(), errors.New("OpenP2P 会话正在关闭")
	}
	if m.cmd != nil {
		m.mu.Unlock()
		return *m.Status(), errors.New("OpenP2P 节点已在运行")
	}
	m.log.Reset()
	m.secret = token
	cmd := exec.Command(binary, "-node", node, "-sharebandwidth", "0")
	cmd.Env = openP2PEnvironment(token)
	workDir, err := makeWorkDir()
	if err != nil {
		m.secret = ""
		m.mu.Unlock()
		return m.status, err
	}
	sessionBinary, err := copyOpenP2PToSession(binary, workDir)
	if err != nil {
		m.secret = ""
		_ = os.RemoveAll(workDir)
		m.mu.Unlock()
		return m.status, err
	}
	cmd.Path = sessionBinary
	cmd.Args[0] = sessionBinary
	cmd.Dir = workDir
	setHiddenWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = os.RemoveAll(workDir)
		m.mu.Unlock()
		return m.status, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = os.RemoveAll(workDir)
		m.mu.Unlock()
		return m.status, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := cmd.Start(); err != nil {
		cancel()
		_ = os.RemoveAll(workDir)
		m.mu.Unlock()
		return m.status, fmt.Errorf("启动 OpenP2P 主机节点失败：%w", err)
	}
	m.cmd, m.cancel, m.workDir = cmd, cancel, workDir
	done := make(chan struct{})
	m.done = done
	m.status = TunnelStatus{Running: true, PeerNode: node, Protocol: "p2p", TargetAddress: "此设备", StartedAt: time.Now().Format(time.RFC3339)}
	m.mu.Unlock()
	go m.readOutput(ctx, stdout)
	go m.readOutput(ctx, stderr)
	go func() {
		defer close(done)
		err := cmd.Wait()
		cancel()
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.cmd == cmd {
			m.cmd = nil
			m.workDir = ""
			m.secret = ""
			m.status.Connected = false
			if err != nil {
				m.appendLogLocked("OpenP2P 已退出：" + err.Error())
			}
			m.status.Running = false
		}
		_ = os.RemoveAll(workDir)
	}()
	return *m.Status(), nil
}

func validateConnectRequest(r ConnectRequest) error {
	if len(r.PeerNode) < 8 || len(r.PeerNode) > 31 {
		return errors.New("对端节点名称需为 8–31 位")
	}
	for _, c := range r.PeerNode {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return errors.New("对端节点名称只允许字母、数字、连字符和下划线")
		}
	}
	if r.Protocol != "tcp" && r.Protocol != "udp" {
		return errors.New("协议仅支持 TCP 或 UDP")
	}
	if r.Protocol == "udp" {
		return errors.New("OpenP2P 的 UDP 监听绑定到所有网络接口；Baka Remote 当前仅开放可限制回环访问的 TCP 映射")
	}
	if r.TargetHost == "" || strings.ContainsAny(r.TargetHost, " \r\n\x00") {
		return errors.New("目标地址无效")
	}
	if ip := net.ParseIP(r.TargetHost); ip == nil {
		if len(r.TargetHost) > 253 || strings.ContainsAny(r.TargetHost, "/\\:@[]") {
			return errors.New("目标地址无效")
		}
	}
	if r.TargetPort < 1 || r.TargetPort > 65535 {
		return errors.New("目标端口需在 1–65535 之间")
	}
	if r.LocalPort < 1024 || r.LocalPort > 65535 {
		return errors.New("本地端口需在 1024–65535 之间")
	}
	return nil
}

func checkLocalPort(protocol string, port int) error {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	var listener net.Listener
	var packet net.PacketConn
	var err error
	if protocol == "udp" {
		packet, err = net.ListenPacket("udp", address)
	} else {
		listener, err = net.Listen("tcp", address)
	}
	if err != nil {
		return fmt.Errorf("本地端口 %d 已被占用：%w", port, err)
	}
	if listener != nil {
		return listener.Close()
	}
	return packet.Close()
}
