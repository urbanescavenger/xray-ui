# luci-app-xray-ui

在 OpenWrt 上以 LuCI 插件方式运行 **xray-ui** 面板：

- **操作台（Console）**：显示服务运行状态、面板地址和版本，提供打开面板 / 启动 / 停止 / 重启。
- **设置（Settings）**：配置面板必要参数——端口、监听地址、Web 路径、登录账号密码、TLS / mTLS 证书、Xray 内核路径、日志级别。

面板本身仍然是 xray-ui 的完整 Web 管理界面（入站、用户、流量、订阅、面板高级设置都在里面），
LuCI 只做“入口 + 服务托管 + 核心参数”。这与 CFPick 的 LuCI 操作台/设置结构一致。

## 安装

### 直接安装 ipk

从本仓库 Release 下载与本机 opkg 架构一致的包，例如：

```sh
opkg install luci-app-xray-ui_26.12.11-1_x86_64.ipk
```

> OpenWrt 24.10 及更早用 `.ipk`；25.12+ 使用 APK。CI 目前为 **x86_64** 额外构建
> `luci-app-xray-ui-26.12.11-r1.apk`，可直接：
>
> ```sh
> apk add --allow-untrusted luci-app-xray-ui-26.12.11-r1.apk
> ```
>
> 其它架构暂时仍只有 ipk。

包内自带：

- `/usr/lib/xray-ui/xray-ui`（xray-ui 主程序）
- `/usr/lib/xray-ui/bin/xray-linux-<goarch>`（官方 Xray-core）
- `/usr/lib/xray-ui/bin/geoip.dat`、`geosite.dat`（Loyalsoldier 规则库）

如果路由器上已经装有 `xray-core`，也可以用 `NO_CORE=1` 构建不带内核的包（geo 数据仍会打包），
或把“Xray 内核路径”填成 `/usr/bin/xray`。此时建议执行
`/etc/init.d/xray stop; /etc/init.d/xray disable`，避免系统自带的 xray 服务与面板拉起的
xray 实例同时占用端口。

### 自行构建

需要 Linux 环境、Go 工具链、`curl`、`unzip`、`tar`、`gzip`：

```sh
# 常用 OpenWrt 架构
./luci-app-xray-ui/build-ipk.sh x86_64
./luci-app-xray-ui/build-ipk.sh aarch64_cortex-a53
./luci-app-xray-ui/build-ipk.sh aarch64_generic
./luci-app-xray-ui/build-ipk.sh arm_cortex-a7_neon-vfpv4
./luci-app-xray-ui/build-ipk.sh arm_cortex-a9_neon
./luci-app-xray-ui/build-ipk.sh arm_arm1176jzf-s_vfp

# 不打包 Xray 内核（使用系统 /usr/bin/xray）
NO_CORE=1 ./luci-app-xray-ui/build-ipk.sh x86_64
```

> 暂不支持 MIPS（`mipsel_24kc` / `mips_24kc` 等）：面板依赖的纯 Go sqlite 后端没有 mips 实现，
> 交叉编译会失败。ARM / AArch64 / x86 均可正常构建。

产物在 `dist/`。包内的 `Makefile` 也可在 OpenWrt SDK / buildroot 中使用：把
`luci-app-xray-ui/` 整个目录放进 `package/`，并先用脚本或 CI 把
`root/usr/lib/xray-ui/` 下的二进制准备好，否则会打出没有主程序的包。

## 使用

1. LuCI → **服务 → Xray-UI → 设置**；
2. 勾选“启用服务”，按需修改端口（默认 **54321**）、监听地址、Web 路径；
3. “保存并应用”后服务自动启动；
4. 打开 **操作台**，点“打开面板”，用面板账号登录。

首次安装时面板默认账号是 `admin / admin`。**请立即在设置页或面板里改成强密码。**

## 设置项与面板参数的关系

| LuCI 设置 | 写入面板的方式 | 说明 |
| --- | --- | --- |
| 启用服务 | procd 启动 `/usr/lib/xray-ui/xray-ui run` | 安装时自动 `enable`；UCI 的 `enabled` 再决定是否真正拉起 |
| 面板端口 | `xray-ui setting -port` | 默认 54321 |
| 监听地址 | `xray-ui setting -listen` | `auto` = 路由器 LAN IP |
| Web 路径 | `xray-ui setting -webBasePath` | 自动补全首尾 `/` |
| 用户名 / 密码 | `xray-ui setting -username/-password` | 密码留空表示不改动 |
| TLS 证书 / 私钥 / CA | `xray-ui cert` | 证书和私钥必须成对配置 |
| Xray 内核路径 | 软链到 `bin/xray-linux-<goarch>` | 留空优先使用包内内核 |
| 日志级别 | 环境变量 `XUI_LOG_LEVEL` | debug / info / warn / error |

