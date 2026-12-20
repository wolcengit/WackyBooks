# 默认使用阿里云仓库，可通过 --build-arg GO_IMAGE=... 和 RUNTIME_IMAGE=... 替换基础镜像。
ARG GO_IMAGE=registry.cn-hangzhou.aliyuncs.com/wolcen/library-golang:1.25-bookworm
ARG RUNTIME_IMAGE=registry.cn-hangzhou.aliyuncs.com/wolcen/library-alpine:3.23

# 运行依赖阶段可独立构建，源码变化时通常可复用这些层。
FROM ${RUNTIME_IMAGE} AS runtime
# 默认安装 Office 组件。无需转换时可用 --build-arg WACKY_INSTALL_OFFICE=0 缩减镜像。
ARG WACKY_INSTALL_OFFICE=1
# 安装 HTTPS 证书和字体，以及 PDF、图片、归档、音视频和 MIDI 处理工具。
# /data 由最终运行服务的 UID/GID 10001 持有，用于存放应用数据。
RUN apk add --no-cache ca-certificates-bundle poppler-utils vips-tools vips-heif font-dejavu 7zip ffmpeg fluidsynth soundfont-timgm \
    && mkdir -m 0700 /data \
    && chown 10001:10001 /data

# 启用 Office 预览时需设置 WACKY_OFFICE_CONVERTER=/usr/local/bin/wacky-office-preview，
# 并确保容器允许 Bubblewrap 创建隔离命名空间。
RUN if [ "$WACKY_INSTALL_OFFICE" = 1 ]; then apk add --no-cache bubblewrap libreoffice-writer libreoffice-calc libreoffice-impress; fi
COPY tools/office-preview.sh /usr/local/bin/wacky-office-preview

# 使用 Go 工具链构建服务端，先下载依赖以便复用模块缓存层。
FROM ${GO_IMAGE} AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

# internal/ 包含内嵌网页资源，发布脚本也可在构建前将已签名的 APK 放入其中。
COPY cmd/ ./cmd/
COPY internal/ ./internal/
# 关闭 CGO，以便生成可在 Alpine 运行的二进制文件。
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/wackybooks ./cmd/wackybooks

# 使用 --target binary 可单独导出服务端二进制文件。
FROM scratch AS binary
COPY --from=build /out/wackybooks /wackybooks

# 默认发布阶段合并运行依赖和服务端程序。
FROM runtime
COPY --from=binary /wackybooks /usr/local/bin/wackybooks

# 服务监听容器的 8080 端口。部署时可挂载 /data 保留应用数据。
ENV WACKY_ADDR=0.0.0.0:8080 \
    WACKY_DATA=/data
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/wackybooks"]
