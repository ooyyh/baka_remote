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

const testDesktopDeviceCode = "baka-test-device"
const testDesktopPassword = "test-control-password-123"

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

func startTestDesktopAgent(t *testing.T) (*DesktopAgent, DesktopHostState, <-chan DesktopInput) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	agent := newDesktopAgent("127.0.0.1:0")
	if err := agent.ConfigureCredentials(testDesktopDeviceCode, testDesktopPassword); err != nil {
		t.Fatal(err)
	}
	agent.captureFrame = func() (desktopWireResponse, error) { return testDesktopFrame(), nil }
	inputChannel := make(chan DesktopInput, 16)
	agent.applyInput = func(input DesktopInput) error { inputChannel <- input; return nil }
	state, err := agent.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(agent.Stop)
	return agent, state, inputChannel
}

func dialDesktop(t *testing.T, state DesktopHostState, deviceCode, password string) (net.Conn, *bufio.Reader, *json.Encoder) {
	t.Helper()
	connection, err := net.DialTimeout("tcp", state.Address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	reader := bufio.NewReader(connection)
	encoder := json.NewEncoder(connection)
	if err := encoder.Encode(desktopWireRequest{Type: "auth", DeviceCode: deviceCode, ControlPassword: password}); err != nil {
		t.Fatal(err)
	}
	return connection, reader, encoder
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

func TestDesktopCredentialsStreamFrameAndInput(t *testing.T) {
	_, state, inputChannel := startTestDesktopAgent(t)
	connection, reader, encoder := dialDesktop(t, state, testDesktopDeviceCode, testDesktopPassword)
	grant := readDesktopResponseDeadline(t, connection, reader)
	if !grant.OK || grant.SessionToken == "" {
		t.Fatalf("credential auth response invalid: %+v", grant)
	}
	if err := encoder.Encode(desktopWireRequest{Type: "frame", SessionToken: grant.SessionToken}); err != nil {
		t.Fatal(err)
	}
	frame := readDesktopResponseDeadline(t, connection, reader)
	if err := validateDesktopFrame(frame); err != nil {
		t.Fatalf("received frame is invalid: %v", err)
	}
	if frame.Width != 640 || frame.Height != 360 || frame.OriginX != -1920 || frame.OriginY != 120 {
		t.Fatalf("unexpected frame: %+v", frame)
	}
	input := DesktopInput{Type: "click", X: 10, Y: 20, Width: 640, Height: 360, OriginX: -1920, OriginY: 120, Button: "left"}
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
}

func TestDesktopRejectsWrongCredentials(t *testing.T) {
	_, state, _ := startTestDesktopAgent(t)
	connection, reader, _ := dialDesktop(t, state, testDesktopDeviceCode, "wrong-password")
	response := readDesktopResponseDeadline(t, connection, reader)
	if response.OK || !strings.Contains(response.Error, "设备码或控制密码") {
		t.Fatalf("wrong credentials response = %+v", response)
	}
}

func TestDesktopRejectsSecondActiveSession(t *testing.T) {
	_, state, _ := startTestDesktopAgent(t)
	first, reader, _ := dialDesktop(t, state, testDesktopDeviceCode, testDesktopPassword)
	grant := readDesktopResponseDeadline(t, first, reader)
	if !grant.OK {
		t.Fatalf("first auth failed: %+v", grant)
	}
	second, secondReader, _ := dialDesktop(t, state, testDesktopDeviceCode, testDesktopPassword)
	response := readDesktopResponseDeadline(t, second, secondReader)
	if response.OK || !strings.Contains(response.Error, "活动") {
		t.Fatalf("second session response = %+v", response)
	}
}

func TestDesktopDisconnectReleasesPressedKeys(t *testing.T) {
	_, state, inputChannel := startTestDesktopAgent(t)
	connection, reader, encoder := dialDesktop(t, state, testDesktopDeviceCode, testDesktopPassword)
	grant := readDesktopResponseDeadline(t, connection, reader)
	if !grant.OK {
		t.Fatalf("credential auth failed: %+v", grant)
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
	_, state, _ := startTestDesktopAgent(t)
	connection, reader, encoder := dialDesktop(t, state, testDesktopDeviceCode, testDesktopPassword)
	grant := readDesktopResponseDeadline(t, connection, reader)
	if !grant.OK {
		t.Fatalf("credential auth failed: %+v", grant)
	}
	if err := encoder.Encode(desktopWireRequest{Type: "frame"}); err != nil {
		t.Fatal(err)
	}
	_ = connection.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := reader.ReadByte(); err == nil {
		t.Fatal("unauthenticated frame request unexpectedly received data")
	}
}

func TestDesktopInputValidation(t *testing.T) {
	valid := []DesktopInput{{Type: "move", X: 639, Y: 359, Width: 640, Height: 360, OriginX: -1920, OriginY: 120}, {Type: "click", X: 2, Y: 3, Width: 640, Height: 360, OriginX: -1920, OriginY: 120, Button: "middle"}, {Type: "key-down", KeyCode: 65}, {Type: "key-up", KeyCode: 65}, {Type: "scroll", Delta: -120}}
	for _, input := range valid {
		if err := validateDesktopInput(input); err != nil {
			t.Errorf("valid input %+v rejected: %v", input, err)
		}
	}
	invalid := []DesktopInput{{Type: "move", X: 640, Y: 0, Width: 640, Height: 360}, {Type: "click", X: 2, Y: 3, Width: 640, Height: 360, OriginX: -1920, OriginY: 120, Button: "x"}, {Type: "key-down", KeyCode: 256}, {Type: "scroll", Delta: 1201}}
	for _, input := range invalid {
		if err := validateDesktopInput(input); err == nil {
			t.Errorf("invalid input %+v accepted", input)
		}
	}
}
