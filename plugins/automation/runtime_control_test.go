//go:build !mygo_noinspector

package automation

import (
	"bufio"
	"encoding/json"
	"net"
	"strings"
	"testing"
)

func TestRuntimeStartStopAndTokenAuth(t *testing.T) {
	if !Available() {
		t.Fatal("expected Available() == true")
	}
	defaultApp.markReady()

	bound, err := Start("tcp:127.0.0.1:0", "secret-token")
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer Stop()

	running, addr := Status()
	if !running || addr != bound || !strings.HasPrefix(bound, "tcp:127.0.0.1:") {
		t.Fatalf("unexpected status: running=%v addr=%q bound=%q", running, addr, bound)
	}

	rawAddr := strings.TrimPrefix(bound, "tcp:")
	conn, err := net.Dial("tcp", rawAddr)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	defer conn.Close()
	r := bufio.NewReader(conn)

	// 1. Missing token -> unauthorized
	if _, err := conn.Write([]byte(`{"id":1,"method":"windows"}` + "\n")); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	line, err := r.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	var resp response
	if err := json.Unmarshal(line, &resp); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if resp.Error == nil || resp.Error.Code != codeUnauthorized {
		t.Fatalf("expected unauthorized error, got %+v", resp)
	}

	// 2. Wrong token -> unauthorized
	if _, err := conn.Write([]byte(`{"id":2,"method":"windows","token":"wrong"}` + "\n")); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	line, err = r.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	resp = response{}
	if err := json.Unmarshal(line, &resp); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if resp.Error == nil || resp.Error.Code != codeUnauthorized {
		t.Fatalf("expected unauthorized error on wrong token, got %+v", resp)
	}

	// 3. Valid token -> passes auth in handleAuth with a stub driver
	okResp := handleAuth(&stubDriver{}, []byte(`{"id":3,"method":"windows","token":"secret-token"}`), "secret-token")
	if okResp.Error != nil {
		t.Fatalf("unexpected error with valid token: %+v", okResp.Error)
	}

	// 4. Stop closes listener & active connections
	if err := Stop(); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	running, addr = Status()
	if running || addr != "" {
		t.Fatalf("expected stopped status, got running=%v addr=%q", running, addr)
	}
	if _, err := net.Dial("tcp", rawAddr); err == nil {
		t.Fatal("expected dial to fail after Stop()")
	}
}

type stubDriver struct{ fakeDriver }

