#!/bin/bash
# 用最终包的钩子验证首次安装、端口和旧数据保护；只模拟飞牛传入的环境及账户。
set -euo pipefail
cmd_dir=$(realpath -e -- "${1:?请提供已提取的 cmd 目录}")
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
mkdir -- "$scratch/cmd"
cp -- "$cmd_dir/"{common,install_init,install_callback,upgrade_init,uninstall_init,main} "$scratch/cmd/"
ID=$(id -u www-data)
export ID
printf '\n%s\n' 'id() { case "$*" in -un) echo gsmfn_panel;; "-u www-data") echo "$ID";; *) command id "$@";; esac; }' >> "$scratch/cmd/common"
export TRIM_APPNAME=GSManager TRIM_PKGETC="$scratch/etc" TRIM_PKGVAR="$scratch/var" TRIM_APP_STATUS=INSTALL wizard_panel_port=2080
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
mkdir -- "$TRIM_PKGETC" "$TRIM_PKGVAR"
reject '无法确认现有版本' run upgrade_init
run install_callback
[[ $(<"$TRIM_PKGETC/gsmanager-gateway") == "$ID" ]]
run upgrade_init
printf '%s\n' '保留旧面板配置' > "$TRIM_PKGETC/gsmanager-install"
reject '检测到旧原生版' run install_init
reject '检测到旧原生版' run upgrade_init
reject '检测到旧原生版' run install_callback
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
printf '%s\n' '飞牛钩子：首装、端口校验、网关身份、旧状态保护和基本启停契约通过。'
