# fndeck Hub + Vue 3 全屏管理台 多阶段跨架构构建清单
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml* ./
RUN corepack enable && corepack prepare pnpm@10.33.0 --activate && pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG BUILD_COMMIT=""
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY VERSION /src/VERSION
COPY server/ ./
RUN APP_VERSION="$(tr -d '\r\n ' < /src/VERSION)" \
 && SHORT_COMMIT="$(printf '%s' "${BUILD_COMMIT}" | cut -c1-7)" \
 && LDFLAGS="-s -w -X github.com/ayflying/fndeck/server/internal/consts.Version=${APP_VERSION} -X github.com/ayflying/fndeck/server/internal/consts.BuildCommit=${SHORT_COMMIT}" \
 && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags "${LDFLAGS}" -o /out/fndeck-hub . \
 && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags "${LDFLAGS}" -o /out/fndeck-migrate ./cmd/migrate

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=go-builder /out/fndeck-hub /app/fndeck-hub
COPY --from=go-builder /out/fndeck-migrate /app/fndeck-migrate
COPY server/manifest/config/config.yaml /app/manifest/config/config.yaml
COPY server/manifest/migrations /app/manifest/migrations
COPY --from=web-builder /src/web/dist /app/web/dist

ENV TZ=Asia/Shanghai \
    FNDECK_WEB_DIST_DIR=/app/web/dist \
    FNDECK_ARTIFACT_DIR=/data/artifacts

EXPOSE 8000
CMD ["/app/fndeck-hub"]
