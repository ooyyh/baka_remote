package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

type App struct {
	ctx                    context.Context
	mu                     sync.Mutex
	opMu                   sync.Mutex
	transferMu             sync.Mutex
	transferCancel         context.CancelFunc
	hostStartCancel        context.CancelFunc
	hostStartDone          chan struct{}
	settings               Settings
	manager                *TunnelManager
	host                   *TunnelManager
	startupNotice          string
	desktopAgent           *DesktopAgent
	desktopController      *DesktopController
	desktopHostWatchCancel context.CancelFunc
	desktopHostWatchDone   chan struct{}
}

type Settings struct {
	NodeName        string `json:"nodeName"`
	DeviceCode      string `json:"deviceCode"`
	ControlPassword string `json:"controlPassword"`
	Token           string `json:"token"`
	OpenP2PPath     string `json:"openP2pPath"`
	StartOnBoot     bool   `json:"startOnBoot"`
	Peers           []Peer `json:"peers"`
}

type Peer struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	NodeName  string `json:"nodeName"`
	Protocol  string `json:"protocol"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	LocalPort int    `json:"localPort"`
}

type AppState struct {
	Settings         Settings           `json:"settings"`
	HasToken         bool               `json:"hasToken"`
	OpenP2PInstalled bool               `json:"openP2pInstalled"`
	OpenP2PVersion   string             `json:"openP2pVersion"`
	Tunnel           *TunnelStatus      `json:"tunnel,omitempty"`
	Host             *TunnelStatus      `json:"host,omitempty"`
	Platform         string             `json:"platform"`
	StartupNotice    string             `json:"startupNotice,omitempty"`
	DesktopHost      DesktopHostState   `json:"desktopHost"`
	DesktopViewer    DesktopViewerState `json:"desktopViewer"`
}

func NewApp() *App {
	return &App{manager: NewTunnelManager(), host: NewTunnelManager(), desktopAgent: NewDesktopAgent(), desktopController: NewDesktopController()}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	cleanupStaleWorkDirs()
	settings, err := loadSettings()
	if err == nil {
		a.settings = settings
	} else if !errors.Is(err, os.ErrNotExist) {
		a.startupNotice = "读取加密设置失败，请检查系统凭据库或重新配置"
	}
	needsSave := false
	if a.settings.NodeName == "" {
		a.settings.NodeName = defaultNodeName()
		needsSave = true
	}
	if a.settings.DeviceCode == "" {
		code, err := newDesktopDeviceCode()
		if err != nil {
			a.startupNotice = "生成设备码失败：" + err.Error()
		} else {
			a.settings.DeviceCode = code
			needsSave = true
		}
	}
	if a.settings.DeviceCode != "" && validateDesktopDeviceCode(normalizeDesktopDeviceCode(a.settings.DeviceCode)) != nil {
		code, err := newDesktopDeviceCode()
		if err != nil {
			a.startupNotice = "修复设备码失败：" + err.Error()
		} else {
			a.settings.DeviceCode = code
			needsSave = true
		}
	}
	if a.settings.ControlPassword == "" {
		password, err := newDesktopControlPassword()
		if err != nil {
			a.startupNotice = "生成远控密码失败：" + err.Error()
		} else {
			a.settings.ControlPassword = password
			needsSave = true
		}
	}
	if a.settings.ControlPassword != "" && len(normalizeDesktopControlPassword(a.settings.ControlPassword)) < 12 {
		password, err := newDesktopControlPassword()
		if err != nil {
			a.startupNotice = "修复远控密码失败：" + err.Error()
		} else {
			a.settings.ControlPassword = password
			needsSave = true
		}
	}
	if a.settings.DeviceCode != "" && a.settings.ControlPassword != "" {
		if err := a.desktopAgent.ConfigureCredentials(a.settings.DeviceCode, a.settings.ControlPassword); err != nil {
			a.startupNotice = "初始化远控凭证失败：" + err.Error()
		}
	}
	if a.settings.OpenP2PPath == "" {
		a.settings.OpenP2PPath = findOpenP2P()
	}
	bootstrapToken := os.Getenv("BAKA_REMOTE_BOOTSTRAP_TOKEN")
	_ = os.Unsetenv("BAKA_REMOTE_BOOTSTRAP_TOKEN")
	if a.settings.Token == "" && bootstrapToken != "" {
		if _, err := strconv.ParseUint(bootstrapToken, 10, 64); err == nil {
			a.settings.Token = bootstrapToken
			needsSave = true
		}
	}
	if needsSave {
		if err := saveSettings(a.settings); err != nil {
			a.startupNotice = "保存加密设置失败：" + err.Error()
		}
	}
}

func (a *App) shutdown(context.Context) {
	a.cancelDesktopHostStart()
	if a.desktopController != nil {
		a.desktopController.CancelStart()
	}
	a.transferMu.Lock()
	if a.transferCancel != nil {
		a.transferCancel()
	}
	a.transferMu.Unlock()
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if a.desktopController != nil {
		a.desktopController.Stop()
	}
	a.stopDesktopHostMonitor()
	if a.desktopAgent != nil {
		a.desktopAgent.Stop()
	}
	_, _ = a.manager.Stop()
	_, _ = a.host.Stop()
}

func (a *App) State() AppState {
	a.mu.Lock()
	settings := a.settings
	settings.Peers = append([]Peer(nil), a.settings.Peers...)
	if settings.Peers == nil {
		settings.Peers = []Peer{}
	}
	a.mu.Unlock()
	installed := settings.OpenP2PPath != "" && fileExists(settings.OpenP2PPath)
	version := ""
	if installed {
		version = openP2PVersion(settings.OpenP2PPath)
	}
	hasToken := strings.TrimSpace(settings.Token) != ""
	settings.Token = ""
	password := settings.ControlPassword
	settings.ControlPassword = ""
	desktopHost := a.desktopAgent.State()
	desktopHost.DeviceCode = settings.DeviceCode
	desktopHost.ControlPassword = password
	return AppState{Settings: settings, HasToken: hasToken, OpenP2PInstalled: installed, OpenP2PVersion: version, Tunnel: a.manager.Status(), Host: a.host.Status(), Platform: runtime.GOOS, StartupNotice: a.startupNotice, DesktopHost: desktopHost, DesktopViewer: a.desktopController.State()}
}

func (a *App) SaveSettings(input Settings) (AppState, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	input.NodeName = normalizeNodeName(input.NodeName)
	if len(input.NodeName) < 8 || len(input.NodeName) > 31 {
		return a.State(), errors.New("设备名称需为 8–31 位字母、数字或连字符")
	}
	if strings.ContainsAny(input.Token, "\r\n\x00") {
		return a.State(), errors.New("Token 格式无效")
	}
	if input.Token != "" {
		if _, err := strconv.ParseUint(input.Token, 10, 64); err != nil {
			return a.State(), errors.New("OpenP2P Token 需为数字")
		}
	}
	input.DeviceCode = normalizeDesktopDeviceCode(input.DeviceCode)
	input.ControlPassword = normalizeDesktopControlPassword(input.ControlPassword)
	if input.DeviceCode != "" {
		if err := validateDesktopDeviceCode(input.DeviceCode); err != nil {
			return a.State(), err
		}
	}
	if input.ControlPassword != "" && len(input.ControlPassword) < 12 {
		return a.State(), errors.New("控制密码至少需要 12 位")
	}
	if input.OpenP2PPath != "" {
		abs, err := filepath.Abs(input.OpenP2PPath)
		if err != nil {
			return a.State(), err
		}
		input.OpenP2PPath = abs
		if !fileExists(abs) {
			return a.State(), errors.New("找不到 OpenP2P 可执行文件")
		}
		if err := validateOpenP2P(abs); err != nil {
			return a.State(), err
		}
	}
	a.mu.Lock()
	previous := a.settings
	merged := a.settings
	if input.OpenP2PPath != "" {
		merged.OpenP2PPath = input.OpenP2PPath
	}
	if input.Token != "" {
		merged.Token = input.Token
	}
	if input.DeviceCode != "" {
		merged.DeviceCode = input.DeviceCode
	}
	if input.ControlPassword != "" {
		merged.ControlPassword = input.ControlPassword
	}
	merged.NodeName = input.NodeName
	merged.StartOnBoot = input.StartOnBoot
	merged.Peers = input.Peers
	a.mu.Unlock()
	if err := validateDesktopDeviceCode(merged.DeviceCode); err != nil {
		return a.State(), err
	}
	if len(merged.ControlPassword) < 12 {
		return a.State(), errors.New("控制密码至少需要 12 位")
	}
	credentialsChanged := merged.DeviceCode != previous.DeviceCode || merged.ControlPassword != previous.ControlPassword
	configured := false
	if credentialsChanged && a.desktopAgent != nil {
		if a.desktopAgent.State().Running {
			return a.State(), errors.New("本机桌面服务运行中不能修改设备凭证")
		}
		if err := a.desktopAgent.ConfigureCredentials(merged.DeviceCode, merged.ControlPassword); err != nil {
			return a.State(), err
		}
		configured = true
	}
	if err := applyStartup(input.StartOnBoot); err != nil && input.StartOnBoot {
		if configured {
			a.desktopAgent.RestoreCredentials(previous.DeviceCode, previous.ControlPassword)
		}
		return a.State(), err
	}
	if err := saveSettings(merged); err != nil {
		if configured {
			a.desktopAgent.RestoreCredentials(previous.DeviceCode, previous.ControlPassword)
		}
		return a.State(), err
	}
	a.mu.Lock()
	a.settings = merged
	a.mu.Unlock()
	return a.State(), nil
}

func (a *App) InstallOpenP2P() (AppState, error) {
	path, err := downloadOpenP2P()
	if err != nil {
		return a.State(), err
	}
	a.mu.Lock()
	updated := a.settings
	updated.OpenP2PPath = path
	if err := saveSettings(updated); err != nil {
		a.mu.Unlock()
		return a.State(), err
	}
	a.settings = updated
	a.mu.Unlock()
	return a.State(), nil
}

func (a *App) StartRemote(input ConnectRequest) (TunnelStatus, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if a.host.Status().Running || a.desktopAgent.State().Running || a.desktopController.State().Running {
		return *a.manager.Status(), errors.New("请先停止本机节点，再启动远程连接")
	}
	a.mu.Lock()
	settings := a.settings
	settings.Peers = append([]Peer(nil), a.settings.Peers...)
	a.mu.Unlock()
	if strings.TrimSpace(settings.Token) == "" {
		return *a.manager.Status(), errors.New("请先在设置中填写 OpenP2P Token")
	}
	if settings.OpenP2PPath == "" || !fileExists(settings.OpenP2PPath) {
		return *a.manager.Status(), errors.New("请先安装 OpenP2P 客户端")
	}
	input.LocalNode = settings.NodeName
	return a.manager.Start(settings.OpenP2PPath, settings.Token, input)
}

func (a *App) Connect(input ConnectRequest) (TunnelStatus, error) { return a.StartRemote(input) }

func (a *App) StopRemote() (TunnelStatus, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if a.desktopController.State().Running {
		a.desktopController.Stop()
	}
	return a.manager.Stop()
}

func (a *App) Disconnect() (TunnelStatus, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if a.desktopController.State().Running {
		a.desktopController.Stop()
	}
	return a.manager.Stop()
}

func (a *App) StartHost() (TunnelStatus, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if a.manager.Status().Running || a.desktopAgent.State().Running {
		return *a.host.Status(), errors.New("请先断开远程连接，再启动本机节点")
	}
	a.mu.Lock()
	settings := a.settings
	a.mu.Unlock()
	if strings.TrimSpace(settings.Token) == "" {
		return *a.host.Status(), errors.New("请先在设置中填写 OpenP2P Token")
	}
	if settings.OpenP2PPath == "" || !fileExists(settings.OpenP2PPath) {
		return *a.host.Status(), errors.New("请先安装 OpenP2P 客户端")
	}
	return a.host.StartHost(settings.OpenP2PPath, settings.Token, settings.NodeName)
}

func (a *App) StopHost() (TunnelStatus, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	a.stopDesktopHostMonitor()
	wasDesktopRunning := a.desktopAgent.State().Running
	if wasDesktopRunning {
		a.desktopAgent.Stop()
	}
	status, err := a.host.Stop()
	if wasDesktopRunning && a.ctx != nil {
		wailsruntime.EventsEmit(a.ctx, "desktop:host-disconnected", "本机受控服务已关闭")
	}
	return status, err
}

func (a *App) StartDesktopHost() (DesktopHostState, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if !desktopSupported() {
		return DesktopHostState{}, errors.New("内置桌面服务目前支持 Windows")
	}
	a.mu.Lock()
	settings := a.settings
	a.mu.Unlock()
	if strings.TrimSpace(settings.Token) == "" {
		return DesktopHostState{}, errors.New("请先设置 OpenP2P Token")
	}
	if settings.OpenP2PPath == "" || !fileExists(settings.OpenP2PPath) {
		return DesktopHostState{}, errors.New("请先安装 OpenP2P 客户端")
	}
	if a.manager.Status().Running || a.desktopController.State().Running {
		return DesktopHostState{}, errors.New("当前有活动的出站会话，请先断开")
	}
	if a.host.Status().Running {
		return DesktopHostState{}, errors.New("本机 OpenP2P 节点已经运行，请先停止后再开启桌面服务")
	}
	if a.desktopAgent.State().Running {
		return DesktopHostState{}, errors.New("本机桌面服务已在运行")
	}
	startCtx, cancel := context.WithCancel(a.ctx)
	startDone := make(chan struct{})
	a.mu.Lock()
	if a.hostStartCancel != nil {
		a.mu.Unlock()
		cancel()
		return DesktopHostState{}, errors.New("本机桌面节点正在启动")
	}
	a.hostStartCancel = cancel
	a.hostStartDone = startDone
	a.mu.Unlock()
	defer func() {
		cancel()
		a.mu.Lock()
		if a.hostStartDone == startDone {
			a.hostStartCancel = nil
			a.hostStartDone = nil
			close(startDone)
		}
		a.mu.Unlock()
	}()
	if _, err := a.host.StartHost(settings.OpenP2PPath, settings.Token, settings.DeviceCode); err != nil {
		return DesktopHostState{}, err
	}
	if err := a.host.WaitConnected(startCtx, 30*time.Second); err != nil {
		_, _ = a.host.Stop()
		return DesktopHostState{}, fmt.Errorf("启动 OpenP2P 桌面受控节点失败：%w", err)
	}
	if err := startCtx.Err(); err != nil {
		_, _ = a.host.Stop()
		return DesktopHostState{}, err
	}
	status, err := a.desktopAgent.Start(a.ctx)
	if err != nil {
		_, _ = a.host.Stop()
		return DesktopHostState{}, err
	}
	a.mu.Lock()
	if err := startCtx.Err(); err != nil || a.hostStartDone != startDone {
		a.mu.Unlock()
		a.desktopAgent.Stop()
		_, _ = a.host.Stop()
		if err == nil {
			err = errors.New("桌面服务启动已取消")
		}
		return DesktopHostState{}, err
	}
	a.hostStartCancel = nil
	a.hostStartDone = nil
	close(startDone)
	a.mu.Unlock()
	a.startDesktopHostMonitor()
	return status, nil
}

func (a *App) CancelDesktopHostStart() { a.cancelDesktopHostStart() }

func (a *App) cancelDesktopHostStart() {
	a.mu.Lock()
	cancel, done := a.hostStartCancel, a.hostStartDone
	if cancel != nil {
		cancel()
	}
	a.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (a *App) StopDesktopHost() (DesktopHostState, error) {
	a.cancelDesktopHostStart()
	a.opMu.Lock()
	defer a.opMu.Unlock()
	a.stopDesktopHostMonitor()
	wasDesktopRunning := a.desktopAgent.State().Running
	a.desktopAgent.Stop()
	_, err := a.host.Stop()
	if wasDesktopRunning && a.ctx != nil {
		wailsruntime.EventsEmit(a.ctx, "desktop:host-disconnected", "本机受控服务已关闭")
	}
	return a.desktopAgent.State(), err
}

func (a *App) RotateDesktopControlPassword() (DesktopHostState, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	state, err := a.desktopAgent.RotateControlPassword()
	if err != nil {
		return state, err
	}
	a.mu.Lock()
	previous := a.settings.ControlPassword
	previousDeviceCode := a.settings.DeviceCode
	updated := a.settings
	updated.ControlPassword = state.ControlPassword
	saveErr := saveSettings(updated)
	if saveErr == nil {
		a.settings = updated
	}
	a.mu.Unlock()
	if saveErr != nil {
		a.desktopAgent.RestoreCredentials(previousDeviceCode, previous)
		return a.State().DesktopHost, saveErr
	}
	return a.State().DesktopHost, nil
}

func (a *App) startDesktopHostMonitor() {
	a.stopDesktopHostMonitor()
	if a.ctx == nil {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	done := a.host.Done()
	watchDone := make(chan struct{})
	a.desktopHostWatchCancel = cancel
	a.desktopHostWatchDone = watchDone
	go func() {
		defer close(watchDone)
		select {
		case <-ctx.Done():
			return
		case <-done:
		}
		if ctx.Err() != nil || a.host.Done() != done || a.host.Status().Running {
			return
		}
		a.desktopAgent.Stop()
		if a.ctx != nil {
			wailsruntime.EventsEmit(a.ctx, "desktop:host-disconnected", "OpenP2P 主机节点已退出，本机桌面服务已关闭")
		}
	}()
}

func (a *App) stopDesktopHostMonitor() {
	if a.desktopHostWatchCancel != nil {
		a.desktopHostWatchCancel()
		a.desktopHostWatchCancel = nil
	}
	if a.desktopHostWatchDone != nil {
		<-a.desktopHostWatchDone
		a.desktopHostWatchDone = nil
	}
}

func (a *App) StartDesktopViewerByCredentials(deviceCode, password string) (DesktopViewerState, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if !desktopSupported() {
		return DesktopViewerState{}, errors.New("内置远程控制目前支持 Windows")
	}
	if a.ctx == nil {
		return DesktopViewerState{}, errors.New("应用尚未启动")
	}
	deviceCode = normalizeDesktopDeviceCode(deviceCode)
	password = normalizeDesktopControlPassword(password)
	if err := validateDesktopDeviceCode(deviceCode); err != nil {
		return DesktopViewerState{}, err
	}
	if len(password) < 12 {
		return DesktopViewerState{}, errors.New("控制密码至少需要 12 位")
	}
	if a.manager.Status().Running || a.host.Status().Running || a.desktopAgent.State().Running || a.desktopController.State().Running {
		return DesktopViewerState{}, errors.New("当前已有活动会话，请先结束后再开始远控")
	}
	a.mu.Lock()
	settings := a.settings
	a.mu.Unlock()
	if settings.Token == "" || settings.OpenP2PPath == "" {
		return DesktopViewerState{}, errors.New("请先配置 OpenP2P Token 和客户端")
	}
	localPort, err := nextDesktopLocalPort()
	if err != nil {
		return DesktopViewerState{}, err
	}
	peer := Peer{ID: deviceCode, Name: deviceCode, NodeName: deviceCode, Protocol: "tcp", Host: "127.0.0.1", Port: desktopAgentPort, LocalPort: localPort}
	return a.desktopController.Start(a.ctx, a.manager, settings.OpenP2PPath, settings.Token, settings.NodeName, peer, password)
}

func (a *App) DesktopViewerCommand(input DesktopInput) error { return a.desktopController.Send(input) }
func (a *App) StopDesktopViewer() DesktopViewerState {
	a.desktopController.CancelStart()
	a.opMu.Lock()
	defer a.opMu.Unlock()
	return a.desktopController.Stop()
}

func (a *App) CancelDesktopViewerStart() DesktopViewerState {
	return a.desktopController.CancelStart()
}

func (a *App) SavePeer(peer Peer) (AppState, error) {
	peer.Name = strings.TrimSpace(peer.Name)
	peer.NodeName = strings.TrimSpace(peer.NodeName)
	if peer.Name == "" {
		return a.State(), errors.New("请填写设备备注名称")
	}
	if err := validateConnectRequest(ConnectRequest{PeerNode: peer.NodeName, Protocol: peer.Protocol, TargetHost: peer.Host, TargetPort: peer.Port, LocalPort: peer.LocalPort}); err != nil {
		return a.State(), err
	}
	a.mu.Lock()
	if peer.ID == "" {
		peer.ID = strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	updated := false
	for i := range a.settings.Peers {
		if a.settings.Peers[i].ID == peer.ID {
			a.settings.Peers[i] = peer
			updated = true
			break
		}
	}
	if !updated {
		a.settings.Peers = append(a.settings.Peers, peer)
	}
	if err := saveSettings(a.settings); err != nil {
		a.mu.Unlock()
		return a.State(), err
	}
	a.mu.Unlock()
	return a.State(), nil
}

func (a *App) AddDevice(peer Peer) (AppState, error) { return a.SavePeer(peer) }

func (a *App) DeletePeer(id string) (AppState, error) {
	if status := a.manager.Status(); status.Running {
		for _, peer := range a.State().Settings.Peers {
			if peer.ID == id && peer.NodeName == status.PeerNode {
				return a.State(), errors.New("请先断开此设备的远程连接，再删除设备")
			}
		}
	}
	a.mu.Lock()
	peers := make([]Peer, 0, len(a.settings.Peers))
	for _, peer := range a.settings.Peers {
		if peer.ID != id {
			peers = append(peers, peer)
		}
	}
	a.settings.Peers = peers
	err := saveSettings(a.settings)
	a.mu.Unlock()
	if err != nil {
		return a.State(), err
	}
	return a.State(), nil
}

func (a *App) GetState() AppState { return a.State() }

func (a *App) PickOpenP2P() (string, error) {
	if a.ctx == nil {
		return "", errors.New("应用尚未启动")
	}
	return pickOpenP2P(a.ctx)
}

func (a *App) PickTransferFile() (string, error) {
	if a.ctx == nil {
		return "", errors.New("应用尚未启动")
	}
	return pickTransferFile(a.ctx)
}

func (a *App) PickTransferSavePath(remotePath string) (string, error) {
	if a.ctx == nil {
		return "", errors.New("应用尚未启动")
	}
	return pickTransferSavePath(a.ctx, remotePath)
}

func (a *App) TransferFile(request TransferRequest) (TransferResult, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if a.manager.Status().Running || a.host.Status().Running || a.desktopAgent.State().Running || a.desktopController.State().Running {
		return TransferResult{}, errors.New("请先断开当前远程连接或停止本机节点，再使用 SFTP")
	}
	a.mu.Lock()
	settings := a.settings
	settings.Peers = append([]Peer(nil), a.settings.Peers...)
	binary := settings.OpenP2PPath
	token := settings.Token
	node := settings.NodeName
	a.mu.Unlock()
	if binary == "" || !fileExists(binary) {
		return TransferResult{}, errors.New("请先安装 OpenP2P 客户端")
	}
	if token == "" {
		return TransferResult{}, errors.New("请先配置 OpenP2P Token")
	}
	var peer *Peer
	for i := range settings.Peers {
		if settings.Peers[i].ID == request.PeerID {
			peer = &settings.Peers[i]
			break
		}
	}
	if peer == nil {
		return TransferResult{}, errors.New("请选择一台已保存的远程设备")
	}
	if peer.Protocol != "tcp" || peer.Port != 22 {
		return TransferResult{}, errors.New("SFTP 需要该设备配置为 TCP/22 SSH 服务")
	}
	transferCtx, cancel := context.WithCancel(a.ctx)
	a.transferMu.Lock()
	a.transferCancel = cancel
	a.transferMu.Unlock()
	defer func() { cancel(); a.transferMu.Lock(); a.transferCancel = nil; a.transferMu.Unlock() }()
	return transferFile(transferCtx, a.manager, binary, token, node, *peer, request)
}

func (a *App) CancelTransfer() {
	a.transferMu.Lock()
	if a.transferCancel != nil {
		a.transferCancel()
	}
	a.transferMu.Unlock()
}

func defaultNodeName() string {
	name, err := os.Hostname()
	if err != nil {
		name = "computer"
	}
	return normalizeNodeName("baka-node-" + name)
}

func normalizeNodeName(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	value = strings.Trim(b.String(), "-")
	if len(value) > 31 {
		value = value[:31]
	}
	return value
}

func settingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir = filepath.Join(dir, "BakaRemote")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.dat"), nil
}

func loadSettings() (Settings, error) {
	path, err := settingsPath()
	if err != nil {
		return Settings{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Settings{}, err
	}
	plain, err := unprotect(data)
	if err != nil {
		return Settings{}, err
	}
	var settings Settings
	err = json.Unmarshal(plain, &settings)
	return settings, err
}

func saveSettings(settings Settings) error {
	path, err := settingsPath()
	if err != nil {
		return err
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	sealed, err := protect(data)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, sealed, 0600); err != nil {
		return err
	}
	return replaceFile(tmp, path)
}

func fileExists(path string) bool { info, err := os.Stat(path); return err == nil && !info.IsDir() }
