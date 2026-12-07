#!/bin/sh
# Online updater for the standalone xray-ui panel.
#
#   app-update.sh check    print current/latest/available as key=value lines
#   app-update.sh update   download the latest GitHub release and replace the
#                          panel binary/core, then restart the service
#
# State is exposed to LuCI through /tmp/xray-ui-update.status and guarded by
# /tmp/xray-ui-update.lock (contains the updater PID).

set -u

PROG=/usr/lib/xray-ui/xray-ui
RUNDIR=/usr/lib/xray-ui
BINDIR=$RUNDIR/bin
INIT=/etc/init.d/xray-ui
STATUS=/tmp/xray-ui-update.status
LOCK=/tmp/xray-ui-update.lock
REPO=urbanescavenger/xray-ui
API=https://api.github.com/repos/$REPO/releases/latest

current_version() {
	if [ -x "$PROG" ]; then
		"$PROG" -v 2>/dev/null | head -n1
	fi
}

latest_tag() {
	curl -fsSL --max-time 20 -H 'User-Agent: xray-ui-updater' \
		-H 'Accept: application/vnd.github+json' "$API" 2>/dev/null |
		sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' |
		head -n1
}

platform() {
	case "$(uname -m)" in
		x86_64|amd64)       echo amd64 ;;
		aarch64|arm64)      echo arm64 ;;
		armv7*|armv8l)      echo armv7 ;;
		armv6*)             echo armv6 ;;
		armv5*)             echo armv5 ;;
		i386|i686)          echo 386 ;;
		s390x)              echo s390x ;;
		*)                  echo "" ;;
	esac
}

# state message current latest
status_write() {
	{
		printf 'state=%s\n' "$1"
		printf 'message=%s\n' "$2"
		printf 'current=%s\n' "$3"
		printf 'latest=%s\n' "$4"
	} > "$STATUS.tmp" && mv -f "$STATUS.tmp" "$STATUS"
}

do_check() {
	local current latest available=0
	current=$(current_version)
	latest=$(latest_tag)
	latest=${latest#v}

	if [ -z "$latest" ]; then
		printf 'current=%s\n' "$current"
		printf 'error=%s\n' "无法获取 GitHub 最新版本"
		return 0
	fi

	[ "$latest" != "$current" ] && available=1
	printf 'current=%s\nlatest=%s\navailable=%s\n' "$current" "$latest" "$available"
}

do_update() {
	if [ -f "$LOCK" ]; then
		local oldpid
		oldpid=$(cat "$LOCK" 2>/dev/null)
		if [ -n "$oldpid" ] && kill -0 "$oldpid" 2>/dev/null; then
			exit 0
		fi
		rm -f "$LOCK"
	fi
	echo $$ > "$LOCK"
	trap 'rm -f "$LOCK"' EXIT INT TERM

	local oldver tag latest plat tmp url newbin newver corename srcname

	oldver=$(current_version)
	tag=$(latest_tag)
	latest=${tag#v}
	if [ -z "$latest" ]; then
		status_write error "无法获取最新版本" "$oldver" ""
		exit 1
	fi

	plat=$(platform)
	if [ -z "$plat" ]; then
		status_write error "不支持的架构: $(uname -m)" "$oldver" "$latest"
		exit 1
	fi

	status_write updating "正在下载更新" "$oldver" "$latest"

	url="https://github.com/$REPO/releases/download/$tag/xray-ui-linux-$plat.tar.gz"
	tmp=/tmp/xray-ui-update.$$
	mkdir -p "$tmp"

	if ! curl -fL --retry 3 --retry-delay 3 --connect-timeout 20 --max-time 900 \
		-H 'User-Agent: xray-ui-updater' -o "$tmp/pkg.tar.gz" "$url"; then
		status_write error "下载失败: $url" "$oldver" "$latest"
		rm -rf "$tmp"
		exit 1
	fi

	if ! tar -xzf "$tmp/pkg.tar.gz" -C "$tmp"; then
		status_write error "解压更新包失败" "$oldver" "$latest"
		rm -rf "$tmp"
		exit 1
	fi

	newbin=$(find "$tmp" -type f -name xray-ui | head -n1)
	if [ -z "$newbin" ] || [ ! -x "$newbin" ]; then
		status_write error "更新包中未找到 xray-ui" "$oldver" "$latest"
		rm -rf "$tmp"
		exit 1
	fi

	newver=$("$newbin" -v 2>/dev/null | head -n1)
	if [ -z "$newver" ]; then
		status_write error "新二进制无法运行" "$oldver" "$latest"
		rm -rf "$tmp"
		exit 1
	fi

	status_write updating "正在替换程序" "$oldver" "$latest"
	"$INIT" stop >/dev/null 2>&1
	sleep 1

	# Keep one backup of the previous binary.
	[ -e "$RUNDIR/xray-ui.bak-$oldver" ] || cp -f "$PROG" "$RUNDIR/xray-ui.bak-$oldver" 2>/dev/null

	if ! cp -f "$newbin" "$RUNDIR/xray-ui.new"; then
		status_write error "写入新程序失败" "$oldver" "$latest"
		"$INIT" start >/dev/null 2>&1
		rm -rf "$tmp"
		exit 1
	fi
	chmod 755 "$RUNDIR/xray-ui.new"
	mv -f "$RUNDIR/xray-ui.new" "$PROG"

	# Refresh the bundled core and geo data when present. The release tarball
	# names ARM cores xray-linux-armv7/6/5, while the panel expects
	# xray-linux-arm (Go's GOARCH).
	case "$plat" in
		armv7|armv6|armv5)
			srcname=xray-linux-$plat
			corename=xray-linux-arm
			;;
		*)
			srcname=xray-linux-$plat
			corename=$srcname
			;;
	esac
	src=$(find "$tmp" -type f -name "$srcname" | head -n1)
	if [ -n "$src" ]; then
		cp -f "$src" "$BINDIR/$corename" 2>/dev/null && chmod 755 "$BINDIR/$corename"
	fi
	for f in geoip.dat geosite.dat; do
		src=$(find "$tmp" -type f -name "$f" | head -n1)
		[ -n "$src" ] && cp -f "$src" "$BINDIR/$f" 2>/dev/null
	done

	"$INIT" start >/dev/null 2>&1
	sleep 3

	if pidof xray-ui >/dev/null 2>&1 && pidof "$corename" >/dev/null 2>&1; then
		status_write done "已更新到 $newver" "$newver" "$latest"
	else
		status_write error "更新后服务启动失败，请检查日志" "$newver" "$latest"
	fi

	rm -rf "$tmp"
}

case "${1:-}" in
	check)  do_check ;;
	update) do_update ;;
	*)
		echo "usage: $0 check|update" >&2
		exit 2
		;;
esac
