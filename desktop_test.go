package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net"
	"strings"
	"testing"
	"time"
)

func testDesktopFrame() desktopWireResponse {
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			img.SetRGBA(x, y, color.RGBA{R: 0x31, G: uint8(x % 255), B: uint8(y % 255), A: 0xff})
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, img, &jpeg.Options{Quality: 60}); err != nil {
		panic(err)
	}
	return desktopWireResponse{OK: true, Frame: base64.StdEncoding.EncodeToString(encoded.Bytes()), Width: 640, Height: 360, OriginX: -1920, OriginY: 120}
}

func startTestDesktopAgent(t *testing.T) (*DesktopAgent, DesktopHostState, <-chan DesktopPending, <-chan DesktopInput) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	agent := newDesktopAgent("127.0.0.1:0")
	agent.captureFrame = func() (desktopWireResponse, error) { return testDesktopFrame(), nil }
	inputChannel := make(chan DesktopInput, 16)
	agent.applyInput = func(input DesktopInput) error { inputChannel <- input; return nil }
	pending := make(chan DesktopPending, 2)
	agent.onPending = func(request DesktopPending) { pending <- request }
	state, err := agent.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(agent.Stop)
	return agent, state, pending, inputChannel
}

func dialDesktop(t *testing.T, state DesktopHostState, code string) (net.Conn, *bufio.Reader, *json.Encoder) {
	t.Helper()
	connection, err := net.DialTimeout("tcp", state.Address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	reader := bufio.NewReader(connection)
	encoder := json.NewEncoder(connection)
	if err := encoder.Encode(desktopWireRequest{Type: "pair", AccessCode: code}); err != nil {
		t.Fatal(err)
	}
	return connection, reader, encoder
}

func waitDesktopPair(t *testing.T, pending <-chan DesktopPending) DesktopPending {
	t.Helper()
	select {
	case request := <-pending:
		return request
	case <-time.After(time.Second):
		t.Fatal("pair request event was not emitted")
		return DesktopPending{}
	}
}

func readDesktopResponseDeadline(t *testing.T, connection net.Conn, reader *bufio.Reader) desktopWireResponse {
	t.Helper()
	if err := connection.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	response, err := readDesktopResponse(reader)
	if err != nil {
		t.Fatal(err)
	}
	_ = connection.SetReadDeadline(time.Time{})
	return response
}

func TestDesktopPairApprovalStreamsFrameAndInput(t *testing.T) {
	agent, state, pending, inputChannel := startTestDesktopAgent(t)
	connection, reader, encoder := dialDesktop(t, state, state.AccessCode)
	request := waitDesktopPair(t, pending)
	if err := agent.Approve(request.ID, true); err != nil {
		t.Fatal(err)
	}
	grant := readDesktopResponseDeadline(t, connection, reader)
	if !grant.OK || grant.SessionToken == "" {
		t.Fatalf("pair approval response invalid: %+v", grant)
	}
	if err := encoder.Encode(desktopWireRequest{Type: "frame", SessionToken: grant.SessionToken}); err != nil {
		t.Fatal(err)
	}
	frame := readDesktopResponseDeadline(t, connection, reader)
	if err := validateDesktopFrame(frame); err != nil {
		t.Fatalf("received frame is invalid: %v", err)
	}
	if frame.Width != 640 || frame.Height != 360 {
		t.Fatalf("unexpected frame dimensions: %dx%d", frame.Width, frame.Height)
	}
	if frame.OriginX != -1920 || frame.OriginY != 120 {
		t.Fatalf("frame origin = (%d,%d), want (-1920,120)", frame.OriginX, frame.OriginY)
	}
	input := DesktopInput{Type: "click", X: 10, Y: 20, Width: 640, Height: 360, OriginX: frame.OriginX, OriginY: frame.OriginY, Button: "left"}
	if err := encoder.Encode(desktopWireRequest{Type: "input", SessionToken: grant.SessionToken, Input: &input}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-inputChannel:
		if got != input {
			t.Fatalf("input mismatch: got %+v want %+v", got, input)
		}
	case <-time.After(time.Second):
		t.Fatal("authorized desktop input was not forwarded")
	}
	if err := encoder.Encode(desktopWireRequest{Type: "close", SessionToken: grant.SessionToken}); err != nil {
		t.Fatal(err)
	}
	if err := connection.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ReadByte(); err == nil {
		t.Fatal("close should terminate the control channel without another response")
	}
}

func TestDesktopRejectsWrongPairingCode(t *testing.T) {
	_, state, _, _ := startTestDesktopAgent(t)
	wrongCode := "0" + state.AccessCode[1:]
	if state.AccessCode[0] == '0' {
		wrongCode = "1" + state.AccessCode[1:]
	}
	connection, reader, _ := dialDesktop(t, state, wrongCode)
	response := readDesktopResponseDeadline(t, connection, reader)
	if response.OK || !strings.Contains(response.Error, "配对码") {
		t.Fatalf("incorrect pairing code response = %+v", response)
	}
}

func TestDesktopRejectsSecondPairWhileOneIsPending(t *testing.T) {
	agent, state, pending, _ := startTestDesktopAgent(t)
	_, _, _ = dialDesktop(t, state, state.AccessCode)
	request := waitDesktopPair(t, pending)
	second, reader, _ := dialDesktop(t, state, state.AccessCode)
	response := readDesktopResponseDeadline(t, second, reader)
	if response.OK || !strings.Contains(response.Error, "已有") {
		t.Fatalf("second pairing response = %+v", response)
	}
	if err := agent.Approve(request.ID, false); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopRejectsPairAfterApprovalIsResolved(t *testing.T) {
	agent, state, pending, _ := startTestDesktopAgent(t)
	first, _, _ := dialDesktop(t, state, state.AccessCode)
	request := waitDesktopPair(t, pending)
	if err := agent.Approve(request.ID, true); err != nil {
		t.Fatal(err)
	}
	grant := readDesktopResponseDeadline(t, first, bufio.NewReader(first))
	if !grant.OK {
		t.Fatalf("first pairing request was not approved: %+v", grant)
	}
	if agent.State().AccessCode != "" {
		t.Fatal("approved pairing code was not consumed")
	}
	_ = first.Close()
	deadline := time.Now().Add(time.Second)
	for {
		agent.mu.Lock()
		activeSessions := len(agent.sessions)
		agent.mu.Unlock()
		if activeSessions == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("closed desktop session remained active")
		}
		time.Sleep(5 * time.Millisecond)
	}
	second, reader, _ := dialDesktop(t, state, state.AccessCode)
	response := readDesktopResponseDeadline(t, second, reader)
	if response.OK || !strings.Contains(response.Error, "配对码") {
		t.Fatalf("consumed pairing code was accepted: %+v", response)
	}
}

func TestDesktopDisconnectCancelsPendingRequest(t *testing.T) {
	agent, state, pending, _ := startTestDesktopAgent(t)
	connection, _, _ := dialDesktop(t, state, state.AccessCode)
	request := waitDesktopPair(t, pending)
	_ = connection.Close()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		found := false
		for _, item := range agent.State().Pending {
			if item.ID == request.ID {
				found = true
			}
		}
		if !found {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("disconnected pairing request remained pending")
}

func TestDesktopPairingApprovalCanOnlyBeResolvedOnce(t *testing.T) {
	agent, state, pending, _ := startTestDesktopAgent(t)
	_, _, _ = dialDesktop(t, state, state.AccessCode)
	request := waitDesktopPair(t, pending)
	if err := agent.Approve(request.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := agent.Approve(request.ID, true); err == nil {
		t.Fatal("resolved pairing request accepted a second decision")
	}
}

func TestDesktopDisconnectReleasesPressedKeys(t *testing.T) {
	agent, state, pending, inputChannel := startTestDesktopAgent(t)
	connection, reader, encoder := dialDesktop(t, state, state.AccessCode)
	request := waitDesktopPair(t, pending)
	if err := agent.Approve(request.ID, true); err != nil {
		t.Fatal(err)
	}
	grant := readDesktopResponseDeadline(t, connection, reader)
	if !grant.OK {
		t.Fatalf("pair approval failed: %+v", grant)
	}
	if err := encoder.Encode(desktopWireRequest{Type: "input", SessionToken: grant.SessionToken, Input: &DesktopInput{Type: "key-down", KeyCode: 65}}); err != nil {
		t.Fatal(err)
	}
	select {
	case input := <-inputChannel:
		if input.Type != "key-down" || input.KeyCode != 65 {
			t.Fatalf("unexpected key-down event: %+v", input)
		}
	case <-time.After(time.Second):
		t.Fatal("key-down was not forwarded")
	}
	_ = connection.Close()
	select {
	case input := <-inputChannel:
		if input.Type != "key-up" || input.KeyCode != 65 {
			t.Fatalf("unexpected disconnect release event: %+v", input)
		}
	case <-time.After(time.Second):
		t.Fatal("disconnect did not release the pressed key")
	}
}

func TestDesktopSessionTokenRequiredForFrames(t *testing.T) {
	agent, state, pending, _ := startTestDesktopAgent(t)
	connection, reader, encoder := dialDesktop(t, state, state.AccessCode)
	request := waitDesktopPair(t, pending)
	if err := agent.Approve(request.ID, true); err != nil {
		t.Fatal(err)
	}
	grant := readDesktopResponseDeadline(t, connection, reader)
	if !grant.OK {
		t.Fatalf("pair approval failed: %+v", grant)
	}
	if err := encoder.Encode(desktopWireRequest{Type: "frame"}); err != nil {
		t.Fatal(err)
	}
	_ = connection.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := reader.ReadByte(); err == nil {
		t.Fatal("unauthenticated frame request unexpectedly received data")
	}
}

func TestValidateDesktopFrameRejectsNonJPEG(t *testing.T) {
	bad := desktopWireResponse{OK: true, Frame: base64.StdEncoding.EncodeToString([]byte("not jpeg")), Width: 1, Height: 1}
	if err := validateDesktopFrame(bad); err == nil {
		t.Fatal("invalid JPEG frame was accepted")
	}
}

func TestDesktopInputValidation(t *testing.T) {
	valid := []DesktopInput{
		{Type: "move", X: 639, Y: 359, Width: 640, Height: 360, OriginX: -1920, OriginY: 120},
		{Type: "click", X: 2, Y: 3, Width: 640, Height: 360, OriginX: -1920, OriginY: 120, Button: "middle"},
		{Type: "key-down", KeyCode: 65},
		{Type: "key-up", KeyCode: 65},
		{Type: "scroll", Delta: -120},
	}
	for _, input := range valid {
		if err := validateDesktopInput(input); err != nil {
			t.Errorf("valid input %+v rejected: %v", input, err)
		}
	}
	invalid := []DesktopInput{
		{Type: "move", X: 640, Y: 0, Width: 640, Height: 360},
		{Type: "click", X: 2, Y: 3, Width: 640, Height: 360, OriginX: -1920, OriginY: 120, Button: "x"},
		{Type: "key-down", KeyCode: 256},
		{Type: "scroll", Delta: 1201},
	}
	for _, input := range invalid {
		if err := validateDesktopInput(input); err == nil {
			t.Errorf("invalid input %+v accepted", input)
		}
	}
}
