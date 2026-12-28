#!/bin/sh
# Build a self-contained luci-app-xray-ui .ipk for one OpenWrt architecture.
#
#   ./build-ipk.sh x86_64
#   ./build-ipk.sh aarch64_cortex-a53
#   ./build-ipk.sh arm_cortex-a7_neon-vfpv4
#   ./build-ipk.sh arm_arm1176jzf-s_vfp
#
# The script cross-compiles xray-ui with the host Go toolchain, downloads the
# matching official Xray-core and Loyalsoldier geo data, then packages the
# LuCI app with ipkg-build. Run it on Linux (CI uses ubuntu-latest); Git Bash
# on Windows usually works too, WSL is the safer choice.
#
# Environment:
#   DIST=/path          output directory (default: <repo>/dist)
#   NO_CORE=1           do not bundle the Xray core (use system /usr/bin/xray)
#   NO_GEO=1            do not bundle geoip.dat/geosite.dat
#   NO_SINGBOX=1        do not bundle sing-box (needed by anytls inbounds)
#   XRAY_VERSION=...    pin an Xray-core release tag (default: latest)
#   SINGBOX_VERSION=... pin the bundled sing-box build (default: v1.14.11)

set -eu

HERE=$(cd "$(dirname "$0")" && pwd)
REPO=$(dirname "$HERE")
PKG=luci-app-xray-ui
VERSION=$(tr -d ' \t\r\n' < "$REPO/config/version")
RELEASE=1
ARCH=${1:-}

[ -n "$ARCH" ] || {
	echo "usage: $0 <openwrt-arch>  (e.g. x86_64, aarch64_cortex-a53, arm_cortex-a7_neon-vfpv4)" >&2
	exit 1
}

# Map the OpenWrt package architecture to Go and to the Xray-core release asset.
GOARM=
GOMIPS=
case "$ARCH" in
	x86_64|amd64)
		GOARCH=amd64
		XRAY_ASSET=Xray-linux-64.zip
		;;
	i386|i686)
		GOARCH=386
		XRAY_ASSET=Xray-linux-32.zip
		;;
	s390x)
		GOARCH=s390x
		XRAY_ASSET=Xray-linux-s390x.zip
		;;
	riscv64*)
		GOARCH=riscv64
		XRAY_ASSET=Xray-linux-riscv64.zip
		;;
	loongarch64*|loong64*)
		GOARCH=loong64
		XRAY_ASSET=Xray-linux-loong64.zip
		;;
	powerpc64le*|ppc64le*)
		GOARCH=ppc64le
		XRAY_ASSET=Xray-linux-ppc64le.zip
		;;
	aarch64*|arm64*)
		GOARCH=arm64
		XRAY_ASSET=Xray-linux-arm64-v8a.zip
		;;
	arm_arm926*|armv5*)
		GOARCH=arm
		GOARM=5
		XRAY_ASSET=Xray-linux-arm32-v5.zip
		;;
	arm_arm1176*|armv6*)
		GOARCH=arm
		GOARM=6
		XRAY_ASSET=Xray-linux-arm32-v6.zip
		;;
	arm_cortex-a7*|arm_cortex-a9*|arm_cortex-a15*|armv7*|armv8*)
		GOARCH=arm
		GOARM=7
		XRAY_ASSET=Xray-linux-arm32-v7a.zip
		;;
	*)
		case "$ARCH" in
			mips*|mipsel*)
				echo "MIPS is not supported yet: the pure-Go sqlite backend has no mips port." >&2
				;;
			*)
				echo "unsupported OpenWrt architecture: $ARCH" >&2
				;;
		esac
		exit 1
		;;
esac

# dash does not treat an expanded word like GOARM=7 as an assignment prefix,
# so export these explicitly instead of putting them in front of go build.
if [ -n "$GOARM" ]; then export GOARM; fi
if [ -n "$GOMIPS" ]; then export GOMIPS; fi

command -v go >/dev/null 2>&1 || {
	echo "go toolchain not found in PATH" >&2
	exit 1
}

fetch() {
	if command -v curl >/dev/null 2>&1; then
		curl -fL --retry 3 --retry-delay 3 --connect-timeout 20 --max-time 600 \
			-o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -O "$2" "$1"
	else
		echo "curl or wget is required" >&2
		exit 1
	fi
}

