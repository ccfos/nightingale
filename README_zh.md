<p align="center">
  <a href="https://github.com/ccfos/nightingale">
    <img src="doc/img/Nightingale_L_V.png" alt="nightingale - cloud native monitoring" width="100" /></a>
</p>
<p align="center">
  <b>开源监控告警管理专家</b>
</p>

<p align="center">
<a href="https://play.n9e.io/api/n9e/auth/demo-login?utm_source=github&utm_medium=readme&utm_content=badge-zh">
  <img alt="Live Demo" src="https://img.shields.io/badge/%E5%9C%A8%E7%BA%BF%E4%BD%93%E9%AA%8C-play.n9e.io-6C53FF"/></a>
<a href="https://n9e.io/zh/docs">
  <img alt="Docs" src="https://img.shields.io/badge/docs-get%20started-brightgreen"/></a>
<a href="https://hub.docker.com/u/flashcatcloud">
  <img alt="Docker pulls" src="https://img.shields.io/docker/pulls/flashcatcloud/nightingale"/></a>
<a href="https://github.com/ccfos/nightingale/graphs/contributors">
  <img alt="GitHub contributors" src="https://img.shields.io/github/contributors-anon/ccfos/nightingale"/></a>
<img alt="GitHub Repo stars" src="https://img.shields.io/github/stars/ccfos/nightingale">
<img alt="GitHub forks" src="https://img.shields.io/github/forks/ccfos/nightingale">
<br/><img alt="GitHub Repo issues" src="https://img.shields.io/github/issues/ccfos/nightingale">
<img alt="GitHub Repo issues closed" src="https://img.shields.io/github/issues-closed/ccfos/nightingale">
<img alt="GitHub latest release" src="https://img.shields.io/github/v/release/ccfos/nightingale"/>
<a href="https://pkg.go.dev/github.com/ccfos/nightingale/v6">
  <img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/ccfos/nightingale/v6.svg"/></a>
<a href="https://coveralls.io/github/ccfos/nightingale?branch=main">
  <img alt="Coverage status" src="https://coveralls.io/repos/github/ccfos/nightingale/badge.svg?branch=main"/></a>
<img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"/>
<a href="https://n9e.slack.com/join/shared_invite/zt-4ejx42fd0-S9aVULH4FTdH~jEAz80U7g">
  <img alt="GitHub contributors" src="https://img.shields.io/badge/join%20slack-%23n9e-brightgreen.svg"/></a>
<a href="https://glama.ai/mcp/servers/ccfos/nightingale">
  <img alt="ccfos/nightingale MCP server" src="https://glama.ai/mcp/servers/ccfos/nightingale/badges/score.svg"/></a>
</p>

