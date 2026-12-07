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

### JSON caddy.json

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

Caddy file

```json
{
	podman {
		socket unix:///run/user/1000/podman/podman.sock
		network server
	}
}
```



```yaml

name: server
services:
  caddy:
    image: ghcr.io/pratyay360/caddy-podman:latest 
    user: "0:0"
    security_opt:
      - label=disable
    restart: unless-stopped
    ports:
      - "8080:80"
      - "8443:443"
    command: caddy run --config /etc/caddy/Caddyfile
    volumes:
      - /run/user/1000/podman/podman.sock:/run/user/1000/podman/podman.sock
      - ./Caddyfile:/etc/caddy/Caddyfile:Z
      - ./caddy_data:/data:Z
      - ./caddy_config:/config:Z
    environment:
      - CADDY_INGRESS_NETWORKS=server
    networks:
      - server

networks:
  server:
    name: server
    driver: bridge
    external: true

```





