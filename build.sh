#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

usage() {
  cat <<'EOF'
用法：./build.sh [选项]
  ./build.sh --help 或 ./build.sh -h  显示此帮助

每次只选一种构建模式。无参数运行会直接推送 Docker 镜像。

构建并推送 linux/amd64 和 linux/arm64 镜像
  ./build.sh [--suffix 后缀]                内嵌正式签名的 Android APK
  ./build.sh --server-only [--suffix 后缀]  仅发布服务端，无需 Android SDK
  --suffix 后缀 或 -x 后缀  为镜像标签追加后缀。例如 ./build.sh -x rc1 生成 YYYYMMDD-rc1。
  镜像标签默认使用 YYYYMMDD。

首次发布且没有旧密钥时执行一次，不构建或推送镜像
  ./build.sh --init-keystore  在 ~/.config/wackybooks/android-signing/ 创建长期签名密钥和密码文件

仅在本地生成文件，输出到 dist/android/，不接受镜像后缀
  ./build.sh --apk          仅生成正式签名的 WackyBooks.apk 和 SHA-256 校验文件
  ./build.sh --local        生成正式 APK、内嵌该包的本机服务端及校验文件
  ./build.sh --local-debug  生成调试 APK、内嵌该包的本机服务端及校验文件

Android 环境变量（--server-only 可跳过）
  ANDROID_SDK_ROOT 未设置或为空时默认使用 $HOME/Android/Sdk。
  ANDROID_HOME 优先于 ANDROID_SDK_ROOT，ANDROID_BUILD_TOOLS 默认 35.0.0。
  ANDROID_JAVA_HOME 可指定构建用的 JDK 17，不修改系统默认 Java。
  正式包优先复用 WACKY_ANDROID_APK，其次使用下列签名参数，均未设置时使用本机初始化的密钥。
  WACKY_ANDROID_LINK_HOST 可选，填自有 HTTPS 域名（不含协议和端口）以启用系统 App Links。
  ANDROID_KEYSTORE 为密钥库路径，ANDROID_KEY_ALIAS 为密钥别名，
  ANDROID_STORE_PASSWORD 和 ANDROID_KEY_PASSWORD 分别为密钥库密码和密钥密码。
  --local-debug 使用调试签名，无需配置正式签名参数。
EOF
}

usage_error() {
  echo "$1" >&2
  echo '运行 ./build.sh --help 查看用法。' >&2
  exit 2
}

mode=docker
suffix=''
while (( $# )); do
  case $1 in
    --help|-h)
      usage
      exit 0 ;;
    --init-keystore|--local|--local-debug|--apk|--server-only)
      [[ $mode == docker ]] || usage_error '每次只能指定一种构建模式。'
      mode=${1#--}
      shift ;;
    --suffix|-x)
      [[ -z $suffix ]] || usage_error '镜像后缀只能指定一次（--suffix 或 -x）。'
      [[ ${2:-} =~ ^[a-zA-Z0-9_.][a-zA-Z0-9_.-]*$ ]] || usage_error '请提供有效的镜像后缀，例如 -x rc1。'
      suffix=$2
      shift 2 ;;
    *) usage_error "不支持的参数 $1，请使用 --suffix 指定镜像后缀。" ;;
  esac
done
if [[ -n $suffix && $mode != docker && $mode != server-only ]]; then
  usage_error '镜像后缀（--suffix 或 -x）仅适用于 Docker 镜像构建。'
fi

if [[ $mode != server-only ]]; then
  # Gradle 8.13 在 JDK 25 下无法启动。仅为当前构建选择 JDK 17。
  if [[ -n ${ANDROID_JAVA_HOME:-} ]]; then
    export JAVA_HOME="$ANDROID_JAVA_HOME"
  elif [[ -z ${JAVA_HOME:-} ]] || ! grep -q '^JAVA_VERSION="17[."]' "$JAVA_HOME/release" 2>/dev/null; then
    for jdk in "${JAVA_HOME_17_X64:-}" "$HOME"/.sdkman/candidates/java/17.*; do
      if [[ -n $jdk && -x $jdk/bin/javac ]]; then
        export JAVA_HOME="$jdk"
        break
      fi
    done
  fi
  if [[ -n ${JAVA_HOME:-} ]]; then export PATH="$JAVA_HOME/bin:$PATH"; fi
  signing_dir="$HOME/.config/wackybooks/android-signing"
fi

if [[ $mode == init-keystore ]]; then
  umask 077
  command -v keytool >/dev/null && command -v openssl >/dev/null || usage_error '初始化签名需要 JDK 的 keytool 和 openssl。'
  mkdir -p "$(dirname "$signing_dir")"
  mkdir "$signing_dir" || usage_error "无法新建 $signing_dir，已有签名目录不会被覆盖。"
  openssl rand -hex 32 > "$signing_dir/password"
  keytool -genkeypair -storetype PKCS12 -keystore "$signing_dir/release.p12" \
    -storepass:file "$signing_dir/password" -alias wackybooks -keyalg RSA -keysize 3072 \
    -validity 10950 -dname 'CN=WackyBooks Android Release' -noprompt
  echo "签名密钥已创建。请将 $signing_dir 整个目录加密备份，后续发布须使用同一密钥。"
  exit 0
fi

# Stage only the Go sources and signed installer. Keep keys out of Docker.
stage=$(mktemp -d)
trap 'rm -r -- "$stage"' EXIT
out="$PWD/dist/android"
mkdir -p "$out"