DIST=${DIST:-$REPO/dist}
WORK=$(mktemp -d "${TMPDIR:-/tmp}/xray-ui-luci.XXXXXX")
trap 'rm -rf "$WORK"' EXIT INT TERM

PKGDIR=$WORK/${PKG}_${VERSION}-${RELEASE}_${ARCH}
mkdir -p "$PKGDIR/usr/lib/xray-ui/bin" "$DIST"

echo "== xray-ui $VERSION for $ARCH (GOARCH=$GOARCH${GOARM:+ GOARM=$GOARM}${GOMIPS:+ GOMIPS=$GOMIPS}) =="

echo "== staging LuCI app =="
cp -R "$HERE/root/." "$PKGDIR/"
mkdir -p "$PKGDIR/www"
cp -R "$HERE/htdocs/." "$PKGDIR/www/"

# Build after staging: a previously staged binary under root/ must never win
# over the one compiled for this architecture.
echo "== building xray-ui =="
(
	cd "$REPO"
	CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" \
		go build -trimpath -ldflags '-s -w -buildid=' \
		-o "$PKGDIR/usr/lib/xray-ui/xray-ui" .
)

# The repository may be checked out with CRLF on Windows. Normalise the text
# files that busybox/ucode parse; never touch the binaries under usr/lib.
# A while loop instead of find -exec keeps Git Bash from overflowing its
# exec() environment on Windows.
find "$PKGDIR/etc" "$PKGDIR/lib" "$PKGDIR/usr/share" "$PKGDIR/www" -type f | while IFS= read -r f; do
	sed -i 's/\r$//' "$f"
done
chmod 755 "$PKGDIR/etc/init.d/xray-ui" "$PKGDIR/etc/uci-defaults/90-xray-ui" \
	"$PKGDIR/usr/lib/xray-ui/app-update.sh"

if [ "${NO_CORE:-0}" != "1" ]; then
	command -v unzip >/dev/null 2>&1 || {
		echo "unzip is required to bundle Xray-core (or set NO_CORE=1)" >&2
		exit 1
	}

	echo "== downloading Xray-core =="
	XRAY_BASE=https://github.com/XTLS/Xray-core/releases
	if [ -n "${XRAY_VERSION:-}" ]; then
		XRAY_URL=$XRAY_BASE/download/$XRAY_VERSION/$XRAY_ASSET
	else
		XRAY_URL=$XRAY_BASE/latest/download/$XRAY_ASSET
	fi
	fetch "$XRAY_URL" "$WORK/xray.zip"
	mkdir -p "$WORK/xray"
	unzip -q -o "$WORK/xray.zip" -d "$WORK/xray"
	mv "$WORK/xray/xray" "$PKGDIR/usr/lib/xray-ui/bin/xray-linux-$GOARCH"
	chmod 755 "$PKGDIR/usr/lib/xray-ui/bin/xray-linux-$GOARCH"
else
	echo "== NO_CORE=1: package will use the system /usr/bin/xray =="
fi

