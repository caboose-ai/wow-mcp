package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func fixture(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "internal", "wow", "testdata", "root"))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// isolate keeps the tests away from the real home folder and environment.
func isolate(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, k := range []string{"WOW_ROOT", "WOW_DEFAULT_FLAVOR", "WOW_MCP_READ_ONLY", "WOW_MCP_ALLOW_RUNNING"} {
		t.Setenv(k, "")
	}
}

func run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = cli(context.Background(), args, &out, &errOut, nil)
	return code, out.String(), errOut.String()
}

func TestEnvBool(t *testing.T) {
	for v, want := range map[string]bool{"1": true, "true": true, " YES ": true, "On": true, "0": false, "": false, "no": false, "2": false} {
		t.Setenv("WOW_TEST_FLAG", v)
		if got := envBool("WOW_TEST_FLAG"); got != want {
			t.Errorf("envBool(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestVersion(t *testing.T) {
	isolate(t)
	code, out, _ := run(t, "version")
	if code != 0 || strings.TrimSpace(out) != "wow-mcp "+version {
		t.Errorf("version = %d %q", code, out)
	}
}

func TestUsageAndBadArguments(t *testing.T) {
	isolate(t)
	code, _, errOut := run(t, "frobnicate")
	if code != 2 || !strings.Contains(errOut, "usage: wow-mcp") {
		t.Errorf("unknown command = %d %q", code, errOut)
	}
	code, _, errOut = run(t, "-no-such-flag")
	if code != 2 || !strings.Contains(errOut, "no-such-flag") {
		t.Errorf("bad flag = %d %q", code, errOut)
	}
	code, _, errOut = run(t, "-h")
	if code != 0 || !strings.Contains(errOut, "-read-only") {
		t.Errorf("-h = %d %q", code, errOut)
	}
}

func TestInspect(t *testing.T) {
	isolate(t)
	code, out, errOut := run(t, "-root", fixture(t), "-flavor", "retail", "inspect")
	if code != 0 {
		t.Fatalf("code = %d, stderr %q", code, errOut)
	}
	var report struct {
		Default string `json:"default_flavor"`
		Flavors []struct {
			Name     string   `json:"name"`
			Accounts []any    `json:"accounts"`
			Addons   []string `json:"addons"`
		} `json:"flavors"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if report.Default != "retail" || len(report.Flavors) != 3 {
		t.Errorf("report = %+v", report)
	}
	for _, f := range report.Flavors {
		if f.Accounts == nil || f.Addons == nil {
			t.Errorf("flavor %s has a null list: %+v", f.Name, f)
		}
	}
}

func TestInspectOfAFlavorWithoutAccounts(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "_retail_", "Interface"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, _ := run(t, "-root", root, "inspect")
	if code != 0 || !strings.Contains(out, `"accounts": []`) || !strings.Contains(out, `"addons": []`) {
		t.Errorf("inspect = %d\n%s", code, out)
	}
}

func TestInspectWithoutAnInstall(t *testing.T) {
	isolate(t)
	code, out, errOut := run(t, "-root", t.TempDir(), "inspect")
	if code != 1 || out != "" || !strings.Contains(errOut, "wow-mcp:") {
		t.Errorf("inspect = %d %q %q", code, out, errOut)
	}
}

func TestEnvironmentSetsTheFlags(t *testing.T) {
	isolate(t)
	t.Setenv("WOW_ROOT", fixture(t))
	t.Setenv("WOW_DEFAULT_FLAVOR", "forever")
	code, out, _ := run(t, "inspect")
	if code != 0 || !strings.Contains(out, `"default_flavor": "forever"`) {
		t.Errorf("inspect = %d\n%s", code, out)
	}
}

// serve runs the MCP server over an in-memory pipe and returns a connected client.
func serve(t *testing.T, args ...string) (*mcp.ClientSession, func() (int, string)) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, ct := mcp.NewInMemoryTransports()
	var errOut bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- cli(ctx, args, io.Discard, &errOut, st) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	stop := func() (int, string) {
		_ = cs.Close()
		select {
		case code := <-done:
			return code, errOut.String()
		case <-time.After(10 * time.Second):
			t.Fatal("serve did not stop")
			return -1, ""
		}
	}
	return cs, stop
}

func TestServeAnswersToolCallsAndStopsWhenTheClientLeaves(t *testing.T) {
	isolate(t)
	cs, stop := serve(t, "-root", fixture(t), "-read-only", "-max-output-bytes", "5000", "serve")
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) == 0 {
		t.Fatalf("tools = %v, %v", tools, err)
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "wow_installs", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("wow_installs = %v, %v", res, err)
	}
	code, errOut := stop()
	if code != 0 || !strings.Contains(errOut, "serving") {
		t.Errorf("serve ended with %d, stderr %q", code, errOut)
	}
}

func TestServeWithoutAnInstallStillStarts(t *testing.T) {
	isolate(t)
	cs, stop := serve(t, "-root", t.TempDir())
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "wow_installs", Arguments: map[string]any{}})
	if err != nil || !res.IsError {
		t.Errorf("wow_installs = %v, %v (want a tool error)", res, err)
	}
	code, errOut := stop()
	if code != 0 || !strings.Contains(errOut, "no install detected yet") {
		t.Errorf("serve ended with %d, stderr %q", code, errOut)
	}
}

// brokenTransport never connects, like a stdio pipe that is already closed.
type brokenTransport struct{}

func (brokenTransport) Connect(context.Context) (mcp.Connection, error) {
	return nil, errors.New("pipe closed")
}

func TestServeReportsATransportFailure(t *testing.T) {
	isolate(t)
	var out, errOut bytes.Buffer
	code := cli(context.Background(), []string{"-root", fixture(t)}, &out, &errOut, brokenTransport{})
	if code != 1 || !strings.Contains(errOut.String(), "wow-mcp: pipe closed") {
		t.Errorf("code = %d, stderr %q", code, errOut.String())
	}
}
