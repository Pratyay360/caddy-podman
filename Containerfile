FROM docker.io/caddy:builder AS builder

RUN apk add --no-cache gcc musl-dev

ENV CGO_ENABLED=0

RUN XCADDY_GO_BUILD_FLAGS="-ldflags '-w -s' -trimpath -tags nobadger,nomysql,nopgx,containers_image_openpgp" \
  xcaddy build --with github.com/Pratyay360/caddy-podman --output /usr/bin/caddy


FROM docker.io/caddy:alpine
COPY --from=builder /usr/bin/caddy /usr/bin/caddy
