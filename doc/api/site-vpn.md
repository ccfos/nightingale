# 站点 OpenVPN 客户端

在「系统配置 → 站点设置 → OpenVPN 客户端」粘贴 GVA 为本站生成的完整接入码，点击「保存并连接」。新码包含客户名称，已签发且未使用的旧码也可提交。连接服务从预先配置的 HTTPS GVA 地址领取经校验的客户名称、OpenVPN 服务端地址、协议和客户端证书。证书和私钥保存在连接容器的私有卷中，客户端配置不写入夜莺数据库。配对后，页面显示客户名称、站点 ID、服务端、连接状态和证书有效期，有站点名称时也会显示。本机隧道 IP 在 OpenVPN 建立会话且本机隧道网卡持有该地址时显示。

支持新版接入码需要同步更新夜莺和连接服务镜像。连接服务根据中控对接入码的校验结果领取站点配置，无需预设站点 ID 或名称。使用另一个站点的有效接入码重新配对后，连接服务以新配置替换本地连接；配对失败保留原配置。续期仍使用当前连接的续期凭证。

页面提供「启用 OpenVPN」开关。关闭后断开隧道和转发，但保留配对证书及配置；重新开启后恢复连接。开关状态保存在连接服务私有卷中，重启后仍然生效。停用时不允许配对。旧部署默认保持启用。未配置连接服务时开关不可操作，页面提示先部署服务；页面不会创建容器或授予系统网络权限。

点击「测试连接」可即时查询 OpenVPN 管理接口，检查当前会话的握手状态和隧道网卡的分配地址。测试不会重启会话。断线、证书过期或配对未完成时，页面显示相应状态。

点击「删除连接」并确认后，连接服务断开隧道，清除本地证书、私钥和配置，页面回到「未配对」。再次连接需要 GVA 签发新的接入码。GVA 中的站点登记保留。

## 部署

使用 `sh docker/site-vpn/build.sh n9e-site-vpn:local` 构建连接服务镜像。将 `docker/site-vpn/compose.yaml` 叠加到现有夜莺 Compose 配置，并设置以下变量。

| 变量 | 值 |
| --- | --- |
| `N9E_SITE_VPN_NIGHTINGALE_IMAGE` | 带 OpenVPN 客户端页面和 API 的夜莺镜像 |
| `N9E_SITE_VPN_GVA_ORIGIN` | 站点登记所在 GVA 的 HTTPS 地址 |

连接服务需要 Linux 的 `/dev/net/tun` 及容器内 `NET_ADMIN`。夜莺通过只读挂载的 Unix 套接字访问连接服务，运行用户须有套接字的访问权限。不同运行 UID 可在连接容器设置 `N9E_SITE_VPN_SOCKET_GROUP_ACCESS=true`，并使用与夜莺相同的 GID；此时控制目录/套接字分别使用 0750/0660 权限，已有挂载目录也需设置相同 GID。默认仍使用 0700/0600。可用 `[Center].SiteVPNSocket` 指定套接字路径，未设置时读取 `N9E_SITE_VPN_SOCKET`。

连接服务可把公司网关对站点隧道服务端口（默认 8443）的访问透传到夜莺的 mTLS 入口。Compose 默认使用 `nightingale:9443`，可用 `N9E_SITE_VPN_NIGHTINGALE` 指定其他地址或设为空关闭转发。远程运维仍按[站点接入](site-access.md)配置独立的 `[Center.SiteAccess].SiteID`、mTLS 和网关授权。VPN 接入码只更新连接配置。通过上述页面验证 OpenVPN 握手时，夜莺无需启用 mTLS 入口。隧道忽略服务端推送的路由。

## 分支预览

独立连接服务使用本预览专属容器、私有状态目录和控制套接字。通过 `python3 -B scripts/preview.py refresh --site-vpn-socket /absolute/private/control.sock` 配置套接字，后续刷新保留该路径。连接服务独立部署；停止或销毁预览时也应停止或删除其专属容器，删除私有目录前先保存所需证据。不要复用生产站点证书。

## 管理接口

以下接口仅接受院内入口的夜莺管理员身份和 `{"dat": ..., "err": ""}` 响应结构。

| 请求 | 行为 |
| --- | --- |
| `GET /api/n9e/site-vpn/status` | 查询连接服务是否已配置（`configured`）及启用状态（`enabled`）、客户名称（`customerName`）、站点、服务端、连接状态及已连接时的本机隧道 IP |
| `PUT /api/n9e/site-vpn/enabled` | 使用 `{"enabled":true/false}` 启用或停用连接，保留配对信息 |
| `POST /api/n9e/site-vpn/pair` | 使用 `{"code":"..."}` 配对站点并启动连接 |
| `POST /api/n9e/site-vpn/test` | 实时检查 OpenVPN 会话及隧道地址 |
| `DELETE /api/n9e/site-vpn/connection` | 断开并清除本地 VPN 配对配置，可重复调用 |
