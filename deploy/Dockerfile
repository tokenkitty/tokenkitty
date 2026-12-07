# Builds the tokenkitty-server image: the dashboard and server in one static binary.
# Build from the repository root: docker build -f deploy/Dockerfile .

FROM --platform=$BUILDPLATFORM node:26-alpine@sha256:0b8e30cad39525bc7475b098af04fae90f37a981945a51bc129288087ec9129f AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY collector ./collector
COPY internal ./internal
COPY pkg ./pkg
COPY pricing ./pricing
COPY server ./server
COPY --from=web /src/server/webui/dist ./server/webui/dist
ARG VERSION=dev
# built natively for the target platform, so multi-arch images need no emulation
ARG TARGETOS TARGETARCH
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -tags embedweb \
      -ldflags "-s -w -X github.com/tokenkitty/tokenkitty/internal/buildinfo.Version=${VERSION}" \
      -o /out/tokenkitty-server ./cmd/tokenkitty-server

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/tokenkitty-server /tokenkitty-server
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/tokenkitty-server"]