LuCI 保存后会重启服务，并把 UCI 值同步进面板数据库（`/etc/xray-ui/xray-ui.db`）。
**如果在面板里改了端口/监听/账号等核心参数，下次在 LuCI 点“保存并应用”会以 LuCI 为准。**
入站、用户、流量限制等业务数据不受影响。

### 备份与还原

包内带有 `/lib/upgrade/keep.d/luci-app-xray-ui`，因此 OpenWrt 的
**系统 → 备份/刷机 → 配置备份** 会自动列出并保存面板数据库目录 `/etc/xray-ui`
（含 `xray-ui.db`：入站、用户、流量、订阅等全部业务数据）。
`/etc/config/xray-ui`（UCI 配置）本身就是包的 conffile，也会一并保留。

所以无论是 sysupgrade 保留配置，还是在 LuCI 里做“生成备份 / 还原备份”，
刷机或重装后不需要重新配置面板业务数据。

### 在线更新

设置页底部有“在线更新”区块，面板设置页的“更新”标签也使用同一套逻辑：

- 显示当前面板版本和 GitHub 最新 Release 版本；
- “检查更新”会请求 GitHub API；
- 有更新时按钮变为“在线更新”，确认后按安装方式执行：
  - **OpenWrt（ipk / apk 安装）**：下载 Release 中对应架构的软件包，用 `apk`
    或 `opkg` 安装后重启服务；APK 目前只发布 x86_64；
  - **脚本安装（systemd）**：下载 `xray-ui-linux-<arch>.tar.gz`，替换面板主程序、
    Xray 内核、geo 数据和服务单元后重启 systemd 服务；
- **Docker 部署不在容器内更新**：重建容器会丢掉容器内的改动，面板设置页会显示
  在宿主机 `docker pull` + 重建容器的命令；
- 更新期间面板和 Xray 会短暂中断；入口脚本是 `/usr/lib/xray-ui/app-update.sh`
  （实际逻辑在 `xray-ui update`），日志在 `/tmp/xray-ui-update.log`，
  状态在 `/tmp/xray-ui-update.status`。

> 从旧版本升级到带新更新器的版本时，需要先手动安装一次 Release 中的 ipk/apk
> （脚本安装则手动跑一次 `xray-ui update` 或安装 tarball）；之后在线更新才会走新逻辑。
> LuCI 用户请直接安装 ipk/apk：旧版的 tarball 在线更新只替换面板二进制，不会更新
> LuCI 页面文件和 rpcd/ucode。

### 监听地址与 HTTPS

xray-ui 有一项安全行为：**没有配置 TLS 证书时，监听非内网地址会被程序强制回落到 127.0.0.1**。
因此：

- 默认 `listen=auto`，脚本自动取 `br-lan` 的 IPv4 地址，局域网可直接用 `http://路由器IP:端口/` 访问；
- 想用 `0.0.0.0` 监听所有网卡，请同时配置证书和私钥（HTTPS）；
- 只在本机使用时可填 `127.0.0.1`。

防火墙方面，OpenWrt 默认 LAN → 路由器 input 是放行的，WAN 是拒绝的，面板不会默认暴露到公网。
如需远程访问，建议走 VPN 或带 TLS 的反向代理，不要直接把端口映射到 WAN。

> 面板的 Telegram「SSH 登录提醒」依赖系统 `who` 命令。OpenWrt 默认 busybox 可能没有编译
> `who`，此时该提醒不会触发（也不会刷日志），其它功能不受影响。

## 文件布局

```
luci-app-xray-ui/
├── Makefile                     # OpenWrt SDK 用（需预先 stage 二进制）
├── build-ipk.sh                 # 交叉编译 + 打包 ipk 的独立脚本
├── htdocs/luci-static/resources/view/xray-ui/
│   ├── console.js               # 操作台
│   └── settings.js              # 设置
├── po/zh_Hans/xray-ui.po        # 简体中文翻译
└── root/
    ├── etc/config/xray-ui       # UCI 配置
    ├── etc/init.d/xray-ui       # procd 服务
    ├── etc/uci-defaults/90-xray-ui
    ├── lib/upgrade/keep.d/luci-app-xray-ui   # sysupgrade 备份清单（/etc/xray-ui）
    └── usr/share/
        ├── luci/menu.d/luci-app-xray-ui.json
        └── rpcd/{acl.d/luci-app-xray-ui.json,ucode/xray-ui.uc}
```

## 卸载

```sh
opkg remove luci-app-xray-ui
```

`/etc/config/xray-ui` 与面板数据库 `/etc/xray-ui/` 默认保留，重新安装后配置还在。
彻底清理：`rm -rf /etc/xray-ui /usr/lib/xray-ui`。
