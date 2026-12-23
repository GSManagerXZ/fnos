#!/bin/bash
# 生成两版独立探针，记录更新时的生命周期和目录保留情况；无后台服务。
set -euo pipefail
if (( $# != 4 )); then
    echo '用法：bash build_lifecycle_probe.sh fnpack路径 已签名面板包 证书路径 私钥路径' >&2
    exit 1
fi
fnpack=$(realpath -e -- "$1")
sample=$(realpath -e -- "$2")
cert=$(realpath -e -- "$3")
key=$(realpath -e -- "$4")
name=GSMFnosProbe61d3
[[ ! -e /var/apps/$name && ! -L /var/apps/$name ]] || { echo '发现重名探针，未生成；请先核对已装应用。' >&2; exit 1; }
logdir=$(mktemp -d -- "/tmp/$name.XXXXXXXX")
# 只有这个新建的测试目录可写，不放密码、Token 或其他私有数据。
chmod 1733 -- "$logdir"
out=$(mktemp -d -- "$PWD/lifecycle-probe.XXXXXXXX")

for version in 1.1.0 1.1.1; do
    stage="$out/$version"
    mkdir -p -- "$stage"/{app,cmd,config}
    cat > "$stage/manifest" <<EOF
appname=$name
version=$version
display_name=GSManager 生命周期探针
desc=只验证应用中心更新和卸载，不监听端口，不安装业务制品。
source=thirdparty
platform=x86
maintainer=GSManagerXZ
os_min_version=1.2.1202
ctl_stop=true
checkport=false
EOF
    tar -xf "$sample" -C "$stage" ICON.PNG ICON_256.PNG
    printf '%s\n' '{"defaults":{"run-as":"package"},"username":"gsmfnp61d3","groupname":"gsmfnp61d3"}' > "$stage/config/privilege"
    printf '{}\n' > "$stage/config/resource"
    printf '%s\n' "$version" > "$stage/app/lifecycle-probe-version"
    for hook in install_init install_callback main upgrade_init upgrade_callback uninstall_init uninstall_callback; do
        {
            printf '#!/bin/bash\nset -euo pipefail\nlogdir=%q\nhook=%q\n' "$logdir" "$hook"
            cat <<'EOF'
[[ ${TRIM_APPNAME:-} == GSMFnosProbe61d3 ]] || exit 1
[[ $hook != main || ${1:-} != status ]] || exit 3
log=$(mktemp -- "$logdir/$hook.XXXXXXXX")
{
    printf '%s %s status=%q appver=%q oldver=%q uid=%s\n' \
        "$hook" "${1:-}" "${TRIM_APP_STATUS:-}" "${TRIM_APPVER:-}" "${TRIM_OLD_APPVER:-}" "$(id -u)"
    for key in TRIM_PKGVAR TRIM_PKGETC TRIM_PKGHOME TRIM_TEMP_UPGRADE_FOLDER; do
        dir=${!key:-}
        data=absent
        case "$dir" in
            /*)
                if [[ -d $dir ]]; then
                    data=missing
                    if [[ -f $dir/.gsm-fnos-lifecycle-probe-marker ]]; then
                        data=present
                    fi
                    if [[ $hook == install_callback && $key != TRIM_TEMP_UPGRADE_FOLDER && -w $dir ]]; then
                        printf '%s\n' "$key" > "$dir/.gsm-fnos-lifecycle-probe-marker"
                    fi
                fi
                ;;
        esac
        printf '%s=%q marker=%s\n' "$key" "$dir" "$data"
    done
} > "$log"
chmod 0644 -- "$log"
EOF
        } > "$stage/cmd/$hook"
        chmod 0755 -- "$stage/cmd/$hook"
    done
    (cd -- "$stage"; "$fnpack" build --cert "$cert" --key "$key")
    mv -- "$stage/$name.fpk" "$out/$name-$version-x86.fpk"
done
(cd -- "$out"; sha256sum ./*.fpk > SHA256SUMS.txt)
printf '制品：%s\n日志：%s\n' "$out" "$logdir"
