# GSManager 4 飞牛 Docker 应用

此目录只构建飞牛 x86_64 的 `GSManager` Docker 一体 FPK。飞牛应用中心启动一个容器，容器内运行面板、Agent 和游戏进程。使用 Docker `host` 网络，不额外配置端口映射，不启用特权模式或挂载 Docker Socket。安装和更新说明见[飞牛部署](../GSM-Docs/docs-deploy/install/host.mdx#在飞牛-fnos-上安装)与[飞牛更新与卸载](../GSM-Docs/docs-deploy/update/index.mdx#飞牛更新与卸载)。

## 包的组成

- 应用中心按静态 Docker 资源托管 Compose。面板端口由安装向导设置，IPv6 监听由安装、升级或应用设置的原生单选项控制，首次安装默认只监听 IPv4。应用设置只保存配置，应用下次启动时读取；不会自行重启。Agent 固定监听 IPv4 回环 `4941`，游戏按各自配置监听 NAS 的实际地址和端口。
- 复用现有一体镜像和三个独立持久卷。FPK 只附带 Linux AMD64 管理网关、脚本和资源，不携带原生面板或 Agent，不读取或迁移旧原生数据。
- 管理网关通过内核核对 Unix 对端身份，仅接受飞牛的 root 转发进程或专用网关账号，再验证转发的管理员身份和 CSRF。网关以容器内面板 UID 运行；初始化和重置密码分别复用镜像的 `init-admin` 标准输入和 `reset-admin-password` 私有终端，不直接读写面板数据库。网络访问面板仍使用独立 GSManager 账号。
- 外部访问来源使用面板卷内的 `fnos-public-origin` 保存，并经镜像原有 `check-network` 校验。启动时以面板 UID 读取，给使用中的面板提供现有环境变量，不由网关触发停机。兼容镜像必须保留上述维护命令、已知终端交互与来源配置，并支持 `GSM_PANEL_LISTEN` 的 `tcp4://IPv4地址:端口` 写法及 `GSM_PANEL_HEALTH_URL`。旧面板不能识别 `tcp4://`，不会回退成双栈。密码命令提示不匹配时不模拟写库，而是在管理页报告不可用或结果待查证。

## 构建

1. 在 `setup/` 运行 `go test ./...`。Linux 的 `TestPanelMaintenanceWithImageBinary` 可在隔离环境通过 `GSM_FNOS_TEST_PANEL` 指向原版面板程序，用临时数据验证终端重置、会话撤销和 HTTPS 来源。设置 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64`，用 `go build -trimpath` 构建网关程序。
2. 执行 `build.ps1`，提供 `-Version`、`-Setup`、`-SetupSHA256`、`-ChangeLog`，生成独立暂存目录。默认使用 `docker.io/xiaozhu674/gameservermanager:latest`；可通过 `-ImageReference` 指定带仓库的 `:latest`，不锁定镜像版本或摘要。
3. 在 Linux 执行 `bash pack.sh <暂存目录> <官方 fnpack 路径>`，使用已导入的开发者身份，或指定 `--sign <证书路径> <私钥路径>`。私钥不得传输或写进暂存目录；`--nosign` 只用于开发。
4. 独立核对签名、覆盖清单和 SHA-256；用最终包提取的脚本运行 `tests/lifecycle_context.sh`，在隔离 Engine 和飞牛应用中心核对[上架核对清单](REVIEW.md)。

飞牛应用中心展示的版本来自 FPK，与镜像内的 Panel、Agent 组件版本分别维护。应用中心重新部署时，Compose 自动从包内指定的仓库拉取 `latest`；已经安装的旧 FPK 要用新签名 FPK 覆盖更新，单独拉新镜像不会切换旧包的仓库或替换运行中的容器。记录验收时实际拉到的镜像摘要与来源提交，用于核对，不写入运行配置。按[飞牛上架流程](https://developer.fnnas.com/docs/quick-started/publish-application/)上传签名 FPK；商店截图在开发者中心单独添加，不放入 FPK。
