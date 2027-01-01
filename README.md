# xray-ui（独立维护分支）

本仓库是 [qist/xray-ui](https://github.com/qist/xray-ui) 的独立维护分支。
上游已于 2026-11 归档停止维护，本仓库沿用 `xray-ui` 名称继续维护。

- 上游基线：commit `8b2855e`（版本 26.10.31）
- 本分支当前版本：`26.12.11`
- 许可证：GPL-3.0（见 [LICENSE](LICENSE)）。原项目版权归 vaxilu、qist 及各位贡献者所有。

> 二进制名、`/etc/xray-ui` 数据目录、systemd 服务名与配置格式均与上游保持一致，
> 已有部署可直接继续使用。

本项目基于上游 X-UI 项目进行功能改动。在此感谢 [vaxilu](https://github.com/vaxilu/x-ui) 及各位为此项目做出贡献的开发者

----------------------------------------------------------------------------------------------------------------------------------------------
### 功能介绍

系统状态监控
支持多协议，网页可视化操作
支持的协议：vmess、vless、trojan、shadowsocks、dokodemo-door、socks、http
支持配置更多传输配置
流量统计，限制流量，限制到期时间
可自定义 xray 配置模板
支持 https 访问面板（自备域名 + ssl 证书）
面板“设置 → 更新”支持在线更新：OpenWrt 安装包走 apk/opkg，脚本安装替换 Release
二进制/内核，Docker 部署提示在宿主机更新镜像
更多高级配置项，详见面板

----------------------------------------------------------------------------------------------------------------------------------------------
### OpenWrt / LuCI 版本

仓库内的 [`luci-app-xray-ui/`](luci-app-xray-ui/) 是 xray-ui 的 OpenWrt LuCI 封装，结构参考
CFPick：**操作台**展示服务状态和面板地址，**设置**只配置面板必要参数，完整的入站/用户/流量/
订阅管理仍在 xray-ui 面板自身界面里完成，功能与普通部署一致。

- **操作台**：运行状态、面板地址、面板版本，打开面板 / 启动 / 停止 / 重启。
- **设置**：启用服务、端口（默认 `54321`）、监听地址（`auto` = 路由器 LAN IP）、Web 路径、
  面板用户名/密码、TLS / mTLS 证书、Xray 内核路径、日志级别。
- LuCI 保存后会重启服务，并把参数同步到面板数据库 `/etc/xray-ui/xray-ui.db`。
- 设置页和面板的“设置 → 更新”支持在线更新：OpenWrt 下用 `apk`/`opkg` 安装
  Release 中对应架构的软件包；脚本安装则下载 `xray-ui-linux-<arch>.tar.gz` 替换
  面板主程序、Xray 内核和 geo 数据后自动重启服务。Docker 部署会提示在宿主机
  `docker pull` 后重建容器。
- 包内自带 xray-ui 主程序、官方 Xray-core 和 Loyalsoldier geo 数据；也可用 `NO_CORE=1`
  构建不带内核的包，复用系统 `/usr/bin/xray`。

安装与自行构建：

```sh
# 从 Release 下载对应架构的 ipk（OpenWrt 24.10 及更早）
opkg install luci-app-xray-ui_26.12.11-1_x86_64.ipk

# OpenWrt 25.12+ 使用 apk（目前 CI 为 x86_64 构建）
apk add --allow-untrusted luci-app-xray-ui-26.12.11-r1.apk

# 或者本地交叉编译打包（产物在 dist/）
./luci-app-xray-ui/build-ipk.sh x86_64
./luci-app-xray-ui/build-ipk.sh aarch64_cortex-a53
./luci-app-xray-ui/build-ipk.sh arm_cortex-a7_neon-vfpv4
./luci-app-xray-ui/build-ipk.sh arm_arm1176jzf-s_vfp
```

首次使用：LuCI → 服务 → Xray-UI → 设置 → 勾选“启用服务” → 保存并应用 → 操作台打开面板。
面板默认账号 `admin / admin`，请立即修改。注意：未配置 TLS 证书时，面板只允许监听内网地址
（`0.0.0.0` 会被程序强制回落到 `127.0.0.1`），因此默认 `listen=auto` 绑定路由器 LAN IP。
当前不支持 MIPS 架构（纯 Go sqlite 后端没有 mips 实现），ARM / AArch64 / x86 均可。
详见 [`luci-app-xray-ui/README.md`](luci-app-xray-ui/README.md)。

----------------------------------------------------------------------------------------------------------------------------------------------

以下安装脚本与使用说明保留作历史参考，不再更新。
    
### VPS 安全加固 建议

<details>
  <summary>点击查看 VPS 安全加固 建议</summary>

1、保持内核版本更新修复内核级别漏洞 

2、开启防火墙千万别裸奔

3、安装 Fail2ban配置 ssh nginx 自动封禁可疑 IP 地址

4、不要使用简单密码，或者禁止使用密码登录，使用 RSA 私钥登录

5、配置ssh 密码重试次数

6、添加指定IP 登陆ssh 删除防火墙里面放行所以ssh 的服务 如果你自己没固定IP 使用clash 或者其它可以代理的ssh 让你vps ip 连接自己

clash 规则   `- DST-PORT,22,ACCESS-DENIED`

firewall 设置

Ubuntu/debain 安装firewall

```bash
# 1、关闭默认 ufw
# 停止ufw服务
sudo systemctl stop ufw
# 关闭开机启动
sudo systemctl disable ufw
# 删除ufw规则
sudo ufw --force reset
# 2 安装firewall
apt update 
apt install -y firewalld
#重载 （在增减规则后，需要重载）
firewall-cmd --reload
#启动
systemctl start firewalld
#重启
systemctl restart firewalld
#设置开机启动
systemctl enable firewalld
#关闭开机启动
systemctl disable firewalld
```

centos/Rocky/Redhat 安装firewall

```bash
yum install -y firewalld
#重载 （在增减规则后，需要重载）
firewall-cmd --reload
#启动
systemctl start firewalld
#重启
systemctl restart firewalld
#设置开机启动
systemctl enable firewalld
#关闭开机启动
systemctl disable firewalld
```

```bash
# 添加 指定ip 访问ssh 服务
firewall-cmd --permanent --add-rich-rule='rule family=ipv4 source address=10.0.0.1/32 service name=ssh accept'
firewall-cmd --permanent --add-rich-rule='rule family="ipv4" source address="103.119.132.41/32" service name="ssh" accept'
# 关闭 ssh 所有ip 访问 服务
firewall-cmd --remove-service=ssh --permanent
# 添加http https 服务
firewall-cmd --add-service=http --permanent
firewall-cmd --add-service=https --permanent
# 生效配置
firewall-cmd --reload
# 查看规则
firewall-cmd --list-all
```
</details>

----------------------------------------------------------------------------------------------------------------------------------------------
更新日志：

2027.1.1 出站写法兼容性检查：Xray-core 在 v26.12.22 起移除了 vmess/vless 出站的嵌套 `settings.vnext`（上游 2026-11-27 #7505），而扁平写法也不是所有内核都认——实测 vless 要 ≥ v25.9.11、vmess 要 ≥ v25.10.15，两种写法都认的重叠区只有 v25.10.15 ~ v26.11.9。面板现在在**保存模板**和**启动内核**时按内核版本两头检查：旧内核配扁平、新内核配 vnext 都会提前报错，指出是哪个出站并给出扁平写法示例。仓库内的示例 [客户端配置模块参考](./media/xray.json) 统一为扁平写法，其中过时的 `mux`（enabled/concurrency，上游已改为 `settings.multiplex` 的 `maxInnerConns` 系列）和错位的 `sockopt`（应位于 `streamSettings.sockopt`）一并修正

2023.8.8 更新到最新的依赖，添加fragment 用于控制发出的 TCP 分片，在某些情况下可以欺骗审查系统，比如绕过 SNI 黑名单。[客户端配置模块参考](./media/xray.json) [官方配置文档](https://xtls.github.io/config/outbounds/freedom.html#outboundconfigurationobject)
  
2023.5.29 添加xray-ui crontab 命令 添加geoip更新到计划任务默认凌晨1.30执行 你可以修改 /etc/crontab文件

2023.5.15 添加xray-ui geoip 更新IP库 添加数据库导入导出

2023.5.6 修复cipherSuites 配置多选 把分割符号从,改成: 由于没看文档就按照常规添加的。很抱歉啊，如果一开始配置了cipherSuites 请改成auto 然后在升级并添加网卡接口可见。

2023.5.4 sniffing 多选，tls cipherSuites 配置多选！

2023.4.28 添加REALITY分享随机选择sni方便使用any_SNI_No_SNI配置方案

2023.4.26 [添加 Nginx前置SNI分流](./Nginx前置SNI分流.md)

2023.4.24 添加一键更新geoip,geosite 添加geoip,geosite 更新版本号

2023.4.23 添加docker镜像

### SSL证书

<details>
  <summary>点击查看SSL证书详情</summary>

### ACME
使用ACME管理SSL证书：

1. 确保您的域名正确解析到服务器。
2. 在终端中运行 `xray-ui` 命令，然后选择 `SSL证书管理`。
3. 您将看到以下选项：

   - **获取 SSL:** 获取SSL证书。
   - **撤销证书:** 吊销现有的SSL证书。
   - **强制续期:** 强制更新SSL证书。

### Certbot

安装并使用Certbot：

```bash
apt-get install certbot -y
certbot certonly --standalone --agree-tos --register-unsafely-without-email -d yourdomain.com
certbot renew --dry-run
```

### Cloudflare

管理脚本内置了Cloudflare的SSL证书申请。要使用此脚本申请证书，您需要以下信息：

- Cloudflare注册的电子邮件
- Cloudflare全局API密钥
- 域名必须通过Cloudflare解析到当前服务器

**如何获取Cloudflare全局API密钥：**

1. 在终端中运行 `xray-ui` 命令，然后选择 `Cloudflare SSL证书`。
2. 访问链接：[Cloudflare API Tokens](https://dash.cloudflare.com/profile/api-tokens)。
3. 点击“查看全局API密钥”（参见下图）：
   ![](media/APIKey1.PNG)
4. 您可能需要重新验证您的账户。之后将显示API密钥（参见下图）：
   ![](media/APIKey2.png)

使用时，只需输入您的 `域名`、`电子邮件` 和 `API密钥`。如下图所示：
   ![](media/DetailEnter.png)

### xray-ui 配置ssl证书
```bash
xray-ui  选择22
输入证书路径跟密钥路径
手动配置证书
/usr/local/xray-ui/xray-ui  cert -webCert /root/cert/你的域名/fullchain.pem -webCertKey /root/cert/你的域名/privkey.pem
清理证书不输入任何东西直接回车
重启xray-ui
xray-ui  选择10

```
### xray-ui 配置mTLS
```bash
xray-ui  选择23
输入证书路径跟密钥路径CA路径
手动配置证书
/usr/local/xray-ui/xray-ui cert -webCert /root/cert/你的域名/fullchain.pem -webCertKey /root/cert/你的域名/privkey.pem -webCa /root/cert/ca.cer
清理证书不输入任何东西直接回车
重启xray-ui
xray-ui  选择10
```
</details>

### docker运行
<details>
  <summary>点击查看 docker运行</summary>

```bash
# 镜像由本仓库 GitHub Actions 构建（多架构：amd64/arm64/armv7/armv6/386）
# Docker Hub（公开）
docker pull urbanescavenger/xray-ui:latest
# GitHub Container Registry（package 默认私有，需先 docker login ghcr.io）
docker pull ghcr.io/urbanescavenger/xray-ui:latest

# 更新：Docker 部署请在宿主机重新 pull 后按原参数重建容器；
# 面板“设置 → 更新”会显示对应命令，不会在容器内替换程序。

docker run -d --net=host \
  -v /etc/xray-ui:/etc/xray-ui \
  -v /root/cert:/root/cert \
  --restart=unless-stopped --name xray-ui \
  urbanescavenger/xray-ui:latest
# tag 说明：latest = 手动触发/正式 tag；main = main 分支最新构建
# 查看默认账号密码
docker exec -ti  启动的容器名 /app/xray-ui setting -show
docker exec -ti xray-ui  /app/xray-ui setting -show
# 设置账号密码
docker exec -ti  启动的容器名 /app/xray-ui setting -password abcd -username abacd 
docker exec -ti xray-ui  /app/xray-ui setting -password abcd -username abacd
# 设置path 
docker exec -ti  启动的容器名 /app/xray-ui setting --webBasePath aaaaddffdf
docker exec -ti xray-ui  /app/xray-ui setting --webBasePath aaaaddffdf
# 证书配置 
## TLS 配置
docker exec -ti xray-ui  /app/xray-ui  cert -webCert /root/cert/你的域名/fullchain.pem -webCertKey /root/cert/你的域名/privkey.pem
## mTLS 配置
docker exec -ti xray-ui  /app/xray-ui cert -webCert /root/cert/你的域名/fullchain.pem -webCertKey /root/cert/你的域名/privkey.pem -webCa /root/cert/ca.cer
# 第一次访问
当前面板http只支持127.0.0.1访问如果外面访问请用ssh转发或者nginx代理或者xray-ui 配置证书 选择22配置证书
ssh 转发 客户机操作 ssh  -f -N -L 127.0.0.1:22222(ssh代理端口未使用端口):127.0.0.1:54321(xray-ui 端口) root@8.8.8.8(xray-ui 服务器ip)
浏览器访问 http://127.0.0.1:22222(ssh代理端口未使用端口)/path(web访问路径)
```
</details>

### 第一次访问

<details>
  <summary>点击查看 手动安装</summary>

```bash
当前面板http只支持127.0.0.1访问如果外面访问请用ssh转发或者nginx代理或者xray-ui 
证书申请： xray-ui  选择19 或者 xray-ui ip_ssl_main 申请IP 证书
```
</details>

2023.4.20 添加 配置文件下载本地，DB文件下载到本地，更新依赖到最新！

2023.4.17 添加uTLS REALITY x25519 使用go原生生成公钥私钥

2023.4.12 升级依赖模块 sockopt 可以在 REALITY TLS NONE 可用！增加REALITY分享连接shortId随机选择

2023.4.11 REALITY 配置 生成 x25519 shortIds等 ！

2023.4.7 添加 xray-ui x25519 生成REALITY公私钥 ！

[xray-ui 面板配置 reality](./reality.md)

2023.3.13 添加reality 支持 !

* [reality 配置参考](./media/reality.png)

2023.3.10 删除旧版XTLS配置以便支持xray1.8.0版本 旧trojan配置请关闭然后打开编辑从新保存即可正常，旧VLESS配置可能需要删除重新创建xray才能启动成功

2023.1.7 添加VLESS-TCP-XTLS-Vision 支持

2022.10.19 更新xray时不更新geoip.dat geosite.dat . geoip.dat geosite.dat 使用[Loyalsoldier](https://github.com/Loyalsoldier/geoip)提供版本单独更新

2022.10.17 更改trojan 可以关闭tls配置可以使用nginx 对外代理

-------------------------------------------------------------------------------------------------------------------------------------------------
### 手动安装

<details>
  <summary>点击查看 手动安装</summary>

```bash
# 下载 
wget  --no-check-certificate -O /usr/local/xray-ui-linux-amd64.tar.gz https://github.com/urbanescavenger/xray-ui/releases/latest/download/xray-ui-linux-amd64.tar.gz

# 解压
    cd /usr/local/
    tar -xvf xray-ui-linux-amd64.tar.gz
    rm xray-ui-linux-amd64.tar.gz -f
    cd xray-ui
    chmod +x xray-ui bin/xray-linux-amd64
    cp -f xray-ui.service /etc/systemd/system/
    wget --no-check-certificate -O /usr/bin/xray-ui https://raw.githubusercontent.com/urbanescavenger/xray-ui/main/xray-ui.sh
    chmod +x /usr/bin/xray-ui
    systemctl daemon-reload
    systemctl enable xray-ui
    systemctl start xray-ui
    # 设置账号密码：
    /usr/local/xray-ui/xray-ui setting -username admin -password admin123
    # 设置端口
   /usr/local/xray-ui/xray-ui setting -port  5432
```
</details>

### VPS直接运行一键脚本

```bash
bash <(curl -Ls  https://raw.githubusercontent.com/urbanescavenger/xray-ui/main/install.sh)
```
#### 编译

<details>
  <summary>点击查看 编译</summary>

本项目已改为纯 Go 依赖（无 CGO），无需安装 C 编译器，支持直接交叉编译。

```bash
git clone https://github.com/urbanescavenger/xray-ui.git

cd xray-ui

# 本机编译
CGO_ENABLED=0 go build -trimpath -ldflags '-s -w -buildid=' -o xray-ui/xray-ui main.go

# 交叉编译（无需安装交叉编译工具链）
# ARM64
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags '-s -w -buildid=' -o xray-ui/xray-ui main.go

# ARMv7
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags '-s -w -buildid=' -o xray-ui/xray-ui main.go

# 386
CGO_ENABLED=0 GOOS=linux GOARCH=386 go build -trimpath -ldflags '-s -w -buildid=' -o xray-ui/xray-ui main.go

# s390x
CGO_ENABLED=0 GOOS=linux GOARCH=s390x go build -trimpath -ldflags '-s -w -buildid=' -o xray-ui/xray-ui main.go
```
</details>

--------------------------------------------------------------------------------------------------------------------------------------------------
### nginx 代理设置

<details>
  <summary>点击查看 反向代理配置</summary>

```nginx
upstream xray-ui {
        least_conn;
        server 127.0.0.1:54321 max_fails=3 fail_timeout=30s;
        keepalive 1000;
}
server {
    listen 443;
    server_name xray.test.com;
    client_max_body_size 0;
    chunked_transfer_encoding on;
    client_body_buffer_size 202400k;
    client_body_in_single_buffer on;
    add_header Strict-Transport-Security "max-age=63072000; includeSubdomains; preload" always;
    add_header X-XSS-Protection "1; mode=block" always;
    add_header X-Frame-Options SAMEORIGIN always;
    add_header X-Content-Type-Options nosniff;
    add_header X-Frame-Options "DENY";
    add_header Alt-Svc 'h3=":443"; ma=86400, h3-29=":443"; ma=86400';
    ssl_certificate /apps/nginx/sslkey/test.com/fullchain.crt;
    ssl_certificate_key /apps/nginx/sslkey/test.com/private.key;
    ssl_buffer_size 4k;
    ssl_protocols TLSv1.3 TLSv1.2;
    ssl_ciphers ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-GCM-SHA256:ECDHE-ECDSA-AES256-GCM-SHA384:ECDHE-RSA-AES256-GCM-SHA384:ECDHE-ECDSA-CHACHA20-POLY1305:ECDHE-RSA-CHACHA20-POLY1305;
    ssl_prefer_server_ciphers on;
    ssl_ecdh_curve X25519:P-256:P-384;
    client_header_timeout 24h;
    keepalive_timeout 24h;
    location / {
        proxy_redirect     off;
        proxy_set_header   Host $host;
        proxy_set_header   X-Real-IP   $remote_addr;
        proxy_set_header   X-Forwarded-Proto $scheme;
        proxy_set_header   X-Forwarded-For  $proxy_add_x_forwarded_for;
        proxy_ssl_session_reuse off;
        proxy_ssl_server_name on;
        proxy_buffering    off;
        proxy_connect_timeout      90;
        proxy_send_timeout         90;
        proxy_read_timeout         90;
        proxy_buffer_size          4k;
        proxy_buffers              4 32k;
        proxy_busy_buffers_size    64k;
        proxy_http_version 1.1;
        proxy_set_header Accept-Encoding "";
        proxy_pass http://xray-ui;
        #proxy_pass_request_headers on;
        proxy_set_header Connection "keep-alive";
        proxy_store off;
    }
 }

 后端https转发配置参考：

 upstream xray-ui {
        least_conn;
        server 127.0.0.1:54321 max_fails=3 fail_timeout=30s;
        keepalive 1000;
}
server {
    listen 443;
    server_name xray.test.com;
    client_max_body_size 0;
    chunked_transfer_encoding on;
    client_body_buffer_size 202400k;
    client_body_in_single_buffer on;
    add_header Strict-Transport-Security "max-age=63072000; includeSubdomains; preload" always;
    add_header X-XSS-Protection "1; mode=block" always;
    add_header X-Frame-Options SAMEORIGIN always;
    add_header X-Content-Type-Options nosniff;
    add_header X-Frame-Options "DENY";
    add_header Alt-Svc 'h3=":443"; ma=86400, h3-29=":443"; ma=86400';
    ssl_certificate /apps/nginx/sslkey/test.com/fullchain.crt;
    ssl_certificate_key /apps/nginx/sslkey/test.com/private.key;
    ssl_buffer_size 4k;
    ssl_protocols TLSv1.3 TLSv1.2;
    ssl_ciphers ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-GCM-SHA256:ECDHE-ECDSA-AES256-GCM-SHA384:ECDHE-RSA-AES256-GCM-SHA384:ECDHE-ECDSA-CHACHA20-POLY1305:ECDHE-RSA-CHACHA20-POLY1305;
    ssl_prefer_server_ciphers on;
    ssl_ecdh_curve X25519:P-256:P-384;
    client_header_timeout 24h;
    keepalive_timeout 24h;
    location / {
        proxy_redirect     off;
        proxy_set_header   Host $host;
        proxy_set_header   X-Real-IP   $remote_addr;
        proxy_set_header   X-Forwarded-For  $proxy_add_x_forwarded_for;
        proxy_set_header   X-Forwarded-Proto $scheme;
        proxy_ssl_session_reuse off;
        proxy_ssl_server_name on;
        proxy_buffering    off;
        proxy_ssl_name xray.test.com; #证书域名
        # 关闭对后端服务器自签名证书的验证
        proxy_ssl_verify off;
        proxy_connect_timeout      90;
        proxy_send_timeout         90;
        proxy_read_timeout         90;
        proxy_buffer_size          4k;
        proxy_buffers              4 32k;
        proxy_busy_buffers_size    64k;
        proxy_http_version 1.1;
        proxy_set_header Accept-Encoding "";
        proxy_pass https://xray-ui;
        #proxy_pass_request_headers on;
        proxy_set_header Connection "keep-alive";
        proxy_store off;
    }
 }

后端mTLS 转发配置参考：
 upstream xray-ui {
        least_conn;
        server 127.0.0.1:54321 max_fails=3 fail_timeout=30s;
        keepalive 1000;
}
server {
    listen 443;
    server_name xray.test.com;
    client_max_body_size 0;
    chunked_transfer_encoding on;
    client_body_buffer_size 202400k;
    client_body_in_single_buffer on;
    add_header Strict-Transport-Security "max-age=63072000; includeSubdomains; preload" always;
    add_header X-XSS-Protection "1; mode=block" always;
    add_header X-Frame-Options SAMEORIGIN always;
    add_header X-Content-Type-Options nosniff;
    add_header X-Frame-Options "DENY";
    add_header Alt-Svc 'h3=":443"; ma=86400, h3-29=":443"; ma=86400';
    ssl_certificate /apps/nginx/sslkey/test.com/fullchain.crt;
    ssl_certificate_key /apps/nginx/sslkey/test.com/private.key;
    ssl_buffer_size 4k;
    ssl_protocols TLSv1.3 TLSv1.2;
    ssl_ciphers ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-GCM-SHA256:ECDHE-ECDSA-AES256-GCM-SHA384:ECDHE-RSA-AES256-GCM-SHA384:ECDHE-ECDSA-CHACHA20-POLY1305:ECDHE-RSA-CHACHA20-POLY1305;
    ssl_prefer_server_ciphers on;
    ssl_ecdh_curve X25519:P-256:P-384;
    client_header_timeout 24h;
    keepalive_timeout 24h;
    # 添加客户端证书和私钥路径
    ssl_client_certificate /apps/nginx/sslkey/test.com/fullchain.crt;
    ssl_certificate_key /apps/nginx/sslkey/test.com/private.key;

    # 如果需要指定 CA 证书
    # ssl_trusted_certificate /apps/nginx/sslkey/test.com/ca.crt;

    # 强制 SSL/TLS
    proxy_ssl_certificate /apps/nginx/sslkey/test.com/fullchain.crt;
    proxy_ssl_certificate_key /apps/nginx/sslkey/test.com/private.key;
    proxy_ssl_trusted_certificate /apps/nginx/sslkey/test.com/ca.crt;

    # 确保启用 TLS 验证
    proxy_ssl_verify on;
    proxy_ssl_verify_depth 2; # 可根据需要调整
    location / {
        proxy_redirect     off;
        proxy_set_header   Host $host;
        proxy_set_header   X-Real-IP   $remote_addr;
        proxy_set_header   X-Forwarded-For  $proxy_add_x_forwarded_for;
        proxy_set_header   X-Forwarded-Proto $scheme;
        proxy_ssl_session_reuse off;
        proxy_ssl_server_name on;
        proxy_buffering    off;
        proxy_ssl_name xray.test.com; #证书域名
        # 关闭对后端服务器自签名证书的验证
        proxy_ssl_verify off;
        proxy_connect_timeout      90;
        proxy_send_timeout         90;
        proxy_read_timeout         90;
        proxy_buffer_size          4k;
        proxy_buffers              4 32k;
        proxy_busy_buffers_size    64k;
        proxy_http_version 1.1;
        proxy_set_header Accept-Encoding "";
        proxy_pass https://xray-ui;
        #proxy_pass_request_headers on;
        proxy_set_header Connection "keep-alive";
        proxy_store off;
    }
 }
 # vpn代理nginx 配置参考
https://github.com/qist/xray/tree/main/xray/nginx
```
</details>

--------------------------------------------------------------------------------------------------------------------------------------------------

### 关于TG通知（上游内容）

<details>
  <summary>点击查看 关于TG通知</summary>

使用说明:在面板后台设置机器人相关参数

Tg机器人Token

Tg机器人ChatId

#### Tg机器人周期运行时间，采用crontab语法参考语法：

30 * * * * * //每一分的第30s进行通知

@hourly //每小时通知

@daily //每天通知（凌晨零点整）

@every 8h //每8小时通知

@every 30s  //每30s通知一次

#### TG通知内容：

节点流量使用

面板登录提醒

节点到期提醒

流量预警提醒

#### TG机器人可输入内容：

/delete port将会删除对应端口的节点

/restart 将会重启xray服务，该命令不会重启xray-ui面板自身

/status 将会获取当前系统状态

/enable port将会开启对应端口的节点

/disable port将会关闭对应端口的节点

/version 0.1.1.1 xray升级到1.6.0版本

/help 获取帮助信息

</details>

### Star

[![Star History Chart](https://star-history.dera.page/svg?repos=urbanescavenger/xray-ui&type=Date)](https://star-history.dera.page/#urbanescavenger/xray-ui&Date)