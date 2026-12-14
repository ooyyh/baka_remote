package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

type DesktopController struct {
	mu          sync.Mutex
	writeMu     sync.Mutex
	starting    bool
	startCancel context.CancelFunc
	startDone   chan struct{}
	stopping    bool
	stopDone    chan struct{}
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	connection  net.Conn
	encoder     *json.Encoder
	state       DesktopViewerState
	manager     *TunnelManager
}

func NewDesktopController() *DesktopController { return &DesktopController{} }
func (c *DesktopController) State() DesktopViewerState {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.state
	state.SessionToken = ""
	state.Frame = ""
	return state
}

func (c *DesktopController) Start(appCtx context.Context, manager *TunnelManager, binary, token, node string, peer Peer, accessCode string) (DesktopViewerState, error) {
	if !desktopSupported() {
		return c.State(), errors.New("内置远程桌面目前支持 Windows")
	}
	if len(accessCode) != 8 {
		return c.State(), errors.New("请输入 8 位临时配对码")
	}
	for _, ch := range accessCode {
		if ch < '0' || ch > '9' {
			return c.State(), errors.New("配对码必须为数字")
		}
	}
	startCtx, cancel := context.WithCancel(appCtx)
	c.mu.Lock()
	if c.state.Running || c.starting || c.stopping {
		c.mu.Unlock()
		cancel()
		return c.State(), errors.New("已有内置桌面会话")
	}
	if err := startCtx.Err(); err != nil {
		cancel()
		return c.State(), err
	}
	c.starting = true
	c.startCancel = cancel
	startDone := make(chan struct{})
	c.startDone = startDone
	c.mu.Unlock()
	owned := false
	connectionOwned := false
	var connection net.Conn
	var stopConnectionOnCancel func() bool
	defer func() {
		if stopConnectionOnCancel != nil {
			stopConnectionOnCancel()
		}
		if !owned {
			cancel()
			if connection != nil && !connectionOwned {
				_ = connection.Close()
			}
			_, _ = manager.Stop()
		}
		c.mu.Lock()
		if c.startDone == startDone {
			c.startDone = nil
			c.startCancel = nil
			c.starting = false
		}
		close(startDone)
		c.mu.Unlock()
	}()
	if err := startCtx.Err(); err != nil {
		return c.State(), err
	}
	tunnel, err := manager.Start(binary, token, ConnectRequest{PeerNode: peer.NodeName, Protocol: "tcp", TargetHost: "127.0.0.1", TargetPort: desktopAgentPort, LocalPort: peer.LocalPort, LocalNode: node})
	if err != nil {
		return c.State(), err
	}
	if err := manager.WaitConnected(startCtx, 30*time.Second); err != nil {
		return c.State(), err
	}
	if err := startCtx.Err(); err != nil {
		return c.State(), err
	}
	connection, err = (&net.Dialer{Timeout: 12 * time.Second}).DialContext(startCtx, "tcp", tunnel.LocalAddress)
	if err != nil {
		return c.State(), fmt.Errorf("连接桌面隧道失败：%w", err)
	}
	stopConnectionOnCancel = context.AfterFunc(startCtx, func() { _ = connection.Close() })
	encoder := json.NewEncoder(connection)
	reader := bufio.NewReader(connection)
	_ = connection.SetDeadline(time.Now().Add(70 * time.Second))
	if err := encoder.Encode(desktopWireRequest{Type: "pair", AccessCode: accessCode}); err != nil {
		return c.State(), err
	}
	response, err := readDesktopResponse(reader)
	if err != nil {
		return c.State(), fmt.Errorf("读取桌面批准响应失败：%w", err)
	}
	if !response.OK {
		return c.State(), errors.New(response.Error)
	}
	if response.SessionToken == "" || len(response.SessionToken) > 128 {
		return c.State(), errors.New("受控端返回了无效的会话授权")
	}
	if err := startCtx.Err(); err != nil {
		return c.State(), err
	}
	_ = connection.SetDeadline(time.Time{})
	c.mu.Lock()
	if startCtx.Err() != nil || !c.starting || c.stopping || c.startDone != startDone {
		c.mu.Unlock()
		return c.State(), errors.New("桌面连接请求已取消")
	}
	c.ctx = startCtx
	c.cancel = cancel
	c.done = make(chan struct{})
	c.connection = connection
	c.encoder = encoder
	c.manager = manager
	c.state = DesktopViewerState{Running: true, PeerID: peer.ID, PeerName: peer.Name, SessionToken: response.SessionToken, ConnectedAt: time.Now().Format(time.RFC3339)}
	done := c.done
	owned = true
	connectionOwned = true
	c.starting = false
	c.startCancel = nil
	c.mu.Unlock()
	if stopConnectionOnCancel != nil {
		stopConnectionOnCancel()
		stopConnectionOnCancel = nil
	}
	go c.readFrames(startCtx, connection, reader, done)
	return c.State(), nil
}

func (c *DesktopController) CancelStart() DesktopViewerState {
	c.mu.Lock()
	cancel, done := c.startCancel, c.startDone
	if cancel != nil {
		cancel()
	}
	c.mu.Unlock()
	if done != nil {
		<-done
	}
	if c.State().Running {
		return c.Stop()
	}
	return c.State()
}

