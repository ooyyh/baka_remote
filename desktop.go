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
	"sync"
	"time"

	"github.com/kbinani/screenshot"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/image/draw"
)

const desktopAgentPort = 32189
const desktopPairCodeTTL = 5 * time.Minute
const desktopSessionTTL = 5 * time.Minute
const desktopSessionIdleTimeout = 30 * time.Second
const desktopFrameInterval = 450 * time.Millisecond
const desktopMaxConnections = 8

type DesktopPending struct {
	ID        string `json:"id"`
	Remote    string `json:"remote"`
	CreatedAt string `json:"createdAt"`
}
type DesktopHostState struct {
	Running     bool             `json:"running"`
	AccessCode  string           `json:"accessCode"`
	CodeExpires string           `json:"codeExpires"`
	Address     string           `json:"address"`
	Pending     []DesktopPending `json:"pending"`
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
	Type         string        `json:"type"`
	AccessCode   string        `json:"accessCode,omitempty"`
	SessionToken string        `json:"sessionToken,omitempty"`
	Input        *DesktopInput `json:"input,omitempty"`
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
type pendingApproval struct {
	info     DesktopPending
	expires  time.Time
	answer   chan struct{}
	resolved bool
	approved bool
}

type DesktopAgent struct {
	mu            sync.Mutex
	inputMu       sync.Mutex
	stopping      bool
	stopDone      chan struct{}
	ctx           context.Context
	listener      net.Listener
	cancel        context.CancelFunc
	done          chan struct{}
	code          string
	codeExpires   time.Time
	failedPairs   int
	pending       map[string]*pendingApproval
	sessions      map[string]time.Time
	connections   map[net.Conn]struct{}
	handlers      sync.WaitGroup
	listenAddress string
	captureFrame  func() (desktopWireResponse, error)
	applyInput    func(DesktopInput) error
	onPending     func(DesktopPending)
	pressedKeys   map[string]map[uint16]struct{}
}

func NewDesktopAgent() *DesktopAgent {
	return newDesktopAgent(net.JoinHostPort("127.0.0.1", strconv.Itoa(desktopAgentPort)))
}

func newDesktopAgent(address string) *DesktopAgent {
	return &DesktopAgent{pending: make(map[string]*pendingApproval), sessions: make(map[string]time.Time), connections: make(map[net.Conn]struct{}), pressedKeys: make(map[string]map[uint16]struct{}), listenAddress: address, captureFrame: captureDesktopFrame, applyInput: applyDesktopInput}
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
	code, err := newPairingCode()
	if err != nil {
		_ = listener.Close()
		d.mu.Unlock()
		return DesktopHostState{}, err
	}
	serviceCtx, cancel := context.WithCancel(ctx)
	d.ctx, d.listener, d.cancel, d.code, d.codeExpires = serviceCtx, listener, cancel, code, time.Now().Add(desktopPairCodeTTL)
	d.failedPairs = 0
	d.done = make(chan struct{})
	d.pending = make(map[string]*pendingApproval)
	d.sessions = make(map[string]time.Time)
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
	d.code = ""
	d.codeExpires = time.Time{}
	d.pending = make(map[string]*pendingApproval)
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
	accessCode, expires := "", ""
	if d.listener != nil && time.Now().Before(d.codeExpires) {
		accessCode = d.code
		expires = d.codeExpires.Format(time.RFC3339)
	}
	state := DesktopHostState{Running: d.listener != nil, AccessCode: accessCode, CodeExpires: expires, Address: address, Pending: make([]DesktopPending, 0, len(d.pending))}
	for _, pending := range d.pending {
		state.Pending = append(state.Pending, pending.info)
	}
	return state
}

func (d *DesktopAgent) Approve(id string, approved bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	pending, ok := d.pending[id]
	if !ok {
		return errors.New("配对请求已过期")
	}
	if pending.resolved {
		return errors.New("配对请求已处理")
	}
	if !time.Now().Before(pending.expires) {
		delete(d.pending, id)
		return errors.New("配对请求已过期")
	}
	pending.resolved = true
	pending.approved = approved
	select {
	case pending.answer <- struct{}{}:
		return nil
	default:
		return errors.New("配对请求已处理")
	}
}

func (d *DesktopAgent) RenewPairingCode() (DesktopHostState, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.listener == nil || d.ctx == nil || d.ctx.Err() != nil {
		return d.stateLocked(), errors.New("本机桌面服务尚未运行")
	}
	if len(d.pending) > 0 || len(d.sessions) > 0 {
		return d.stateLocked(), errors.New("有桌面请求或活动会话时不能刷新配对码")
	}
	code, err := newPairingCode()
	if err != nil {
		return d.stateLocked(), err
	}
	d.code = code
	d.codeExpires = time.Now().Add(desktopPairCodeTTL)
	d.failedPairs = 0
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
	defer func() {
		_ = conn.Close()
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
	if hello.Type != "pair" {
		_ = encoder.Encode(desktopWireResponse{Error: "pairing is required"})
		return
	}
	approvalCtx, cancelApproval := context.WithCancel(ctx)
	stopApprovalWatch := make(chan struct{})
	approvalWatchDone := make(chan struct{})
	go d.watchApprovalConnection(approvalCtx, cancelApproval, conn, reader, stopApprovalWatch, approvalWatchDone)
	response, err := d.requestApproval(approvalCtx, conn.RemoteAddr().String(), hello.AccessCode)
	close(stopApprovalWatch)
	<-approvalWatchDone
	cancelApproval()
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		_ = encoder.Encode(desktopWireResponse{Error: err.Error()})
		return
	}
	if err := encoder.Encode(response); err != nil {
		return
	}
	sessionToken = response.SessionToken
	_ = conn.SetDeadline(time.Time{})
	lastFrame := time.Time{}
	lastMove := time.Time{}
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
			if !lastFrame.IsZero() && time.Since(lastFrame) < desktopFrameInterval {
				delay := time.Until(lastFrame.Add(desktopFrameInterval))
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
			lastFrame = time.Now()
			if ctx.Err() != nil {
				return
			}
			d.mu.Lock()
			capture := d.captureFrame
			d.mu.Unlock()
			frame, err := capture()
			if err != nil {
				_ = encoder.Encode(desktopWireResponse{Error: err.Error()})
				return
			}
			if err := validateDesktopFrame(frame); err != nil {
				_ = encoder.Encode(desktopWireResponse{Error: err.Error()})
				return
			}
			if encoder.Encode(frame) != nil {
				return
			}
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
			if encoder.Encode(desktopWireResponse{Error: "unsupported request"}) != nil {
				return
			}
		}
	}
}