[![Indexed on TensorBlock MCP Index](https://mcp-index.tensorblock.co/v1/servers/github-ccfos-nightingale-a9efcea1/badge.svg)](https://www.tensorblock.co/mcp/servers/github-ccfos-nightingale-a9efcea1)

<img referrerpolicy="no-referrer-when-downgrade" src="https://play.n9e.io/stats/p/qD3jn0con" alt="" />

<p align="center">
  <a href="https://play.n9e.io/api/n9e/auth/demo-login?utm_source=github&utm_medium=readme&utm_content=zh">在线体验 (Live Demo)</a> ·
  <a href="https://n9e.io/zh/docs/get-started/quick-start">快速开始</a> ·
  <a href="https://n9e.io/zh/docs">官方文档</a> ·
  <a href="https://n9e.io/zh/download">下载安装</a> ·
  <a href="https://github.com/ccfos/nightingale/releases">版本发布</a>
</p>

[English](./README.md) | [中文](./README_zh.md) | [日本語](./README_ja.md) | [Русский](./README_ru.md)

## 夜莺是什么

夜莺 Nightingale 是一款开源云原生监控告警工具，是中国计算机学会接受捐赠并托管的第一个开源项目，在 GitHub 上有超过 12000 颗星，广受关注和使用。夜莺的统一告警引擎，可以对接 Prometheus、Elasticsearch、ClickHouse、Loki、MySQL 等多种数据源，提供全面的告警判定、丰富的事件处理和灵活的告警分发及通知能力。

夜莺侧重于监控告警，类似于 Grafana 的数据源集成方式，夜莺也是对接多种既有的数据源，不过 Grafana 侧重于可视化，夜莺则是侧重于告警引擎、告警事件的处理和分发。

> - 💡夜莺服务端已内置 MCP Server：n9e 进程自身在 `/mcp` 暴露 [MCP](https://modelcontextprotocol.io/) 端点，无需额外部署任何进程，AI 助手即可用自然语言查数据、管告警，详见下文 [MCP Server](#mcp-server) 章节。
> - 夜莺监控项目，最初由滴滴开发和开源，并于 2022 年 5 月 11 日，捐赠予中国计算机学会开源发展技术委员会（CCF ODTC），为 CCF ODTC 成立后接受捐赠的第一个开源项目。

![](https://n9e.io/img/global/arch-bg.png)

## 夜莺的工作逻辑

很多用户已经自行采集了指标、日志数据，此时就把存储库（VictoriaMetrics、ElasticSearch等）作为数据源接入夜莺，即可在夜莺里配置告警规则、通知规则，完成告警事件的生成和派发。

![夜莺产品架构](doc/img/readme/20240221152601.png)

夜莺项目本身不提供监控数据采集能力。推荐您使用 [Categraf](https://github.com/flashcatcloud/categraf) 作为采集器，可以和夜莺丝滑对接。

[Categraf](https://github.com/flashcatcloud/categraf) 可以采集操作系统、网络设备、各类中间件、数据库的监控数据，通过 Remote Write 协议推送给夜莺，夜莺把监控数据转存到时序库（如 Prometheus、VictoriaMetrics 等），并提供告警和可视化能力。

需要值班排班、告警认领或超时升级时，可以用内置通知媒介[把夜莺告警接入 Flashduty](https://n9e.io/zh/docs/notifications/flashduty?from=nightingale-readme)。

多机房部署时，可以在中心统一管理规则，在链路不稳定的机房部署 `n9e-edge`。与中心断开后，运行中的边缘引擎继续用最后同步的规则查询本地 Prometheus。通知能否送达取决于机房能否直达接收端。

![边缘部署模式](doc/img/readme/20240222102119.png)

图中机房 A 由中心直接判定，机房 B 由本地的 `n9e-edge` 判定。具体配置见[多机房 Prometheus 部署指南](https://n9e.io/zh/docs/install/edge?utm_source=github.com&utm_medium=referral&utm_campaign=edge_partition&utm_content=readme_zh_guide)。

如果两个机房都部署边缘引擎，断开其中一个与中心的连接，再修改告警阈值，哪边会先用上新规则？[查看两机房断网实测、查询日志和复现脚本](https://n9e.io/zh/docs/operations/edge-partition?utm_source=github.com&utm_medium=referral&utm_campaign=edge_partition&utm_content=readme_zh_lab#lab)。

## MCP Server

夜莺**服务端内置 MCP Server**：n9e 进程自身以 Streamable HTTP 方式在 `/mcp` 提供 [Model Context Protocol](https://modelcontextprotocol.io/) 服务，无需额外部署进程。任意 MCP 客户端（Claude Code / Claude Desktop、Cursor、ChatGPT connector、自研 Agent）都可以用自然语言查询和管理夜莺。

### 客户端接入

端点是 `http(s)://<夜莺地址>:17000/mcp`（根路径，不在 `/api/n9e` 下面）。鉴权用个人访问令牌（在页面上 *个人信息 → Token 管理* 里创建），放在 `X-User-Token` 请求头里：

```json
{
  "mcpServers": {
    "nightingale": {
      "type": "http",
      "url": "http://127.0.0.1:17000/mcp",
      "headers": { "X-User-Token": "<你的 token>" }
    }
  }
}
```

每次工具调用都会带着你的 token 在进程内派发到夜莺自己的 HTTP API 上，所以 RBAC、业务组权限和该用户在页面上操作时完全一致 —— 客户端拿不到 token 所属用户看不到的东西。

### Cursor 插件

本仓库同时提供 Cursor 插件，连接用户自己部署的夜莺内置 MCP 服务，
使用 Streamable HTTP，并沿用个人令牌对应的 API 和业务组权限。

先确认夜莺的 `[HTTP.TokenAuth].Enable = true`，
`[HTTP.A2A].Disable` 和 `DisableMCP` 未设置或为 `false`，
再到 **个人信息 → Token 管理** 创建个人令牌。
部分 Docker Compose 示例关闭了 Token 鉴权，需检查实际部署配置。
完整服务端配置见 [MCP 接入文档](doc/api/mcp-server.md)。

在 Cursor 的 **Customize → Plugins → Add → From Local Repository** 中选择
包含插件文件的仓库检出目录，在 `n9e` 市场下找到 `nightingale`，点击 **Add**。
`.cursor-plugin/marketplace.json` 提供仓库安装入口；此方式不依赖公开市场收录。
仓库导入使用 Git 提交快照，因此需先在检出目录提交插件文件再导入。

若要测试尚未提交的改动，可改为复制配置到 Cursor 的本地插件目录。
macOS / Linux 用户在仓库根目录运行：

```bash
mkdir -p ~/.cursor/plugins/local/nightingale/.cursor-plugin
cp .cursor-plugin/plugin.json ~/.cursor/plugins/local/nightingale/.cursor-plugin/
cp mcp.json ~/.cursor/plugins/local/nightingale/
```

如果目标路径已被其他本地插件使用，请换一个目录名。
Cursor 会跳过指向 `~/.cursor/plugins/local` 之外的软链接，因此需复制配置文件。
重启 Cursor 或执行 **Developer: Reload Window**，在 **Customize** 中确认
Nightingale 插件及其 MCP 服务已出现。此安装方式不依赖市场收录。

在 **Customize → Plugins → nightingale → Configure** 中填写变量；
团队分发的插件由管理员在 **Dashboard → Plugins → Configure** 配置：

| 变量 | 填写内容 |
| --- | --- |
| `N9E_MCP_URL` | 完整端点，例如 `https://n9e.example.com/mcp`，必须包含 `/mcp`，并能从客户端访问。 |
| `N9E_TOKEN` | 夜莺个人令牌，插件通过 `X-User-Token` 请求头发送。 |

本机夜莺通常使用 `http://127.0.0.1:17000/mcp`，远程连接使用 HTTPS。
插件清单只声明配置项，`mcp.json` 中只保存占位符；真实令牌放在用户自己的
Cursor 配置里，不要提交到本仓库。
团队分发的插件变量由整个团队共享，应为这条共享连接选择相应的夜莺账号和权限。

在 **Customize** 启用插件的 MCP 服务并确认连接成功。插件服务名会带前缀，
可能显示为 `plugin-nightingale-nightingale`。若保存变量后一直显示 **Connecting**，
打开该 MCP 条目并点击 **Reload**。先查看工具列表，再试两个只读问题：

> 列出我在夜莺中可以访问的业务组。

> 当前有哪些正在触发的告警？按级别分组。

结果应与同一个用户在夜莺页面中看到的数据一致。默认开放只读工具；
写工具需要按 [MCP 文档](doc/api/mcp-server.md#tools-and-permissions)在服务端显式启用。
`401` 表示令牌缺失、无效或 Token 鉴权未启用；`404` 通常表示端点或反向代理路径不对，
应使用 `/mcp`，不是 `/api/n9e/mcp`。

插件格式、变量与本地安装方式遵循 [Cursor 官方插件规范](https://cursor.com/docs/reference/plugins)
和 [本地开发说明](https://cursor.com/docs/plugins#test-plugins-locally)。

### 工具

13 个工具集共 74 个细粒度工具（42 个读、32 个写）：`alerts`、`targets`、`datasource`、`mutes`、`busi_groups`、`notify_rules`、`alert_subscribes`、`event_pipelines`、`users`、`metrics`、`logs`、`dashboards`、`roles`。

**默认只暴露只读工具**，写工具（增删改）需要在配置里显式打开。

### 配置

下面这些都是可选项，`/mcp` 默认就是开启的（`etc/config.toml`）：

```toml
[HTTP.A2A]
# DisableMCP = true                        # 仅关掉 /mcp（Disable = true 会把 /a2a 一起关掉）
# MCPToolsets = ["alerts", "dashboards"]   # 限定暴露哪些工具集，留空 = 全部
# MCPEnableWriteTools = true               # 额外注册写工具，默认只读
```

`/mcp` 的鉴权复用 `[HTTP.TokenAuth]`，需保证后者是启用状态。

### 用 OAuth 2.1 替代 token

`/mcp` 也接受 `Authorization: Bearer` 形式的 OAuth access token，两种玩法：

- 夜莺**自己做授权服务器（AS）**，支持 RFC 7591 动态客户端注册和 PKCE，Claude、ChatGPT 这类托管客户端零预注册就能连上，详见 [doc/api/mcp-oauth-as.md](./doc/api/mcp-oauth-as.md)。
- 夜莺做**资源服务器（RS）**，验证企业既有 IdP（Keycloak、Entra ID、Okta、Auth0）签发的 token，并落到对应的本地用户，权限和审计都按人留痕，详见 [doc/api/a2a-oauth-rs.md](./doc/api/a2a-oauth-rs.md)。

除 MCP 之外，同一个进程还在 `/a2a` 暴露 [A2A](https://a2a-protocol.org/) 端点，把夜莺内置 AI 助手包装成标准的 Agent 供其他智能体调用，详见 [doc/api/a2a.md](./doc/api/a2a.md)。如果你更希望把 MCP Server 作为独立进程部署、去连远端的夜莺，独立版 [n9e-mcp-server](https://github.com/n9e/n9e-mcp-server/) 提供的是同一套工具。

## 值班排班、告警认领与升级

夜莺的侧重点是做告警引擎，即负责产生告警事件，并根据规则做灵活派发，内置支持 20 种通知媒介（电话、短信、邮件、钉钉、飞书、企微、Slack 等）。

夜莺开源版内置 Flashduty 通知媒介。需要汇总多套监控系统的告警，或者让当班人员认领并在超时后升级时，可以把指定告警送到 [Flashduty On-call](https://www.flashduty.com/zh/products/on-call?from=n9e&utm_source=github&utm_medium=referral&utm_campaign=nightingale_integration&utm_content=nightingale-readme)。配置后发一条测试告警，再到 Flashduty 确认事件实际送达。


## 相关资料 & 交流渠道
- 🚀 [免登录在线演示环境 (play.n9e.io)](https://play.n9e.io/api/n9e/auth/demo-login?utm_source=github&utm_medium=readme&utm_content=resources-zh) 预置 18 台实时上报主机、活跃告警、PromQL / LogsQL 一键试查与内置 AI 助手，点开即用
- 📚 [夜莺介绍PPT](https://mp.weixin.qq.com/s/Mkwx_46xrltSq8NLqAIYow) 对您了解夜莺各项关键特性会有帮助（PPT链接在文末）
- 👉 [官方文档站 (n9e.io)](https://n9e.io/zh/docs) 包含快速开始、数据源接入、告警规则库与生产部署指南
- ❤️ [报告 Bug](https://github.com/ccfos/nightingale/issues/new?assignees=&labels=&projects=&template=question.yml) 写清楚问题描述、复现步骤、截图等信息，更容易得到答案
- 💡 前后端代码分离，前端代码仓库：[https://github.com/n9e/fe](https://github.com/n9e/fe)
- 🎯 关注[这个公众号](https://gitlink.org.cn/UlricQin)了解更多夜莺动态和知识
- 🌟 加我微信：`picobyte`（我已关闭好友验证）拉入微信群，备注：`夜莺互助群`，如果已经把夜莺上到生产环境，可联系我拉入资深监控用户群


## 关键特性简介

![夜莺告警规则](doc/img/readme/2025-05-23_18-43-37.png)

- 夜莺支持告警规则、屏蔽规则、订阅规则、通知规则，内置支持 20 种通知媒介，支持消息模板自定义
- 支持事件管道，对告警事件做 Pipeline 处理，方便和自有系统做自动化整合，比如给告警事件附加一些元信息，对事件做 relabel
- 支持业务组概念，引入权限体系，分门别类管理各类规则
- 很多数据库、中间件内置了告警规则，可以直接导入使用，也可以直接导入 Prometheus 的告警规则
- 支持告警自愈，即告警之后自动触发一个脚本执行一些预定义的逻辑，比如清理一下磁盘、抓一下现场等

![夜莺事件大盘](doc/img/readme/2025-05-30_08-49-28.png)

- 夜莺存档了历史告警事件，支持多维度的查询和统计
- 支持灵活的聚合分组，一目了然看到公司的告警事件分布情况

![夜莺集成中心](doc/img/readme/2025-05-23_18-46-06.png)

- 夜莺内置常用操作系统、中间件、数据库的的指标说明、仪表盘、告警规则，不过都是社区贡献的，整体也是参差不齐
- 夜莺直接接收 Remote Write、OpenTSDB、Datadog、Falcon 等多种协议的数据，故而可以和各类 Agent 对接
- 夜莺支持 Prometheus、ElasticSearch、Loki、TDEngine 等多种数据源，可以对其中的数据做告警
- 夜莺可以很方便内嵌企业内部系统，比如 Grafana、CMDB 等，甚至可以配置这些内嵌系统的菜单可见性


![夜莺仪表盘](doc/img/readme/2025-05-23_18-49-02.png)

- 夜莺支持仪表盘功能，支持常见的图表类型，也内置了一些仪表盘，上图是其中一个仪表盘的截图。
- 如果你已经习惯了 Grafana，建议仍然使用 Grafana 看图。Grafana 在看图方面道行更深。
- 机器相关的监控数据，如果是 Categraf 采集的，建议使用夜莺自带的仪表盘查看，因为 Categraf 的指标命名 Follow 的是 Telegraf 的命名方式，和 Node Exporter 不同
- 因为夜莺有个业务组的概念，机器可以归属不同的业务组，有时在仪表盘里只想查看当前所属业务组的机器，所以夜莺的仪表盘可以和业务组联动

## 广受关注
[![Stargazers over time](https://star-history.dera.page/svg?repos=ccfos/nightingale&type=Date)](https://star-history.dera.page/#ccfos/nightingale&Date)

## 感谢众多企业的信赖

![夜莺客户](doc/img/readme/logos.png)

## 社区共建
- ❇️ 请阅读浏览[夜莺开源项目和社区治理架构草案](./doc/community-governance.md)，真诚欢迎每一位用户、开发者、公司以及组织，使用夜莺监控、积极反馈 Bug、提交功能需求、分享最佳实践，共建专业、活跃的夜莺开源社区。
- ❤️ 夜莺贡献者
<a href="https://github.com/ccfos/nightingale/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=ccfos/nightingale" />
</a>

## License
- [Apache License V2.0](https://github.com/ccfos/nightingale/blob/main/LICENSE)
