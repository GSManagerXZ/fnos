# GSManager 4 飞牛 Docker 应用

此目录只构建飞牛 x86_64 的 `GSManager` Docker 一体 FPK。飞牛应用中心启动一个容器，容器内运行面板、Agent 和游戏进程。使用 Docker `host` 网络，不额外配置端口映射，不启用特权模式或挂载 Docker Socket。安装和更新说明见[飞牛部署](../GSM-Docs/docs-deploy/install/host.mdx#在飞牛-fnos-上安装)与[飞牛更新与卸载](../GSM-Docs/docs-deploy/update/index.mdx#飞牛更新与卸载)。

## 包的组成

- 应用中心按静态 Docker 资源托管 Compose。面板宿主端口由向导填写，Agent 固定监听 IPv4 回环 `4941`；游戏按各自配置监听 NAS 的实际地址和端口。
- 复用现有一体镜像和三个独立持久卷。FPK 只附带 Linux AMD64 首次设置程序、脚本和资源，不携带原生面板或 Agent，不读取或迁移旧原生数据。
- 首次设置通过内核核对 Unix 对端身份，仅接受飞牛的 root 转发进程或专用网关账号，再验证转发的管理员身份和 CSRF。设置进程以容器内面板 UID 运行，密码从匿名标准输入送给现有面板 `init-admin`。网络访问面板仍使用独立 GSManager 账号。

## 构建

1. 在 `setup/` 运行 `go test ./...`。设置 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64`，用 `go build -trimpath` 构建首设程序。
2. 执行 `build.ps1`，提供 `-Version`、`-Setup`、`-SetupSHA256`、`-ChangeLog`，生成独立暂存目录。默认使用 `docker.io/xiaozhu674/gsmanager4:latest`；可通过 `-ImageReference` 指定带仓库的 `:latest`，不锁定镜像版本或摘要。
3. 在 Linux 执行 `bash pack.sh <暂存目录> <官方 fnpack 路径>`，使用已导入的开发者身份，或指定 `--sign <证书路径> <私钥路径>`。私钥不得传输或写进暂存目录；`--nosign` 只用于开发。
4. 独立核对签名、覆盖清单和 SHA-256；用最终包提取的脚本运行 `tests/lifecycle_context.sh`，在隔离 Engine 和飞牛应用中心核对[上架核对清单](REVIEW.md)。

飞牛应用中心展示的版本来自 FPK，与镜像内的 Panel、Agent 组件版本分别维护。Compose 部署时向镜像仓库拉取当时的 `latest`；发布新镜像不会自行替换正在运行的容器。记录验收时实际拉到的镜像摘要与来源提交，用于核对，不写入运行配置。按[飞牛上架流程](https://developer.fnnas.com/docs/quick-started/publish-application/)上传签名 FPK；商店截图在开发者中心单独添加，不放入 FPK。