if [[ $mode != server-only ]]; then
  export ANDROID_SDK_ROOT="${ANDROID_SDK_ROOT:-$HOME/Android/Sdk}"
  sdk=${ANDROID_HOME:-$ANDROID_SDK_ROOT}
  tools="$sdk/build-tools/${ANDROID_BUILD_TOOLS:-35.0.0}"
  [[ -x $tools/apksigner && -x $tools/aapt ]] || { echo "未找到可执行的 apksigner 或 aapt，请检查 $tools 目录。" >&2; exit 1; }
  name=WackyBooks.apk
  if [[ $mode == local-debug ]]; then
    name=WackyBooks-debug.apk
    android/gradlew -p android :app:assembleDebug
    cp android/app/build/outputs/apk/debug/app-debug.apk "$stage/$name"
  elif [[ -n ${WACKY_ANDROID_APK:-} ]]; then
    cp "$WACKY_ANDROID_APK" "$stage/$name"
  else
    if [[ -n ${ANDROID_KEYSTORE:-}${ANDROID_KEY_ALIAS:-}${ANDROID_STORE_PASSWORD:-}${ANDROID_KEY_PASSWORD:-} ]]; then
      : "${ANDROID_KEYSTORE:?请配置签名密钥库路径}" "${ANDROID_KEY_ALIAS:?请配置签名别名}"
      : "${ANDROID_STORE_PASSWORD:?请配置密钥库密码}" "${ANDROID_KEY_PASSWORD:?请配置密钥密码}"
      signing_args=(--ks "$ANDROID_KEYSTORE" --ks-key-alias "$ANDROID_KEY_ALIAS"
                    --ks-pass env:ANDROID_STORE_PASSWORD --key-pass env:ANDROID_KEY_PASSWORD)
    elif [[ -s $signing_dir/release.p12 && -s $signing_dir/password ]]; then
      signing_args=(--ks "$signing_dir/release.p12" --ks-key-alias wackybooks
                    --ks-pass "file:$signing_dir/password")
    else
      echo '缺少正式签名。首次发布可运行 ./build.sh --init-keystore。已发布过的应用请恢复原密钥，或设置 WACKY_ANDROID_APK 指向已签名的正式包。' >&2
      exit 1
    fi
    android/gradlew -p android :app:assembleRelease
    "$tools/apksigner" sign "${signing_args[@]}" \
      --out "$stage/$name" android/app/build/outputs/apk/release/app-release-unsigned.apk
  fi
  "$tools/apksigner" verify "$stage/$name"
  metadata=$("$tools/aapt" dump badging "$stage/$name")
  [[ $metadata == "package: name='org.wackybooks.app' "* ]] || { echo 'Unexpected APK package name.' >&2; exit 1; }
  if [[ $mode != local-debug && $metadata == *application-debuggable* ]]; then
    echo 'Refusing to publish a debuggable APK.' >&2; exit 1
  fi
  cp "$stage/$name" "$out/$name"
  (cd "$out" && sha256sum "$name" > "$name.sha256")
  [[ $mode != apk ]] || exit 0
fi

mkdir "$stage/src"
cp -R cmd internal Dockerfile .dockerignore go.mod go.sum "$stage/src/"
mkdir "$stage/src/tools"
cp tools/office-preview.sh "$stage/src/tools/"
if [[ $mode != server-only ]]; then
  cp "$stage/$name" "$stage/src/internal/webui/android/"
  code=$(sed -n "s/^package: .*versionCode='\([0-9]*\)'.*/\1/p" <<<"$metadata")
  version=$(sed -n "s/^package: .*versionName='\([^']*\)'.*/\1/p" <<<"$metadata")
  [[ $code =~ ^[1-9][0-9]*$ && $version =~ ^[a-zA-Z0-9.+_-]+$ ]] || usage_error '无法读取 APK 版本。'
  printf '%s\n%s\n' "$code" "$version" > "$stage/src/internal/webui/android/version.txt"
  cp android/release-notes.txt "$stage/src/internal/webui/android/"
  if [[ $mode != local-debug && -n ${WACKY_ANDROID_LINK_HOST:-} ]]; then
    cert=$("$tools/apksigner" verify --print-certs "$stage/$name" | awk '/^Signer #1 certificate SHA-256 digest:/ {print $NF}')
    [[ $cert =~ ^[a-fA-F0-9]{64}$ ]] || usage_error '读取签名证书摘要失败。'
    fingerprint=$(printf '%s' "$cert" | tr 'a-f' 'A-F' | sed 's/../&:/g;s/:$//')
    printf '[{"relation":["delegate_permission/common.handle_all_urls"],"target":{"namespace":"android_app","package_name":"org.wackybooks.app","sha256_cert_fingerprints":["%s"]}}]\n' "$fingerprint" > "$stage/src/internal/webui/android/assetlinks.json"
  fi
fi
if [[ $mode == local || $mode == local-debug ]]; then
  binary="wackybooks-$(go env GOOS)-$(go env GOARCH)"
  (cd "$stage/src" && go build -mod=readonly -o "$out/$binary" ./cmd/wackybooks)
  (cd "$out" && sha256sum "$name" "$binary" > SHA256SUMS)
else
  image="registry.cn-hangzhou.aliyuncs.com/wolcen/wackybooks:$(date +'%Y%m%d')${suffix:+-$suffix}"
  sudo docker buildx build --provenance=false --platform linux/amd64,linux/arm64 --tag "$image" --push "$stage/src"
fi
