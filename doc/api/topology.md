# 拓扑图

在「基础设施 → 拓扑图」查询和阅读已上传图纸，可以按名称、院区和类型筛选。图纸的原件与预览按版本绑定，上传新版期间继续以最近可阅读的版本为当前版。详情页从版本历史选择「在线查看」后才加载对应版本的预览，原件可单独下载。移除记录后，相关文件和历史仍保存在服务端，普通 API 不再返回。

## 权限和文件

角色可分别授予「拓扑图 - 查看和下载」与「拓扑图 - 上传和管理」。管理操作同时要求查看权限，Admin 默认具备两项权限。院区用于筛选。每次预览、原件下载和历史读取均重新检查权限及图纸归属。

单个文件上限 50 MiB。PDF、PNG、JPG、JPEG 直接查看。VSD/VSDX 保留原件，无配套预览时在后台生成 PDF。EDDX 原件同时配套亿图导出的 PDF 或图片，也可以先保存原件再补传。待转换、转换失败及待补传的版本可以手动提供预览。补传与自动转换同时发生时，先成功发布的预览进入该版本。需要替换已发布预览时，可上传带有正确预览的新版本。

在 Center 设置 `[Center.Topology].DataDir` 指定私有文件目录，默认 `data/topology`。多实例须使用相同的持久化文件目录，与数据库一起备份恢复。预览件与原件均通过授权 API 读取。PDF 校验沿用档案阅读运行时及 `[Center.Archives].NodePath`。Visio 自动转换使用 Linux bubblewrap、prlimit、系统 LibreOffice Draw 和中文字体，默认查找 `soffice`，也可沿用 `[Center.Archives].LibreOfficePath` 指定系统二进制。转换进程不能联网，仅以只读方式挂载系统运行时和本次原件，在有容量限制的临时内存文件系统中输出 PDF。运行时缺失或无法创建隔离进程时，转换状态显示失败，可补传预览或恢复运行时后重试。

## HTTP API

接口均位于 `/api/n9e/topology`。图纸修订号用于并发保护。文件读取支持 Range，原件通过附件下载。

| 方法与相对路径 | 用途 |
| --- | --- |
| GET 空路径 | 列表，参数 `q,site,category,page,limit` |
| POST 空路径 | multipart 创建，字段 `title,site,category,description,file,preview` |
| GET `/:id` | 详情、当前可查看版本与分页历史，参数 `page` |
| PUT `/:id` | 更新元数据，附 `revision` |
| DELETE `/:id` | 移除图纸，查询参数 `revision` |
| POST `/:id/versions` | multipart 新版本，字段 `file,preview,revision` |
| GET `/:id/versions/:version/original` | 下载原件 |
| GET / POST `/:id/versions/:version/preview` | 查看预览 / multipart 补传，字段 `preview` |
| POST `/:id/versions/:version/retry` | 重试失败的 Visio 转换 |

类型值为 `network,server,logical,other`，版本状态为 `ready,converting,needs_preview,failed`。
