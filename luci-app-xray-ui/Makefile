include $(TOPDIR)/rules.mk

PKG_NAME:=luci-app-xray-ui

LUCI_TITLE:=Xray-UI - Xray multi-protocol panel
LUCI_DESCRIPTION:=LuCI wrapper for the xray-ui panel. LuCI configures and runs \
the panel; inbound, user, traffic and subscription management stay in the panel UI.
# luci-base is a runtime requirement, but listing it here would make the SDK
# build luci-base -> lucihttp, and the SDK image lacks lua. The ipk control
# (build-ipk.sh) still declares luci-base for opkg installs.
LUCI_DEPENDS:=+ca-bundle +curl

# The package ships a prebuilt Go binary and (by default) an Xray core, so it is
# architecture specific. Stage root/usr/lib/xray-ui with build-ipk.sh, or let
# the luci workflow do it, before building through an OpenWrt SDK.
# Leaving LUCI_PKGARCH empty keeps PKGARCH at the target architecture.
LUCI_PKGARCH:=

# build-ipk.sh reads ../config/version directly. The SDK build only copies this
# directory, so the workflow passes the version in as XRAY_UI_VERSION; the
# hardcoded fallback must still be kept in sync with config/version.
PKG_VERSION:=$(if $(XRAY_UI_VERSION),$(XRAY_UI_VERSION),26.12.07)
PKG_RELEASE:=1
PKG_LICENSE:=GPL-3.0
PKG_MAINTAINER:=urbanescavenger <https://github.com/urbanescavenger/xray-ui>

define Package/$(PKG_NAME)/conffiles
/etc/config/xray-ui
endef

include $(TOPDIR)/feeds/luci/luci.mk

# call BuildPackage - OpenWrt buildroot signature

# A git checkout made on Windows can lose the executable bit on scripts; the
# standalone build-ipk.sh sets it too. luci.mk calls the hook after copying
# root/ into PKG_BUILD_DIR. Define both the package-name and directory-name
# forms so a renamed checkout directory still works.
define Build/Prepare/$(PKG_NAME)
	@[ -x $(PKG_BUILD_DIR)/root/usr/lib/xray-ui/xray-ui ] || { \
		echo "ERROR: root/usr/lib/xray-ui/xray-ui is missing."; \
		echo "Run luci-app-xray-ui/build-ipk.sh <arch> or stage the binary first."; \
		false; }
	chmod 755 $(PKG_BUILD_DIR)/root/etc/init.d/xray-ui \
		$(PKG_BUILD_DIR)/root/etc/uci-defaults/90-xray-ui \
		$(PKG_BUILD_DIR)/root/usr/lib/xray-ui/app-update.sh
endef

define Build/Prepare/$(notdir $(CURDIR))
	@[ -x $(PKG_BUILD_DIR)/root/usr/lib/xray-ui/xray-ui ] || { \
		echo "ERROR: root/usr/lib/xray-ui/xray-ui is missing."; \
		echo "Run luci-app-xray-ui/build-ipk.sh <arch> or stage the binary first."; \
		false; }
	chmod 755 $(PKG_BUILD_DIR)/root/etc/init.d/xray-ui \
		$(PKG_BUILD_DIR)/root/etc/uci-defaults/90-xray-ui \
		$(PKG_BUILD_DIR)/root/usr/lib/xray-ui/app-update.sh
endef
