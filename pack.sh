#!/bin/bash
# 在 Linux 上整理暂存目录权限并调用官方 fnpack；不修改主机签名配置。
set -euo pipefail
if (( $# != 2 && $# != 3 && $# != 5 )); then
    echo '用法：bash pack.sh 暂存目录 fnpack路径 [--nosign | --sign 证书路径 私钥路径]' >&2
    exit 1
fi
stage=$(realpath -e -- "$1")
fnpack=$(realpath -e -- "$2")
mode=${3:-}
args=(build)
case "$mode:$#" in
    :2) ;;
    --nosign:3) args+=(--nosign) ;;
    --sign:5)
        cert=$(realpath -e -- "$4")
        key=$(realpath -e -- "$5")
        [[ -f "$cert" && -f "$key" && ! -L "$5" ]] || { echo '签名证书或私钥不是有效文件。' >&2; exit 1; }
        [[ $key != "$stage/"* && $cert != "$stage/"* ]] || { echo '签名材料不能位于包暂存目录。' >&2; exit 1; }
        key_mode=$(stat -c %a -- "$key")
        (( (8#$key_mode & 077) == 0 )) || { echo '私钥权限过宽；仅允许文件所有者访问。' >&2; exit 1; }
        args+=(--cert "$cert" --key "$key")
        ;;
    *) echo '签名参数不完整；未打包。' >&2; exit 1 ;;
esac
cd -- "$stage"
executable=(cmd/{main,install_init,install_callback,upgrade_init,upgrade_callback,uninstall_init,uninstall_callback,config_init,config_callback} app/fnos/gsm-fnos-setup)
readonly=(manifest ICON.PNG ICON_256.PNG cmd/common config/{privilege,resource} wizard/{install,upgrade,uninstall,config} app/ui/{config,images/icon_64.png,images/icon_256.png} app/docker/docker-compose.yaml app/fnos/{SOURCE.txt,setup.sha256,LICENSE-GSM-panel.txt,LICENSE-GSM-agent.txt})
for path in "${executable[@]}" "${readonly[@]}"; do
    [[ -f $path && ! -L $path ]] || { echo "暂存目录缺少有效文件：$path" >&2; exit 1; }
done
[[ ! -e GSManager.fpk && ! -L GSManager.fpk && -z $(find app cmd config wizard -type l -print) ]] || { echo '暂存目录存在已有包或符号链接。' >&2; exit 1; }
(
    cd app/fnos || exit 1
    [[ $(wc -l < setup.sha256) == 1 ]] && grep -Eq '^[a-f0-9]{64}  gsm-fnos-setup$' setup.sha256 && sha256sum --strict --check setup.sha256
) || { echo '网关程序与摘要清单不符；未调用 fnpack。' >&2; exit 1; }
grep -Eq "^    image: '[a-z0-9][a-z0-9.:-]*/[a-z0-9._/-]+:latest'$" app/docker/docker-compose.yaml || { echo '一体镜像必须使用带仓库的 latest 滚动标签，不得锁定版本或摘要；未调用 fnpack。' >&2; exit 1; }
actual=$(find app cmd config wizard -type f -print | LC_ALL=C sort)
expected=$(printf '%s\n' "${executable[@]}" "${readonly[@]}" | awk '/^(app|cmd|config|wizard)\//' | LC_ALL=C sort)
[[ $actual == "$expected" ]] || { echo '暂存目录存在额外文件，未调用 fnpack。' >&2; exit 1; }
chmod 0755 -- "${executable[@]}"
chmod 0644 -- "${readonly[@]}"
find app cmd config wizard -type d -exec chmod 0755 -- {} +
# fnpack 会自行创建归档及目录条目，签名账户的私有 umask 不能影响安装权限。
(umask 022; "$fnpack" "${args[@]}")
members=$(tar -tf GSManager.fpk)
grep -Fxq -- app.tgz <<< "$members"
normalize_manifest() { sed -E '/^[[:space:]]*checksum[[:space:]]*=/d; s/[[:space:]]*=[[:space:]]*/=/'; }
for path in "${executable[@]}" "${readonly[@]}"; do
    if [[ $path == app/* ]]; then
        tar -xOf GSManager.fpk app.tgz | tar -xzOf - "${path#app/}" | cmp -s -- "$path" -
    elif [[ $path == manifest ]]; then
        cmp -s -- <(normalize_manifest < manifest) <(tar -xOf GSManager.fpk manifest | normalize_manifest)
    else
        tar -xOf GSManager.fpk "$path" | cmp -s -- "$path" -
    fi || { echo "组包结果与暂存文件不一致：$path" >&2; exit 1; }
done
if [[ $mode != --nosign ]]; then
    for i in signature.json checksums.json developer.crt; do grep -Fxq "META-INF/$i" <<< "$members"; done
fi
sha256sum GSManager.fpk
