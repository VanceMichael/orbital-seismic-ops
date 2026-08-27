FROM --platform=$BUILDPLATFORM golang:1.25.7-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/orbital-seismic ./cmd/server

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata curl && addgroup -S app && adduser -S -G app app
WORKDIR /app
COPY --from=build /out/orbital-seismic /app/orbital-seismic
USER app
EXPOSE 8080
HEALTHCHECK --interval=5s --timeout=3s --start-period=10s --retries=10 CMD curl -fsS http://127.0.0.1:8080/health/ready || exit 1
ENTRYPOINT ["/app/orbital-seismic"]
