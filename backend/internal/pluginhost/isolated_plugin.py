"""Load a single CLIProxyAPI C-ABI library in a process without a Go host."""

import base64
import ctypes as C
import json
import os
import queue
import socket
import sys
import threading


class Channel:
    def __init__(self, fd):
        self.socket = socket.socket(fileno=fd)
        self.socket.set_inheritable(False)
        self.reader = self.socket.makefile("rb")
        self.write_lock = threading.Lock()

    def messages(self):
        for line in self.reader:
            yield json.loads(line)

    def send(self, message):
        payload = json.dumps(message, separators=(",", ":")).encode() + b"\n"
        with self.write_lock:
            self.socket.sendall(payload)


class HostCalls:
    def __init__(self, channel):
        self.channel = channel
        self.pending = {}
        self.lock = threading.Lock()
        self.next_id = 0
        threading.Thread(target=self.receive, daemon=True).start()

    def receive(self):
        for message in self.channel.messages():
            with self.lock:
                reply = self.pending.get(message["id"])
            if reply is not None:
                reply.put(message)
        os._exit(0)

    def call(self, method, data):
        reply = queue.Queue(maxsize=1)
        with self.lock:
            seq = self.next_id
            self.next_id += 1
            self.pending[seq] = reply
        try:
            self.channel.send(
                {"method": "Host.Call", "params": [{"Method": method, "Body": encode(data)}], "id": seq}
            )
            message = reply.get()
            if message["error"] is not None:
                raise RuntimeError(message["error"])
            return decode(message["result"]["Body"])
        finally:
            with self.lock:
                del self.pending[seq]


def encode(payload):
    return base64.b64encode(payload).decode("ascii")


def decode(payload):
    return base64.b64decode(payload) if payload else b""


class Buffer(C.Structure):
    _fields_ = [("ptr", C.c_void_p), ("size", C.c_size_t)]


HostCall = C.CFUNCTYPE(
    C.c_int, C.c_void_p, C.c_char_p, C.c_void_p, C.c_size_t, C.POINTER(Buffer)
)
Free = C.CFUNCTYPE(None, C.c_void_p, C.c_size_t)
PluginCall = C.CFUNCTYPE(C.c_int, C.c_char_p, C.c_void_p, C.c_size_t, C.POINTER(Buffer))
Shutdown = C.CFUNCTYPE(None)


class HostAPI(C.Structure):
    _fields_ = [("version", C.c_uint32), ("ctx", C.c_void_p), ("call", HostCall), ("free", Free)]


class PluginAPI(C.Structure):
    _fields_ = [("version", C.c_uint32), ("call", PluginCall), ("free", Free), ("shutdown", Shutdown)]


class Plugin:
    def __init__(self, path, abi_version, callbacks):
        self.callbacks = callbacks
        self.libc = C.CDLL(None)
        self.libc.malloc.argtypes = (C.c_size_t,)
        self.libc.malloc.restype = C.c_void_p
        self.libc.free.argtypes = (C.c_void_p,)
        self.libc.free.restype = None
        self.host_api = HostAPI(abi_version, 1, HostCall(self.call_host), Free(self.free_host))
        self.api = PluginAPI()
        self.library = C.CDLL(os.path.abspath(path))
        init = self.library.cliproxy_plugin_init
        init.argtypes = (C.POINTER(HostAPI), C.POINTER(PluginAPI))
        init.restype = C.c_int
        code = init(C.byref(self.host_api), C.byref(self.api))
        if code != 0:
            raise RuntimeError(f"cliproxy_plugin_init returned {code}")
        if not self.api.call or not self.api.free:
            raise RuntimeError("plugin function table is incomplete")

    def call_host(self, _ctx, method, request, size, response):
        if response:
            response.contents.ptr = None
            response.contents.size = 0
        if not method:
            return 1
        try:
            data = self.callbacks.call(method.decode("utf-8"), C.string_at(request, size) if size else b"")
            if data and response:
                ptr = self.libc.malloc(len(data))
                if not ptr:
                    return 1
                C.memmove(ptr, data, len(data))
                response.contents.ptr = ptr
                response.contents.size = len(data)
            return 0
        except Exception:
            return 1

    def free_host(self, ptr, _size):
        self.libc.free(ptr)

    def call(self, request):
        data = decode(request["Body"])
        result = Buffer()
        code = self.api.call(request["Method"].encode(), data or None, len(data), C.byref(result))
        try:
            body = C.string_at(result.ptr, result.size) if result.ptr and result.size else b""
            return {"Code": code, "Body": encode(body)}
        finally:
            if result.ptr:
                self.api.free(result.ptr, result.size)

    def shutdown(self):
        if self.api.shutdown:
            self.api.shutdown()


def run():
    commands = Channel(3)
    callbacks = HostCalls(Channel(4))
    plugin = None
    error = None
    try:
        plugin = Plugin(sys.argv[1], int(sys.argv[2]), callbacks)
    except Exception as exc:
        error = str(exc)

    def respond(message, result=None, error=None):
        commands.send({"id": message["id"], "result": result, "error": error})

    def call(message):
        try:
            result = plugin.call(message["params"][0])
        except Exception as exc:
            respond(message, error=str(exc))
        else:
            respond(message, result=result)

    for message in commands.messages():
        method = message["method"]
        if method == "Plugin.Ready":
            respond(message, result=plugin.api.version if plugin else None, error=error)
        elif error is not None:
            respond(message, error=error)
        elif method == "Plugin.Call":
            threading.Thread(target=call, args=(message,), daemon=True).start()
        elif method == "Plugin.Shutdown":
            plugin.shutdown()
            respond(message, result={})
            return
        else:
            respond(message, error="unknown plugin operation")


if __name__ == "__main__":
    try:
        run()
    finally:
        os._exit(0)