func (d *DesktopAgent) watchApprovalConnection(ctx context.Context, cancel context.CancelFunc, conn net.Conn, reader *bufio.Reader, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	var probe [1]byte
	for {
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		default:
		}
		if reader.Buffered() > 0 {
			cancel()
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		if n, err := conn.Read(probe[:]); n > 0 {
			cancel()
			return
		} else if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				continue
			}
			cancel()
			return
		} else {
			cancel()
			return
		}
	}
}

func (d *DesktopAgent) requestApproval(ctx context.Context, remote, suppliedCode string) (desktopWireResponse, error) {
	d.mu.Lock()
	code, expires := d.code, d.codeExpires
	if ctx.Err() != nil || d.listener == nil || d.ctx == nil || d.ctx.Err() != nil {
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("本机桌面服务已关闭或连接请求已取消")
	}
	if d.failedPairs >= 8 {
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("配对尝试次数过多，请重新启动本机桌面服务")
	}
	if len(d.sessions)+len(d.pending) >= 1 {
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("本机已有等待批准或活动的桌面会话")
	}
	if code == "" || !time.Now().Before(expires) || subtle.ConstantTimeCompare([]byte(code), []byte(suppliedCode)) != 1 {
		d.failedPairs++
		exhausted := d.failedPairs >= 8
		if !time.Now().Before(expires) {
			d.code = ""
			d.codeExpires = time.Time{}
		}
		d.mu.Unlock()
		if exhausted {
			return desktopWireResponse{}, errors.New("配对尝试次数过多，请刷新配对码")
		}
		return desktopWireResponse{}, errors.New("配对码错误、已过期或服务已关闭")
	}
	d.mu.Unlock()
	var idBytes [16]byte
	var tokenBytes [32]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return desktopWireResponse{}, err
	}
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return desktopWireResponse{}, err
	}
	id, token := hex.EncodeToString(idBytes[:]), hex.EncodeToString(tokenBytes[:])
	createdAt := time.Now()
	requestCtx, cancelRequest := context.WithCancel(ctx)
	defer cancelRequest()
	pending := &pendingApproval{info: DesktopPending{ID: id, Remote: remote, CreatedAt: createdAt.Format(time.RFC3339)}, expires: createdAt.Add(60 * time.Second), answer: make(chan struct{}, 1)}
	d.mu.Lock()
	if requestCtx.Err() != nil || d.listener == nil || d.ctx == nil || d.ctx.Err() != nil || d.code != code || !time.Now().Before(d.codeExpires) {
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("配对码已失效或本机桌面服务已关闭")
	}
	if len(d.sessions)+len(d.pending) >= 1 {
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("本机已有等待批准或活动的桌面会话")
	}
	d.pending[id] = pending
	hostCtx := d.ctx
	d.mu.Unlock()
	d.mu.Lock()
	onPending := d.onPending
	d.mu.Unlock()
	if onPending != nil {
		onPending(pending.info)
	} else if hostCtx != nil {
		wailsruntime.EventsEmit(hostCtx, "desktop:pair-request", pending.info)
	}
	timer := time.NewTimer(time.Until(pending.expires))
	defer timer.Stop()
	select {
	case <-pending.answer:
	case <-requestCtx.Done():
		d.mu.Lock()
		if d.pending[id] == pending {
			delete(d.pending, id)
		}
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("桌面连接请求已取消")
	case <-timer.C:
	}
	d.mu.Lock()
	if d.pending[id] != pending || requestCtx.Err() != nil || d.listener == nil || d.ctx == nil || d.ctx.Err() != nil {
		delete(d.pending, id)
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("桌面服务已关闭或连接请求已取消")
	}
	delete(d.pending, id)
	if !pending.resolved || !time.Now().Before(pending.expires) {
		d.failedPairs++
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("配对请求已超时")
	}
	if !pending.approved {
		d.failedPairs++
		d.mu.Unlock()
		return desktopWireResponse{}, errors.New("本机用户拒绝了远程控制请求")
	}
	d.sessions[token] = time.Now().Add(desktopSessionTTL)
	d.code = ""
	d.codeExpires = time.Time{}
	d.mu.Unlock()
	return desktopWireResponse{OK: true, SessionToken: token}, nil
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

func newPairingCode() (string, error) {
	var data [4]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	value := uint32(data[0])<<24 | uint32(data[1])<<16 | uint32(data[2])<<8 | uint32(data[3])
	return fmt.Sprintf("%08d", value%100000000), nil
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
