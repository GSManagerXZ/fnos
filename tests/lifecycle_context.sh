#!/bin/bash
# 用最终包的钩子验证首次安装、应用设置和旧数据保护；只模拟飞牛传入的环境及账户。
set -euo pipefail
cmd_dir=$(realpath -e -- "${1:?请提供已提取的 cmd 目录}")
scratch=$(mktemp -d)
enable_pid=
cleanup() {
    if [[ -n $enable_pid ]]; then
        printf 'commit\n' >&"$release_fd"
        wait "$enable_pid" || :
    fi
    rm -rf -- "$scratch"
}
trap cleanup EXIT
mkdir -- "$scratch/cmd"
cp -- "$cmd_dir/"{common,install_init,install_callback,upgrade_init,upgrade_callback,config_init,config_callback,uninstall_init,main} "$scratch/cmd/"
chmod 0755 -- "$scratch/cmd/install_callback"
ID=$(id -u www-data)
export ID
printf '\n%s\n' 'id() { case "$*" in -un) echo gsmfn_panel;; "-u www-data") echo "$ID";; *) command id "$@";; esac; }' >> "$scratch/cmd/common"
export TRIM_APPNAME=GSManager TRIM_PKGETC="$scratch/etc" TRIM_PKGVAR="$scratch/var" TRIM_APP_STATUS=INSTALL wizard_panel_port=2080
unset wizard_panel_ipv6 wizard_config_panel_ipv6
reject() {
    local reason=$1 message
    shift
    if message=$("$@" 2>&1) || [[ $message != *"$reason"* ]]; then
        printf '拒绝原因不符（期望 %s）：%s\n' "$reason" "$message" >&2
        exit 1
    fi
}
run() { bash "$scratch/cmd/$1" "${@:2}"; }
run install_init
wizard_panel_port=4941 reject '回环管理端口' run install_init
wizard_panel_port=65536 reject '面板端口无效' run install_init
wizard_panel_ipv6=unexpected reject 'IPv6 开关值无效' run install_init
mkdir -- "$TRIM_PKGETC" "$TRIM_PKGVAR"
reject '无法确认现有版本' run upgrade_init
reject '无法确认现有版本' run config_init
wizard_config_panel_ipv6=true reject '无法确认现有版本' run config_callback
run install_callback
[[ $(<"$TRIM_PKGETC/gsmanager-gateway") == "$ID" ]]
run upgrade_init
ipv6_flag=$TRIM_PKGETC/gsmanager-panel-ipv6
[[ ! -e $ipv6_flag ]]
run upgrade_callback
[[ ! -e $ipv6_flag ]]
wizard_panel_ipv6=true run install_callback
[[ -f $ipv6_flag && ! -s $ipv6_flag ]]
run upgrade_callback
[[ -f $ipv6_flag ]]
wizard_panel_ipv6=unexpected reject 'IPv6 开关值无效' run upgrade_callback
[[ -f $ipv6_flag ]]
wizard_panel_ipv6=false run upgrade_callback
[[ ! -e $ipv6_flag ]]
wizard_panel_ipv6=true run upgrade_callback
[[ -f $ipv6_flag ]]
run install_callback
[[ ! -e $ipv6_flag ]]
run config_init
wizard_panel_ipv6=true wizard_config_panel_ipv6=keep run config_callback
[[ ! -e $ipv6_flag ]]
wizard_config_panel_ipv6=true run config_callback
[[ -f $ipv6_flag && ! -s $ipv6_flag ]]
wizard_panel_ipv6=false wizard_config_panel_ipv6=keep run config_callback
reject '缺失或无效' run config_callback
wizard_config_panel_ipv6=unexpected reject '缺失或无效' run config_callback
TRIM_APPNAME=Other wizard_config_panel_ipv6=false reject '应用身份不符' run config_callback
[[ -f $ipv6_flag ]]
wizard_config_panel_ipv6=false run config_callback
wizard_config_panel_ipv6=false run config_callback
[[ ! -e $ipv6_flag && $(<"$TRIM_PKGETC/gsmanager-gateway") == "$ID" ]]

# 在启用的原子提交前暂停；并发关闭成功后，最后提交的启用生效且不留下草稿。
export entered="$scratch/entered" release="$scratch/release"
mkfifo -- "$entered" "$release"
exec {entered_fd}<>"$entered" {release_fd}<>"$release"
printf '\n%s\n' 'mv() { if [[ ${pause_save:-} == yes ]]; then printf "ready\n" > "$entered"; read -r _ < "$release"; fi; command mv "$@"; }' >> "$scratch/cmd/common"
pause_save=yes wizard_config_panel_ipv6=true run config_callback &
enable_pid=$!
read -rt 5 ready <&"$entered_fd"
[[ $ready == ready ]]
wizard_config_panel_ipv6=false run config_callback
[[ ! -e $ipv6_flag ]]
printf 'commit\n' >&"$release_fd"
wait "$enable_pid"
enable_pid=
[[ -f $ipv6_flag && ! -s $ipv6_flag ]]
wizard_config_panel_ipv6=false run config_callback
mkdir -- "$ipv6_flag"
wizard_config_panel_ipv6=true reject '配置文件不可替换' run config_callback
wizard_config_panel_ipv6=false reject '配置文件不可删除' run config_callback
[[ -d $ipv6_flag && -z $(compgen -G "$TRIM_PKGETC/.gsmanager-panel-ipv6.*") ]]
rmdir -- "$ipv6_flag"

printf '%s\n' '保留旧面板配置' > "$TRIM_PKGETC/gsmanager-install"
reject '检测到旧原生版' run install_init
reject '检测到旧原生版' run upgrade_init
reject '检测到旧原生版' run install_callback
wizard_config_panel_ipv6=true reject '检测到旧原生版' run config_callback
run uninstall_init
[[ $(<"$TRIM_PKGETC/gsmanager-install") == '保留旧面板配置' ]]
rm -- "$TRIM_PKGETC/gsmanager-install"
ln -s -- missing "$TRIM_PKGVAR/local-agent"
reject '检测到旧原生版' run install_init
[[ -L $TRIM_PKGVAR/local-agent ]]
run main start
run main stop
status=0
run main status || status=$?
[[ $status == 3 ]]
printf '%s\n' '飞牛钩子：首装、升级、应用设置、并发写入与失败保护、网关身份、旧状态保护和基本启停契约通过。'
