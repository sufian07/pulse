# syntax=docker/dockerfile:1

# Go builds for any processor from the build machine's own, so no emulation is needed.
FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /pulse ./cmd/pulse

# Only the binary, certificates and time zones: no shell, no package manager.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /pulse /pulse
# A relative state_file in the configuration is kept here; mount a volume to keep it.
WORKDIR /home/nonroot
EXPOSE 8080
# Options given to docker run are added, such as -once; a later -config replaces this one.
ENTRYPOINT ["/pulse", "-config", "/config/pulse.json"]