func (c *DesktopController) readFrames(ctx context.Context, connection net.Conn, reader *bufio.Reader, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return
		}
		if err := c.writeRequest(connection, desktopWireRequest{Type: "frame"}); err != nil {
			c.finish(err)
			return
		}
		_ = connection.SetReadDeadline(time.Now().Add(4 * time.Second))
		response, err := readDesktopResponse(reader)
		if err != nil {
			c.finish(err)
			return
		}
		if !response.OK {
			c.finish(errors.New(response.Error))
			return
		}
		if err := validateDesktopFrame(response); err != nil {
			c.finish(err)
			return
		}
		c.mu.Lock()
		c.state.Frame = response.Frame
		c.state.Width = response.Width
		c.state.Height = response.Height
		appCtx := c.ctx
		peerName := c.state.PeerName
		c.mu.Unlock()
		if appCtx != nil {
			wailsruntime.EventsEmit(appCtx, "desktop:frame", map[string]any{"frame": response.Frame, "width": response.Width, "height": response.Height, "originX": response.OriginX, "originY": response.OriginY, "peerName": peerName})
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *DesktopController) writeRequest(connection net.Conn, request desktopWireRequest) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	encoder := c.encoder
	token := c.state.SessionToken
	c.mu.Unlock()
	if encoder == nil {
		return errors.New("桌面会话已关闭")
	}
	if request.Type != "close" && request.Type != "pair" {
		request.SessionToken = token
	}
	_ = connection.SetWriteDeadline(time.Now().Add(3 * time.Second))
	err := encoder.Encode(request)
	_ = connection.SetWriteDeadline(time.Time{})
	return err
}

func (c *DesktopController) sendClose(connection net.Conn, token string) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = connection.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_ = json.NewEncoder(connection).Encode(desktopWireRequest{Type: "close", SessionToken: token})
}

func (c *DesktopController) finish(err error) {
	c.mu.Lock()
	if !c.state.Running {
		c.mu.Unlock()
		return
	}
	c.state.Running = false
	token := c.state.SessionToken
	c.state.SessionToken = ""
	c.state.Frame = ""
	c.state.Width = 0
	c.state.Height = 0
	appCtx := c.ctx
	manager := c.manager
	cancel := c.cancel
	connection := c.connection
	c.ctx = nil
	c.connection = nil
	c.encoder = nil
	c.manager = nil
	c.cancel = nil
	c.mu.Unlock()
	if connection != nil && token != "" {
		c.sendClose(connection, token)
	}
	if cancel != nil {
		cancel()
	}
	if connection != nil {
		_ = connection.Close()
	}
	if manager != nil {
		_, _ = manager.Stop()
	}
	if appCtx != nil {
		wailsruntime.EventsEmit(appCtx, "desktop:disconnected", err.Error())
	}
}

func (c *DesktopController) Send(input DesktopInput) error {
	if err := validateDesktopInput(input); err != nil {
		return err
	}
	c.mu.Lock()
	connection, encoder, token := c.connection, c.encoder, c.state.SessionToken
	c.mu.Unlock()
	if connection == nil || encoder == nil || token == "" {
		return errors.New("没有活动的桌面控制会话")
	}
	return c.writeRequest(connection, desktopWireRequest{Type: "input", SessionToken: token, Input: &input})
}

func (c *DesktopController) Stop() DesktopViewerState {
	c.mu.Lock()
	if c.stopping {
		done := c.stopDone
		c.mu.Unlock()
		<-done
		return c.State()
	}
	c.stopping = true
	c.stopDone = make(chan struct{})
	stopDone := c.stopDone
	startCancel, startDone := c.startCancel, c.startDone
	if startCancel != nil {
		startCancel()
	}
	cancel, done, connection, manager := c.cancel, c.done, c.connection, c.manager
	token := c.state.SessionToken
	c.mu.Unlock()
	if startCancel != nil {
		if startDone != nil {
			<-startDone
		}
	}
	c.mu.Lock()
	cancel, done, connection, manager = c.cancel, c.done, c.connection, c.manager
	token = c.state.SessionToken
	c.mu.Unlock()
	if connection != nil {
		c.sendClose(connection, token)
	}
	c.mu.Lock()
	c.cancel = nil
	c.connection = nil
	c.encoder = nil
	c.manager = nil
	c.state.Running = false
	c.state.SessionToken = ""
	c.state.Frame = ""
	c.state.Width = 0
	c.state.Height = 0
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if connection != nil {
		_ = connection.Close()
	}
	if done != nil {
		<-done
	}
	if manager != nil {
		_, _ = manager.Stop()
	}
	c.mu.Lock()
	c.done = nil
	c.state.Frame = ""
	c.state.Width = 0
	c.state.Height = 0
	c.stopping = false
	c.stopDone = nil
	close(stopDone)
	c.mu.Unlock()
	return c.State()
}

func readDesktopResponse(reader *bufio.Reader) (desktopWireResponse, error) {
	line, err := readBoundedLine(reader, 5*1024*1024)
	if err != nil {
		return desktopWireResponse{}, err
	}
	var response desktopWireResponse
	if err := json.Unmarshal(line, &response); err != nil {
		return desktopWireResponse{}, err
	}
	return response, nil
}
func validateDesktopInput(input DesktopInput) error {
	switch input.Type {
	case "move", "click":
		if input.Width < 1 || input.Height < 1 || input.Width > 1600 || input.Height > 900 || input.X < 0 || input.X >= input.Width || input.Y < 0 || input.Y >= input.Height || input.OriginX < -32768 || input.OriginX > 32767 || input.OriginY < -32768 || input.OriginY > 32767 {
			return errors.New("屏幕坐标超出范围")
		}
		if input.Type == "click" && input.Button != "left" && input.Button != "right" && input.Button != "middle" {
			return errors.New("不支持的鼠标按键")
		}
	case "key-down", "key-up":
		if input.KeyCode < 1 || input.KeyCode > 255 {
			return errors.New("键盘按键编码超出范围")
		}
	case "scroll":
		if input.Delta < -1200 || input.Delta > 1200 {
			return errors.New("滚轮增量超出范围")
		}
	default:
		return errors.New("不支持的桌面控制事件")
	}
	return nil
}
