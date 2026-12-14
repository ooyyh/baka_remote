package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kbinani/screenshot"
	"golang.org/x/image/draw"
)

const desktopAgentPort = 32189
const desktopSessionTTL = 5 * time.Minute
const desktopSessionIdleTimeout = 30 * time.Second
const desktopFrameInterval = 100 * time.Millisecond
const desktopMaxConnections = 8
const desktopAuthFailureLimit = 8
const desktopAuthLockout = 30 * time.Second

type DesktopHostState struct {
	Running         bool   `json:"running"`
	DeviceCode      string `json:"deviceCode"`
	ControlPassword string `json:"controlPassword"`
	Address         string `json:"address"`
}
type DesktopViewerState struct {
	Running      bool   `json:"running"`
	PeerID       string `json:"peerId"`
	PeerName     string `json:"peerName"`
	SessionToken string `json:"sessionToken"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	Frame        string `json:"frame"`
	ConnectedAt  string `json:"connectedAt,omitempty"`
}
type DesktopInput struct {
	Type    string `json:"type"`
	X       int    `json:"x,omitempty"`
	Y       int    `json:"y,omitempty"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`
	OriginX int    `json:"originX,omitempty"`
	OriginY int    `json:"originY,omitempty"`
	Button  string `json:"button,omitempty"`
	KeyCode uint16 `json:"keyCode,omitempty"`
	Delta   int    `json:"delta,omitempty"`
}

type desktopWireRequest struct {
	Type            string        `json:"type"`
	DeviceCode      string        `json:"deviceCode,omitempty"`
	ControlPassword string        `json:"controlPassword,omitempty"`
	SessionToken    string        `json:"sessionToken,omitempty"`
	Input           *DesktopInput `json:"input,omitempty"`
}
type desktopWireResponse struct {
	OK           bool   `json:"ok"`
	Error        string `json:"error,omitempty"`
	SessionToken string `json:"sessionToken,omitempty"`
	Frame        string `json:"frame,omitempty"`
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
	OriginX      int    `json:"originX,omitempty"`
	OriginY      int    `json:"originY,omitempty"`
}
type DesktopAgent struct {
	mu              sync.Mutex
	inputMu         sync.Mutex
	writeMu         sync.Mutex
	stopping        bool
	stopDone        chan struct{}
	ctx             context.Context
	listener        net.Listener
	cancel          context.CancelFunc
	done            chan struct{}
	deviceCode      string
	controlPassword string
	sessions        map[string]time.Time
	authFailures    map[string]desktopAuthFailure
	connections     map[net.Conn]struct{}
	handlers        sync.WaitGroup
	listenAddress   string
	captureFrame    func() (desktopWireResponse, error)
	applyInput      func(DesktopInput) error
	pressedKeys     map[string]map[uint16]struct{}
}

type desktopAuthFailure struct {
	count       int
	blockedTill time.Time
}

func NewDesktopAgent() *DesktopAgent {
	return newDesktopAgent(net.JoinHostPort("127.0.0.1", strconv.Itoa(desktopAgentPort)))
}

func newDesktopAgent(address string) *DesktopAgent {
	return &DesktopAgent{sessions: make(map[string]time.Time), authFailures: make(map[string]desktopAuthFailure), connections: make(map[net.Conn]struct{}), pressedKeys: make(map[string]map[uint16]struct{}), listenAddress: address, captureFrame: captureDesktopFrame, applyInput: applyDesktopInput}
}

func newDesktopDeviceCode() (string, error) {
	var data [8]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return "baka-" + hex.EncodeToString(data[:]), nil
}

func newDesktopControlPassword() (string, error) {
	var data [24]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data[:]), nil
}

func normalizeDesktopDeviceCode(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}
func normalizeDesktopControlPassword(value string) string { return strings.TrimSpace(value) }

func validateDesktopDeviceCode(value string) error {
	if len(value) < 8 || len(value) > 31 {
		return errors.New("设备码需要 8–31 位")
	}
	for _, ch := range value {
		if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
			return errors.New("设备码只允许小写字母、数字和连字符")
		}
	}
	return nil
}

func nextDesktopLocalPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("分配本地远控端口失败：%w", err)
	}
	defer listener.Close()
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok || address.Port < 1024 {
		return 0, errors.New("无法分配可用本地远控端口")
	}
	return address.Port, nil
}

func (d *DesktopAgent) ConfigureCredentials(deviceCode, password string) error {
	deviceCode = normalizeDesktopDeviceCode(deviceCode)
	password = normalizeDesktopControlPassword(password)
	if err := validateDesktopDeviceCode(deviceCode); err != nil {
		return err
	}
	if len(password) < 12 {
		return errors.New("控制密码至少需要 12 位")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.listener != nil {
		return errors.New("桌面服务运行中不能修改设备凭证")
	}
	d.deviceCode = deviceCode
	d.controlPassword = password
	return nil
}

func (d *DesktopAgent) RestoreCredentials(deviceCode, password string) {
	d.mu.Lock()
	d.deviceCode = normalizeDesktopDeviceCode(deviceCode)
	d.controlPassword = normalizeDesktopControlPassword(password)
	d.mu.Unlock()
}

func (d *DesktopAgent) Start(ctx context.Context) (DesktopHostState, error) {
	for {
		d.mu.Lock()
		if d.listener != nil {
			state := d.stateLocked()
			d.mu.Unlock()
			return state, errors.New("本机桌面服务已经运行")
		}
		if !d.stopping {
			break
		}
		stopDone := d.stopDone
		d.mu.Unlock()
		select {
		case <-ctx.Done():
			return DesktopHostState{}, ctx.Err()
		case <-stopDone:
		}
	}
	if err := ctx.Err(); err != nil {
		d.mu.Unlock()
		return DesktopHostState{}, err
	}
	listener, err := net.Listen("tcp", d.listenAddress)
	if err != nil {
		d.mu.Unlock()
		return DesktopHostState{}, fmt.Errorf("启动本机桌面服务失败：%w", err)
	}
	if d.deviceCode == "" || d.controlPassword == "" {
		_ = listener.Close()
		d.mu.Unlock()
		return DesktopHostState{}, errors.New("桌面服务凭证尚未初始化")
	}
	serviceCtx, cancel := context.WithCancel(ctx)
	d.ctx, d.listener, d.cancel = serviceCtx, listener, cancel
	d.done = make(chan struct{})
	d.sessions = make(map[string]time.Time)
	d.authFailures = make(map[string]desktopAuthFailure)
	d.pressedKeys = make(map[string]map[uint16]struct{})
	d.connections = make(map[net.Conn]struct{})
	done := d.done
	d.mu.Unlock()
	go d.serve(serviceCtx, listener, done)
	go func() {
		select {
		case <-serviceCtx.Done():
			d.stopForContext(serviceCtx)
		case <-done:
		}
	}()
	return d.State(), nil
}

func (d *DesktopAgent) Stop() {
	d.stop(nil)
}

func (d *DesktopAgent) stopForContext(expected context.Context) {
	d.stop(expected)
}

func (d *DesktopAgent) stop(expected context.Context) {
	d.mu.Lock()
	if expected != nil && d.ctx != expected {
		d.mu.Unlock()
		return
	}
	if d.stopping {
		stopDone := d.stopDone
		d.mu.Unlock()
		<-stopDone
		return
	}
	listener, cancel, done := d.listener, d.cancel, d.done
	if listener == nil {
		d.mu.Unlock()
		return
	}
	d.stopping = true
	d.stopDone = make(chan struct{})
	stopDone := d.stopDone
	d.listener, d.cancel, d.done, d.ctx = nil, nil, nil, nil
	d.sessions = make(map[string]time.Time)
	for connection := range d.connections {
		_ = connection.Close()
	}
	d.connections = make(map[net.Conn]struct{})
	d.mu.Unlock()
	d.releaseAllPressedKeys()
	if cancel != nil {
		cancel()
	}
	if listener != nil {
		_ = listener.Close()
	}
	if done != nil {
		<-done
	}
	d.handlers.Wait()
	d.mu.Lock()
	d.stopping = false
	d.stopDone = nil
	close(stopDone)
	d.mu.Unlock()
}

func (d *DesktopAgent) State() DesktopHostState {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stateLocked()
}
func (d *DesktopAgent) stateLocked() DesktopHostState {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(desktopAgentPort))
	if d.listener != nil {
		address = d.listener.Addr().String()
	}
	return DesktopHostState{Running: d.listener != nil, DeviceCode: d.deviceCode, ControlPassword: d.controlPassword, Address: address}
}

func (d *DesktopAgent) RotateControlPassword() (DesktopHostState, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.listener == nil || d.ctx == nil || d.ctx.Err() != nil {
		return d.stateLocked(), errors.New("本机桌面服务尚未运行")
	}
	if len(d.sessions) > 0 {
		return d.stateLocked(), errors.New("有活动会话时不能刷新控制密码")
	}
	password, err := newDesktopControlPassword()
	if err != nil {
		return d.stateLocked(), err
	}
	d.controlPassword = password
	return d.stateLocked(), nil
}

func (d *DesktopAgent) serve(ctx context.Context, listener net.Listener, done chan struct{}) {
	defer close(done)
	go func() { <-ctx.Done(); _ = listener.Close() }()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		d.mu.Lock()
		if ctx.Err() != nil || d.listener != listener {
			d.mu.Unlock()
			_ = conn.Close()
			return
		}
		if len(d.connections) >= desktopMaxConnections {
			d.mu.Unlock()
			_ = conn.Close()
			continue
		}
		d.connections[conn] = struct{}{}
		d.handlers.Add(1)
		d.mu.Unlock()
		go d.handleConn(ctx, conn)
	}
}

func (d *DesktopAgent) handleConn(ctx context.Context, conn net.Conn) {
	defer d.handlers.Done()
	sessionToken := ""
	connectionCtx, cancelConnection := context.WithCancel(ctx)
	var frameHandlers sync.WaitGroup
	defer func() {
		cancelConnection()
		_ = conn.Close()
		frameHandlers.Wait()
		if sessionToken != "" {
			d.revoke(sessionToken)
			d.releasePressedKeys(sessionToken)
		}
		d.mu.Lock()
		delete(d.connections, conn)
		d.mu.Unlock()
	}()
	_ = conn.SetDeadline(time.Now().Add(70 * time.Second))
	reader := bufio.NewReader(conn)
	encoder := json.NewEncoder(conn)
	var hello desktopWireRequest
	if err := readDesktopRequest(reader, &hello, 16*1024); err != nil {
		_ = encoder.Encode(desktopWireResponse{Error: "invalid request"})
		return
	}
	if hello.Type != "auth" {
		_ = d.writeDesktopResponse(conn, encoder, desktopWireResponse{Error: "desktop authentication is required"})
		return
	}
	response, err := d.authenticate(connectionCtx, conn.RemoteAddr().String(), hello.DeviceCode, hello.ControlPassword)
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		_ = d.writeDesktopResponse(conn, encoder, desktopWireResponse{Error: err.Error()})
		return
	}
	sessionToken = response.SessionToken
	if err := d.writeDesktopResponse(conn, encoder, response); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	lastMove := time.Time{}
	frameSlots := make(chan struct{}, 1)
	var frameMu sync.Mutex
	lastFrame := time.Time{}
	for {
		_ = conn.SetReadDeadline(time.Now().Add(desktopSessionIdleTimeout))
		var request desktopWireRequest
		if err := readDesktopRequest(reader, &request, 16*1024); err != nil {
			return
		}
		if ctx.Err() != nil {
			return
		}
		if subtle.ConstantTimeCompare([]byte(response.SessionToken), []byte(request.SessionToken)) != 1 || !d.authorized(request.SessionToken, request.Type == "frame" || request.Type == "input") {
			return
		}
		switch request.Type {
		case "frame":
			select {
			case frameSlots <- struct{}{}:
			default:
				if err := d.writeDesktopResponse(conn, encoder, desktopWireResponse{Error: "desktop frame is busy"}); err != nil {
					return
				}
				continue
			}
			frameHandlers.Add(1)
			go func() {
				defer frameHandlers.Done()
				defer func() { <-frameSlots }()
				frameMu.Lock()
				delay := time.Duration(0)
				if !lastFrame.IsZero() {
					delay = time.Until(lastFrame.Add(desktopFrameInterval))
					if delay < 0 {
						delay = 0
					}
				}
				frameMu.Unlock()
				if delay > 0 {
					timer := time.NewTimer(delay)
					defer timer.Stop()
					select {
					case <-connectionCtx.Done():
						return
					case <-timer.C:
					}
				}
				frameMu.Lock()
				lastFrame = time.Now()
				frameMu.Unlock()
				if connectionCtx.Err() != nil {
					return
				}
				d.mu.Lock()
				capture := d.captureFrame
				d.mu.Unlock()
				frame, captureErr := capture()
				if captureErr != nil {
					_ = d.writeDesktopResponse(conn, encoder, desktopWireResponse{Error: captureErr.Error()})
					return
				}
				if frameErr := validateDesktopFrame(frame); frameErr != nil {
					_ = d.writeDesktopResponse(conn, encoder, desktopWireResponse{Error: frameErr.Error()})
					return
				}
				_ = d.writeDesktopResponse(conn, encoder, frame)
			}()
		case "input":
			if request.Input == nil || validateDesktopInput(*request.Input) != nil {
				return
			}
			if request.Input.Type == "move" && !lastMove.IsZero() && time.Since(lastMove) < 40*time.Millisecond {
				continue
			}
			if request.Input.Type == "move" {
				lastMove = time.Now()
			}
			if err := d.applySessionInput(response.SessionToken, *request.Input); err != nil {
				return
			}
		case "close":
			d.revoke(response.SessionToken)
			return
		default:
			if d.writeDesktopResponse(conn, encoder, desktopWireResponse{Error: "unsupported request"}) != nil {
				return
			}
		}
	}
}

func (d *DesktopAgent) writeDesktopResponse(conn net.Conn, encoder *json.Encoder, response desktopWireResponse) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	err := encoder.Encode(response)
	_ = conn.SetWriteDeadline(time.Time{})
	return err
}

func (d *DesktopAgent) authenticate(ctx context.Context, remote, suppliedDeviceCode, suppliedPassword string) (desktopWireResponse, error) {
	remote = desktopAuthKey(remote)
	now := time.Now()
	d.mu.Lock()
	deviceCode, controlPassword := d.deviceCode, d.controlPassword
	if ctx.Err() != nil || d.listener == nil || d.ctx == nil || d.ctx.Err() != nil {
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("本机桌面服务已关闭或连接请求已取消")
	}
	if failure, ok := d.authFailures[remote]; ok && now.Before(failure.blockedTill) {
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("认证尝试过多，请稍后重试")
	}
	if len(d.sessions) >= 1 {
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("本机已有活动的桌面会话")
	}
	if deviceCode == "" || controlPassword == "" || subtle.ConstantTimeCompare([]byte(deviceCode), []byte(normalizeDesktopDeviceCode(suppliedDeviceCode))) != 1 || subtle.ConstantTimeCompare([]byte(controlPassword), []byte(normalizeDesktopControlPassword(suppliedPassword))) != 1 {
		failure := d.authFailures[remote]
		failure.count++
		if failure.count >= desktopAuthFailureLimit {
			failure.count = 0
			failure.blockedTill = now.Add(desktopAuthLockout)
		}
		d.authFailures[remote] = failure
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("设备码或控制密码错误")
	}
	delete(d.authFailures, remote)
	d.mu.Unlock()
	var tokenBytes [32]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return desktopWireResponse{}, err
	}
	token := hex.EncodeToString(tokenBytes[:])
	d.mu.Lock()
	if ctx.Err() != nil || d.listener == nil || d.ctx == nil || d.ctx.Err() != nil || len(d.sessions) >= 1 {
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("桌面服务已关闭或已有活动会话")
	}
	d.sessions[token] = time.Now().Add(desktopSessionTTL)
	d.mu.Unlock()
	return desktopWireResponse{OK: true, SessionToken: token}, nil
}

func desktopAuthKey(remote string) string {
	if host, _, err := net.SplitHostPort(remote); err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(remote)
}

func (d *DesktopAgent) authorized(token string, renew bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	expires, ok := d.sessions[token]
	if !ok || time.Now().After(expires) {
		delete(d.sessions, token)
		return false
	}
	if renew {
		d.sessions[token] = time.Now().Add(desktopSessionTTL)
	}
	return true
}
func (d *DesktopAgent) revoke(token string) {
	d.mu.Lock()
	delete(d.sessions, token)
	d.mu.Unlock()
}

func (d *DesktopAgent) applySessionInput(token string, input DesktopInput) error {
	d.inputMu.Lock()
	defer d.inputMu.Unlock()
	d.mu.Lock()
	expires, ok := d.sessions[token]
	if !ok || !time.Now().Before(expires) {
		delete(d.sessions, token)
		d.mu.Unlock()
		return errors.New("桌面会话授权已过期")
	}
	apply := d.applyInput
	if apply == nil {
		d.mu.Unlock()
		return errors.New("desktop input handler is unavailable")
	}
	if input.Type == "key-down" {
		if d.pressedKeys[token] == nil {
			d.pressedKeys[token] = make(map[uint16]struct{})
		}
		d.pressedKeys[token][input.KeyCode] = struct{}{}
	}
	d.mu.Unlock()
	if err := apply(input); err != nil {
		return err
	}
	if input.Type == "key-up" {
		d.mu.Lock()
		delete(d.pressedKeys[token], input.KeyCode)
		d.mu.Unlock()
	}
	return nil
}

func (d *DesktopAgent) releasePressedKeys(token string) {
	d.inputMu.Lock()
	defer d.inputMu.Unlock()
	d.mu.Lock()
	keys := d.pressedKeys[token]
	delete(d.pressedKeys, token)
	apply := d.applyInput
	d.mu.Unlock()
	if apply != nil {
		for key := range keys {
			_ = apply(DesktopInput{Type: "key-up", KeyCode: key})
		}
	}
}

func (d *DesktopAgent) releaseAllPressedKeys() {
	d.inputMu.Lock()
	defer d.inputMu.Unlock()
	d.mu.Lock()
	keysBySession := d.pressedKeys
	d.pressedKeys = make(map[string]map[uint16]struct{})
	apply := d.applyInput
	d.mu.Unlock()
	if apply == nil {
		return
	}
	for _, keys := range keysBySession {
		for key := range keys {
			_ = apply(DesktopInput{Type: "key-up", KeyCode: key})
		}
	}
}

func captureDesktopFrame() (desktopWireResponse, error) {
	if screenshot.NumActiveDisplays() == 0 {
		return desktopWireResponse{}, errors.New("当前没有可捕获的显示器")
	}
	bounds := screenshot.GetDisplayBounds(0)
	frameWidth, frameHeight := bounds.Dx(), bounds.Dy()
	if frameWidth < 1 || frameHeight < 1 || frameWidth > 7680 || frameHeight > 4320 || int64(frameWidth)*int64(frameHeight) > 12_000_000 {
		return desktopWireResponse{}, errors.New("当前显示器分辨率超过支持上限")
	}
	frame, err := screenshot.CaptureRect(bounds)
	if err != nil {
		return desktopWireResponse{}, fmt.Errorf("屏幕捕获失败：%w", err)
	}
	scale := min(float64(1600)/float64(frameWidth), float64(900)/float64(frameHeight), 1)
	if scale < 1 {
		width, height := int(float64(frameWidth)*scale), int(float64(frameHeight)*scale)
		resized := image.NewRGBA(image.Rect(0, 0, width, height))
		draw.CatmullRom.Scale(resized, resized.Bounds(), frame, frame.Bounds(), draw.Over, nil)
		frame = resized
	}
	var compressed bytes.Buffer
	encoder := &jpegEncoderLimit{writer: &compressed, limit: 3 * 1024 * 1024}
	if err := jpeg.Encode(encoder, frame, &jpeg.Options{Quality: 60}); err != nil {
		return desktopWireResponse{}, errors.New("屏幕帧超出大小上限")
	}
	encoded := base64.StdEncoding.EncodeToString(compressed.Bytes())
	if len(encoded) > 4*1024*1024 {
		return desktopWireResponse{}, errors.New("屏幕帧超出大小上限")
	}
	return desktopWireResponse{OK: true, Frame: encoded, Width: frame.Bounds().Dx(), Height: frame.Bounds().Dy(), OriginX: bounds.Min.X, OriginY: bounds.Min.Y}, nil
}

type jpegEncoderLimit struct {
	writer  io.Writer
	limit   int
	written int
}

func (w *jpegEncoderLimit) Write(data []byte) (int, error) {
	if len(data) > w.limit-w.written {
		return 0, errors.New("encoded JPEG exceeds frame limit")
	}
	n, err := w.writer.Write(data)
	w.written += n
	return n, err
}

func readDesktopRequest(reader *bufio.Reader, request *desktopWireRequest, limit int) error {
	line, err := readBoundedLine(reader, limit)
	if err != nil {
		return err
	}
	return json.Unmarshal(line, request)
}

func readBoundedLine(reader *bufio.Reader, limit int) ([]byte, error) {
	line := make([]byte, 0, 1024)
	for {
		part, err := reader.ReadSlice('\n')
		if len(line)+len(part) > limit {
			return nil, errors.New("desktop message too large")
		}
		line = append(line, part...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return nil, err
		}
		return line, nil
	}
}

func validateDesktopFrame(frame desktopWireResponse) error {
	if !frame.OK || frame.Width < 1 || frame.Height < 1 || frame.Width > 1600 || frame.Height > 900 || frame.Width*frame.Height > 1600*900 || len(frame.Frame) == 0 || len(frame.Frame) > 4*1024*1024 {
		return errors.New("invalid or oversized desktop frame")
	}
	data, err := base64.StdEncoding.DecodeString(frame.Frame)
	if err != nil {
		return errors.New("desktop frame is not valid base64")
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width != frame.Width || config.Height != frame.Height {
		return errors.New("desktop frame is not a matching JPEG image")
	}
	return nil
}
