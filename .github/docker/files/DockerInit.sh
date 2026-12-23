#!/bin/sh
# $1 = TARGETARCH (amd64, arm64, arm, 386, s390x)
# $2 = TARGETVARIANT (v8, v7, v6, 或空)
case "$1" in
    amd64)
        ARCH="64"
        FNAME="amd64"
        ;;
    386)
        ARCH="32"
        FNAME="386"
        ;;
    arm64)
        ARCH="arm64-v8a"
        FNAME="arm64"
        ;;
    arm)
        case "$2" in
            v6)
                ARCH="arm32-v6"
                FNAME="arm"
                ;;
            v7)
                ARCH="arm32-v7a"
                FNAME="arm"
                ;;
            *)
                ARCH="arm32-v7a"
                FNAME="arm"
                ;;
        esac
        ;;
    *)
        ARCH="64"
        FNAME="amd64"
        ;;
esac
mkdir -p build/bin
cd build/bin
wget "https://github.com/XTLS/Xray-core/releases/latest/download/Xray-linux-${ARCH}.zip"
unzip "Xray-linux-${ARCH}.zip"
rm -f "Xray-linux-${ARCH}.zip" geoip.dat geosite.dat
mv xray "xray-linux-${FNAME}"
wget https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geoip.dat
wget https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat
BIN_DIR="$(pwd)"

# Build sing-box with with_v2ray_api for panel traffic stats
SINGBOX_VERSION="v1.14.11"
SINGBOX_VER="${SINGBOX_VERSION#v}"
cd /tmp
rm -rf sing-box-src
git clone --depth 1 --branch "${SINGBOX_VERSION}" https://github.com/SagerNet/sing-box.git sing-box-src
cd sing-box-src
export GOOS=linux
unset GOARM
case "$1" in
    amd64) export GOARCH=amd64 ;;
    arm64) export GOARCH=arm64 ;;
    386) export GOARCH=386 ;;
    s390x) export GOARCH=s390x ;;
    arm)
        export GOARCH=arm
        case "$2" in
            v6) export GOARM=6 ;;
            *) export GOARM=7 ;;
        esac
        ;;
    *) export GOARCH=amd64 ;;
esac
go build -trimpath \
    -tags "with_quic,with_acme,with_clash_api,with_v2ray_api" \
    -ldflags "-s -w -X github.com/sagernet/sing-box/constant.Version=${SINGBOX_VER}" \
    -o "${BIN_DIR}/sing-box-linux-${FNAME}" ./cmd/sing-box
cd ../../
