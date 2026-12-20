ARG GO_IMAGE=registry.cn-hangzhou.aliyuncs.com/wolcen/library-golang:1.25-bookworm
ARG RUNTIME_IMAGE=registry.cn-hangzhou.aliyuncs.com/wolcen/library-alpine:3.23
FROM ${GO_IMAGE} AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/wackybooks ./cmd/wackybooks

FROM scratch AS binary
COPY --from=build /out/wackybooks /wackybooks

FROM ${RUNTIME_IMAGE} AS runtime
ARG WACKY_INSTALL_OFFICE=0
RUN apk add --no-cache ca-certificates-bundle poppler-utils vips-tools vips-heif font-dejavu 7zip ffmpeg fluidsynth soundfont-timgm \
    && mkdir -m 0700 /data \
    && chown 10001:10001 /data

RUN if [ "$WACKY_INSTALL_OFFICE" = 1 ]; then apk add --no-cache bubblewrap libreoffice-writer libreoffice-calc libreoffice-impress; fi
COPY tools/office-preview.sh /usr/local/bin/wacky-office-preview

COPY --from=binary /wackybooks /usr/local/bin/wackybooks

ENV WACKY_ADDR=0.0.0.0:8080 \
    WACKY_DATA=/data
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/wackybooks"]
