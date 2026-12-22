//go:build cgo && (linux || darwin || freebsd)

package pluginhost

import (
	"context"
	_ "embed"
	"fmt"
	"net"
	"net/rpc"
	"net/rpc/jsonrpc"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/clienterror"
)

// The child uses ctypes so there is only one Go runtime in that process.
// Go runtimes in separate darwin/amd64 shared images otherwise use the same
// thread-local slot for their current goroutine.
//
//go:embed isolated_plugin.py
var isolatedPluginRunner string

const (
	isolatedPluginStartupTimeout  = 30 * time.Second
	isolatedPluginShutdownTimeout = 5 * time.Second
)

type isolatedLibraryLoader struct{}

type isolatedPluginClient struct {
	commands  net.Conn
	rpc       *rpc.Client
	callbacks net.Conn
	cancel    context.CancelFunc
	process   *os.Process
	exited    chan struct{}
	shutdown  sync.Once
	host      *Host
	pluginID  string
	instance  *hostCallbackInstance
}

// IsolatedPluginCall and IsolatedPluginReply are packet types for net/rpc
// over a private, inherited socket. The same types serve callbacks.
type IsolatedPluginCall struct {
	Method string
	Body   []byte
}

type IsolatedPluginReply struct {
	Code int
	Body []byte
}

type isolatedPluginCallbacks struct {
	ctx      context.Context
	host     *Host
	pluginID string
	instance *hostCallbackInstance
}

func (callbacks *isolatedPluginCallbacks) Call(req IsolatedPluginCall, reply *IsolatedPluginReply) error {
	ctx := withHostCallbackIdentity(callbacks.ctx, callbacks.pluginID, callbacks.instance)
	body, errCall := callbacks.host.callFromPlugin(ctx, req.Method, req.Body)
	if errCall != nil {
		body = marshalRPCError("host_call_failed", errCall.Error(), clienterror.HTTPStatusFromError(errCall))
	}
	reply.Body = body
	return nil
}

func (isolatedLibraryLoader) Open(file pluginFile, host *Host) (pluginClient, error) {
	python, errPython := exec.LookPath("python3")
	if errPython != nil {
		return nil, fmt.Errorf("isolated plugin loader requires python3: %w", errPython)
	}
	loadPath, releaseGuard, errShadow := acquireShadowPluginLoad(file)
	if errShadow != nil {
		return nil, errShadow
	}
	defer releaseGuard()

	commands, commandFile, errCommands := isolatedPluginSocketPair()
	if errCommands != nil {
		return nil, errCommands
	}
	defer commandFile.Close()
	callbacks, callbackFile, errCallbacks := isolatedPluginSocketPair()
	if errCallbacks != nil {
		_ = commands.Close()
		return nil, errCallbacks
	}
	defer callbackFile.Close()

	ctx, cancel := context.WithCancel(context.Background())
	client := &isolatedPluginClient{
		commands: commands, callbacks: callbacks, cancel: cancel, host: host, pluginID: file.ID,
		instance: &hostCallbackInstance{}, exited: make(chan struct{}),
	}
	host.registerHostCallbackInstance(file.ID, client.instance)
	server := rpc.NewServer()
	if errRegister := server.RegisterName("Host", &isolatedPluginCallbacks{
		ctx: ctx, host: host, pluginID: file.ID, instance: client.instance,
	}); errRegister != nil {
		client.closeTransport()
		return nil, errRegister
	}
	client.rpc = jsonrpc.NewClient(commands)
	cmd := exec.Command(python, "-I", "-B", "-c", isolatedPluginRunner, loadPath, strconv.Itoa(int(pluginHostABIVersion)))
	cmd.ExtraFiles = []*os.File{commandFile, callbackFile}
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if errStart := cmd.Start(); errStart != nil {
		client.closeTransport()
		return nil, fmt.Errorf("start isolated plugin: %w", errStart)
	}
	client.process = cmd.Process
	// The parent must close its copies so it sees EOF when the child exits.
	_ = commandFile.Close()
	_ = callbackFile.Close()
	go func() {
		_ = cmd.Wait()
		client.closeTransport()
		close(client.exited)
	}()
	go server.ServeCodec(jsonrpc.NewServerCodec(callbacks))
	_ = commands.SetDeadline(time.Now().Add(isolatedPluginStartupTimeout))
	var abiVersion uint32
	if errReady := client.rpc.Call("Plugin.Ready", struct{}{}, &abiVersion); errReady != nil {
		client.stop()
		return nil, fmt.Errorf("initialize isolated plugin: %w", errReady)
	}
	if abiVersion != pluginHostABIVersion {
		client.stop()
		return nil, fmt.Errorf("plugin ABI version %d is not supported", abiVersion)
	}
	_ = commands.SetDeadline(time.Time{})
	return client, nil
}

func isolatedPluginSocketPair() (net.Conn, *os.File, error) {
	syscall.ForkLock.RLock()
	fds, errPair := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if errPair == nil {
		syscall.CloseOnExec(fds[0])
		syscall.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	if errPair != nil {
		return nil, nil, errPair
	}
	parent := os.NewFile(uintptr(fds[0]), "plugin-host-socket")
	defer parent.Close()
	child := os.NewFile(uintptr(fds[1]), "plugin-child-socket")
	conn, errConn := net.FileConn(parent)
	if errConn != nil {
		_ = child.Close()
		return nil, nil, errConn
	}
	return conn, child, nil
}

func (client *isolatedPluginClient) callbackInstance() *hostCallbackInstance {
	return client.instance
}

func (client *isolatedPluginClient) Call(ctx context.Context, method string, body []byte) ([]byte, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var reply IsolatedPluginReply
	if errCall := client.rpc.Call("Plugin.Call", IsolatedPluginCall{Method: method, Body: body}, &reply); errCall != nil {
		return nil, fmt.Errorf("isolated plugin call %s: %w", method, errCall)
	}
	if reply.Code != 0 && !isPluginErrorEnvelope(reply.Body) {
		return nil, fmt.Errorf("plugin call %s returned %d: %s", method, reply.Code, reply.Body)
	}
	return reply.Body, nil
}

func (client *isolatedPluginClient) Shutdown() {
	client.shutdown.Do(func() {
		_ = client.commands.SetDeadline(time.Now().Add(isolatedPluginShutdownTimeout))
		var reply struct{}
		_ = client.rpc.Call("Plugin.Shutdown", struct{}{}, &reply)
		client.stop()
	})
}

func (client *isolatedPluginClient) stop() {
	_ = client.process.Kill()
	<-client.exited
}

func (client *isolatedPluginClient) closeTransport() {
	client.cancel()
	_ = client.commands.Close()
	_ = client.callbacks.Close()
	client.host.closeHostHTTPCallbackInstance(client.pluginID, client.instance)
}
