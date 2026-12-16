//go:build !windows

package cmd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	togathermcp "github.com/Togather-Foundation/server/internal/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestServeSIGTERMWithOpenMCPStream(t *testing.T) {
	const subprocessEnv = "TOGATHER_TEST_MCP_SHUTDOWN_SUBPROCESS"
	if os.Getenv(subprocessEnv) == "1" {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		shutdownCtx, shutdownCancel := context.WithCancel(context.Background())
		defer shutdownCancel()
		signals, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGTERM)
		defer stopSignals()

		mux := http.NewServeMux()
		mux.Handle("/mcp", togathermcp.NewStreamableHTTPHandler(mcpserver.NewMCPServer("test", "1")))
		server := newHTTPServer(listener.Addr().String(), mux, shutdownCtx)
		go func() {
			_ = server.Serve(listener)
		}()
		fmt.Println(listener.Addr())
		require.NoError(t, gracefulShutdown(server, zerolog.New(os.Stderr), signals, shutdownCancel))
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Use a subprocess so SIGTERM exercises shutdown without signaling the test runner.
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestServeSIGTERMWithOpenMCPStream$")
	child.Env = append(os.Environ(), subprocessEnv+"=1")
	child.Stderr = os.Stderr
	stdout, err := child.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, child.Start())
	waited := false
	defer func() {
		if !waited {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	}()

	address, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+strings.TrimSpace(address)+"/mcp", nil)
	require.NoError(t, err)
	req.Header.Set("Accept", "text/event-stream")
	response, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	require.Equal(t, http.StatusOK, response.StatusCode)
	require.Equal(t, "text/event-stream", response.Header.Get("Content-Type"))

	require.NoError(t, child.Process.Signal(syscall.SIGTERM))
	const drainLimit = 3 * time.Second
	done := make(chan error, 1)
	go func() {
		done <- child.Wait()
	}()
	waited = true // The goroutine owns Wait from this point.
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(drainLimit):
		_ = child.Process.Kill()
		err := <-done
		t.Fatalf("server did not exit within %s of SIGTERM with an open MCP stream (wait error: %v)", drainLimit, err)
	}
	_, err = io.Copy(io.Discard, response.Body)
	require.NoError(t, err, "the client should receive a clean end of stream")
}