# anytls inbounds run on sing-box. Server tarballs get it from release.yml;
# OpenWrt packages need it staged here or the panel shows an unknown version.
if [ "${NO_SINGBOX:-0}" != "1" ]; then
	SINGBOX_VERSION=${SINGBOX_VERSION:-v1.14.11}
	case "$GOARCH${GOARM:+-$GOARM}" in
		amd64) SB_ASSET=amd64 ;;
		arm64) SB_ASSET=arm64 ;;
		386) SB_ASSET=386 ;;
		s390x) SB_ASSET=s390x ;;
		arm-5) SB_ASSET=armv5 ;;
		arm-6) SB_ASSET=armv6 ;;
		arm-7) SB_ASSET=armv7 ;;
		*) SB_ASSET= ;;
	esac
	if [ -n "$SB_ASSET" ]; then
		SB_VER=${SINGBOX_VERSION#v}
		echo "== downloading sing-box $SB_VER ($SB_ASSET) =="
		fetch "https://github.com/urbanescavenger/xray-ui/releases/download/singbox-${SINGBOX_VERSION}/sing-box-${SB_VER}-linux-${SB_ASSET}.tar.gz" "$WORK/sing-box.tar.gz"
		mkdir -p "$WORK/singbox"
		tar xzf "$WORK/sing-box.tar.gz" -C "$WORK/singbox"
		mv "$WORK/singbox/sing-box" "$PKGDIR/usr/lib/xray-ui/bin/sing-box-linux-$GOARCH"
		chmod 755 "$PKGDIR/usr/lib/xray-ui/bin/sing-box-linux-$GOARCH"
	else
		echo "== sing-box: no prebuilt asset for $ARCH, skipping =="
	fi
else
	echo "== NO_SINGBOX=1: package will not include sing-box =="
fi

# The panel's default routing template references geoip:cn / geosite:cn, so the
# geo data is needed even when the core comes from xray-core (which does not
# ship it). NO_GEO=1 skips it for tiny builds that supply their own data.
if [ "${NO_GEO:-0}" != "1" ]; then
	echo "== downloading geo data =="
	for f in geoip.dat geosite.dat; do
		fetch "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/$f" \
			"$PKGDIR/usr/lib/xray-ui/bin/$f"
	done
fi

# Optional Chinese translation. A missing compiler or a po2lmo failure must not
# break the package: LuCI falls back to the English strings.
if [ -f "$HERE/po/zh_Hans/xray-ui.po" ] && command -v gcc >/dev/null 2>&1; then
	echo "== building zh_Hans translation =="
	if (
		set -e
		mkdir -p "$WORK/po2lmo" "$PKGDIR/usr/lib/lua/luci/i18n"
		PO_BASE=https://raw.githubusercontent.com/openwrt/luci/openwrt-18.06/modules/luci-base/src
		for f in po2lmo.c template_lmo.h template_lmo.c; do
			fetch "$PO_BASE/$f" "$WORK/po2lmo/$f"
		done
		cd "$WORK/po2lmo"
		gcc -o po2lmo po2lmo.c template_lmo.c
		./po2lmo "$HERE/po/zh_Hans/xray-ui.po" \
			"$PKGDIR/usr/lib/lua/luci/i18n/xray-ui.zh-cn.lmo"
	); then
		echo "translation built"
	else
		rm -rf "$PKGDIR/usr/lib/lua/luci/i18n"
		echo "warning: po2lmo failed, packaging English strings only" >&2
	fi
fi

echo "== writing control =="
mkdir -p "$PKGDIR/CONTROL"
cat > "$PKGDIR/CONTROL/control" <<EOF
Package: $PKG
Version: $VERSION-$RELEASE
Depends: libc, luci-base, ca-bundle, curl
Architecture: $ARCH
Maintainer: urbanescavenger
Section: luci
Priority: optional
Description: Xray-UI panel with LuCI console and settings wrapper
Source: https://github.com/urbanescavenger/xray-ui
EOF

printf '/etc/config/xray-ui\n' > "$PKGDIR/CONTROL/conffiles"

cat > "$PKGDIR/CONTROL/postinst" <<'EOF'
#!/bin/sh
[ "${IPKG_NO_SCRIPT}" = "1" ] && exit 0
[ -s "${IPKG_INSTROOT}/lib/functions.sh" ] || exit 0
. "${IPKG_INSTROOT}/lib/functions.sh"
default_postinst $0 $@
EOF
chmod 755 "$PKGDIR/CONTROL/postinst"

cat > "$PKGDIR/CONTROL/prerm" <<'EOF'
#!/bin/sh
[ -s "${IPKG_INSTROOT}/lib/functions.sh" ] || exit 0
. "${IPKG_INSTROOT}/lib/functions.sh"
default_prerm $0 $@
EOF
chmod 755 "$PKGDIR/CONTROL/prerm"

echo "== packaging with ipkg-build =="
fetch "https://raw.githubusercontent.com/openwrt/openwrt/openwrt-18.06/scripts/ipkg-build" \
	"$WORK/ipkg-build"
chmod 755 "$WORK/ipkg-build"
"$WORK/ipkg-build" -o root -g root "$PKGDIR" "$DIST"

IPK=$(ls -t "$DIST/${PKG}_${VERSION}-${RELEASE}_${ARCH}".ipk 2>/dev/null | head -n1)
[ -n "$IPK" ] || {
	echo "ipkg-build did not produce an .ipk" >&2
	exit 1
}

echo
echo "built: $IPK"
ls -lh "$IPK"
if command -v sha256sum >/dev/null 2>&1; then
	sha256sum "$IPK"
fi
