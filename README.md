# caddy-podman

A Caddy v2 app module that watches Podman containers over the Podman Unix API socket, generates Caddy configuration strictly from container labels, and dynamically reloads Caddy as containers start or stop.

first turn on the podman service permanently 

```bash
systemctl --user enable --now podman
```
## Build

The Podman Go bindings require the `containers_image_openpgp` build tag so `gpgme` C headers are not needed:

```bash
XCADDY_GO_BUILD_FLAGS="-ldflags '-w -s' -trimpath -tags nobadger,nomysql,nopgx,containers_image_openpgp" \
  xcaddy build --with github.com/Pratyay360/caddy-podman
```

For local development with `mise`:

```bash
mise run build
```

## Configuration

### Caddyfile

Enable the `podman` global option (defaults to the rootless Podman socket `$XDG_RUNTIME_DIR/podman/podman.sock`):

```caddyfile
{
	podman
}
```

Or configure options explicitly:

```caddyfile
{
	podman {
		socket unix:///run/user/1000/podman/podman.sock
		network my-podman-net
		prefer_host_ports
		label_prefix caddy
	}
}
```

- `socket`: Podman Unix API socket path or `unix://` URI.
- `network`: Default Podman network name when resolving container IPs.
- `prefer_host_ports`: Resolve `{{upstreams}}` to published host ports (`HostIP:HostPort`) before container IPs (useful for rootless Podman when Caddy runs on the host).
- `label_prefix`: Label prefix to inspect (defaults to `caddy`).

### JSON

```json
{
  "apps": {
    "podman": {
      "socket": "unix:///run/user/1000/podman/podman.sock",
      "prefer_host_ports": true
    }
  }
}
```

## Container Labels

Configuration is generated solely from container labels (`caddy` / `caddy.*` / `caddy_*`):

```bash
podman run -d \
  -p 8080:80 \
  --label caddy=http://app.localhost \
  --label caddy.reverse_proxy='{{upstreams 80}}' \
  docker.io/library/nginx:alpine
```

Supported features:

- **Site blocks & directives**: `caddy=<site>`, `caddy.<directive>=<args>`, nested directives (`caddy.reverse_proxy.header_up`), and multi-site groups (`caddy_0`, `caddy_1`).
- **Ordering / repeated directives**: `<N>_<directive>` or `<directive>_<N>` (for example `caddy.0_handle`, `caddy.1_handle`, `caddy.reverse_proxy.header_up_0`).
- **Upstreams**: `{{upstreams}}`, `{{upstreams <port>}}`, or `{{upstreams <scheme> <port>}}` resolve to container network IPs (selectable per container with `caddy.network=<net>`), host-network `127.0.0.1:<port>`, or published host ports.
- **Global options & snippets**: `caddy=""` with sub-labels (e.g. `caddy.email=...`) generates a global options block; `caddy="(snippet)"` generates a snippet.

## Development

```bash
mise run test
mise run lint
```

Or directly with Go:

```bash
go test -tags containers_image_openpgp ./...
golangci-lint run
```
