FROM golang:1.25.11-alpine AS build

WORKDIR /src

COPY . .
RUN GOTOOLCHAIN=local CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/diorama ./cmd/diorama

FROM alpine:3.24

ARG IMAGE_VERSION=dev
ARG IMAGE_REVISION=unknown

LABEL org.opencontainers.image.title="Diorama" \
      org.opencontainers.image.description="Virtual MQTT gateway and device simulator" \
      org.opencontainers.image.source="https://github.com/pruefwerk/diorama" \
      org.opencontainers.image.licenses="LicenseRef-IBSA-Diorama-1.0" \
      org.opencontainers.image.version="${IMAGE_VERSION}" \
      org.opencontainers.image.revision="${IMAGE_REVISION}"

RUN apk add --no-cache ca-certificates wget \
    && addgroup -S diorama \
    && adduser -S -G diorama diorama \
    && mkdir -p /config /var/lib/diorama \
    && chown -R diorama:diorama /config /var/lib/diorama

COPY --from=build /out/diorama /usr/local/bin/diorama
COPY LICENSE NOTICE /licenses/

USER diorama
EXPOSE 8080

HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=6 \
    CMD wget -q -O - http://127.0.0.1:8080/healthz >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/diorama"]
