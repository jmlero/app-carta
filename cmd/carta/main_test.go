package main

import (
	"bufio"
	"context"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServeDefaultsToLoopback(t *testing.T) {
	address := startServe(t, t.TempDir(), "--port", "0")
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	if host != "127.0.0.1" {
		t.Fatalf("default host = %q, want 127.0.0.1", host)
	}
}

func TestServeAcceptsWildcardHost(t *testing.T) {
	address := startServe(t, t.TempDir(), "--host", "0.0.0.0", "--port", "0")
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsUnspecified() {
		t.Fatalf("listen host = %q, want wildcard address", host)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("viewer status = %d, want 200", resp.StatusCode)
	}
}

func TestServeAcceptsIPv6Host(t *testing.T) {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	ln.Close()
	address := startServe(t, t.TempDir(), "--host", "::1", "--port", "0")
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	if host != "::1" {
		t.Fatalf("listen host = %q, want ::1", host)
	}
}

func TestServeFallsBackWhenPortIsOccupied(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, occupiedPort, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	address := startServe(t, t.TempDir(), "--port", occupiedPort)
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	if host != "127.0.0.1" || port == occupiedPort {
		t.Fatalf("fallback address = %q, want another loopback port", address)
	}
}

func TestServeRejectsInvalidListenConfiguration(t *testing.T) {
	for _, args := range [][]string{
		{"--port", "-1"},
		{"--port", "65536"},
		{"--host", "invalid host", "--port", "0"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			output, err := serveCommand(ctx, append([]string{t.TempDir()}, args...)...).CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("invalid configuration started a server instead of failing: %s", output)
			}
			if err == nil {
				t.Fatalf("invalid configuration succeeded: %s", output)
			}
			if !strings.Contains(string(output), "carta:") {
				t.Fatalf("missing listen error: %s", output)
			}
		})
	}
}

func TestServeAcceptsProjectsDirectory(t *testing.T) {
	startServe(t, "--projects", t.TempDir(), "--port", "0")
}

func TestServeRejectsInvalidProjectSelection(t *testing.T) {
	root := t.TempDir()
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"path and projects", []string{root, "--projects", root}, "cannot combine"},
		{"missing projects directory", []string{"--projects", filepath.Join(root, "missing")}, "directory"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			output, err := serveCommand(ctx, tt.args...).CombinedOutput()
			if ctx.Err() != nil || err == nil {
				t.Fatalf("invalid project selection did not fail: %s", output)
			}
			if !strings.Contains(string(output), tt.want) {
				t.Fatalf("error = %q, want %q", output, tt.want)
			}
		})
	}
}

func TestServeProcess(t *testing.T) {
	if os.Getenv("CARTA_TEST_SERVE") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			log.SetFlags(0)
			if err := runServe(os.Args[i+1:]); err != nil {
				log.Fatalf("carta: %v", err)
			}
			return
		}
	}
	t.Fatal("missing serve arguments")
}

func serveCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestServeProcess$", "--"}, args...)...)
	cmd.Env = append(os.Environ(), "CARTA_TEST_SERVE=1")
	return cmd
}

func startServe(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	cmd := serveCommand(ctx, args...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})
	scanner := bufio.NewScanner(stderr)
	var output []string
	for scanner.Scan() {
		line := scanner.Text()
		output = append(output, line)
		if address, ok := strings.CutPrefix(line, "carta: open http://"); ok {
			return address
		}
	}
	t.Fatalf("server did not start: %s (read error: %v)", strings.Join(output, "\n"), scanner.Err())
	return ""
}
