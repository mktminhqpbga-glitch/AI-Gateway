#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#define CLIPROXY_EXPORT __declspec(dllexport)
#else
#define CLIPROXY_EXPORT __attribute__((visibility("default")))
#endif

/* CLIProxyAPI shared library C ABI v1. This plugin only serves read-only assets. */
typedef struct {
    void *ptr;
    size_t len;
} cliproxy_buffer;

typedef struct {
    uint32_t abi_version;
    void *host_ctx;
    int (*call)(void *, const char *, const uint8_t *, size_t, cliproxy_buffer *);
    void (*free_buffer)(void *, size_t);
} cliproxy_host_api;

typedef struct {
    uint32_t abi_version;
    int (*call)(const char *, const uint8_t *, size_t, cliproxy_buffer *);
    void (*free_buffer)(void *, size_t);
    void (*shutdown)(void);
} cliproxy_plugin_api;

typedef struct {
    const char *match;
    const char *data;
    size_t size;
} asset;

#include "assets.h"

static int reply(cliproxy_buffer *response, const char *data, size_t size) {
    response->ptr = malloc(size);
    if (response->ptr == NULL) {
        return 1;
    }
    memcpy(response->ptr, data, size);
    response->len = size;
    return 0;
}

static int has_path(const uint8_t *request, size_t size, const char *match) {
    const size_t length = strlen(match);
    /* Path is a non-escaped ASCII field emitted by the host for a registered GET route. */
    for (size_t index = 0; index + length <= size; index++) {
        if (request[index] == '"' && memcmp(request + index, match, length) == 0) {
            return 1;
        }
    }
    return 0;
}

static int plugin_call(const char *method, const uint8_t *request, size_t size, cliproxy_buffer *response) {
    if (response == NULL || method == NULL) {
        return 1;
    }
    *response = (cliproxy_buffer){0};
    if (strcmp(method, "plugin.register") == 0 || strcmp(method, "plugin.reconfigure") == 0) {
        return reply(response, registration, sizeof(registration) - 1);
    }
    if (strcmp(method, "management.register") == 0) {
        return reply(response, resource_registration, sizeof(resource_registration) - 1);
    }
    if (strcmp(method, "management.handle") == 0 && request != NULL) {
        for (size_t index = 0; index < sizeof(assets) / sizeof(assets[0]); index++) {
            if (has_path(request, size, assets[index].match)) {
                return reply(response, assets[index].data, assets[index].size);
            }
        }
        static const char missing[] = "{\"ok\":true,\"result\":{\"StatusCode\":404}}";
        return reply(response, missing, sizeof(missing) - 1);
    }
    static const char unknown[] = "{\"ok\":false,\"error\":{\"code\":\"unknown_method\",\"message\":\"Unknown plugin method\"}}";
    return reply(response, unknown, sizeof(unknown) - 1);
}

static void plugin_free(void *ptr, size_t size) {
    (void)size;
    free(ptr);
}

static void plugin_shutdown(void) {}

CLIPROXY_EXPORT int cliproxy_plugin_init(const cliproxy_host_api *host, cliproxy_plugin_api *plugin) {
    if (host == NULL || host->abi_version != 1 || plugin == NULL) {
        return 1;
    }
    *plugin = (cliproxy_plugin_api){
        .abi_version = 1,
        .call = plugin_call,
        .free_buffer = plugin_free,
        .shutdown = plugin_shutdown,
    };
    return 0;
}
