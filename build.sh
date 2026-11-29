#!/bin/bash
IMAGE="registry.cn-hangzhou.aliyuncs.com/wolcen/wackybooks:$(date +'%Y%m%d')"
if [ -n "$1" ]; then
  IMAGE="$IMAGE-$1"
fi
PLATFORM="linux/amd64,linux/arm64"
BUILD_ARG=""
BUILD_ARG="$BUILD_ARG --provenance=false "
BUILD_ARG="$BUILD_ARG --platform $PLATFORM "
BUILD_ARG="$BUILD_ARG --tag $IMAGE "

docker buildx build $BUILD_ARG --push .
