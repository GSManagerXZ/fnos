#!/bin/bash
# 在独立网络命名空间检查面板本身的 TCP 监听，不使用在役服务或数据。
set -euo pipefail
panel=$(realpath -e -- "${1:?请提供用于测试的 Linux 面板程序}")
original_net=$(readlink /proc/self/ns/net)
export panel original_net
unshare -Urn bash <<'CHECK'
set -euo pipefail
[[ $(readlink /proc/self/ns/net) != "$original_net" ]]
ip link set lo up
ip addr add 10.99.0.1/24 dev lo
ip -6 addr add fd99::20/64 dev lo nodad
work=$(mktemp -d)
pid=
cleanup() {
    if [[ -n $pid ]]; then kill "$pid" 2>/dev/null || :; wait "$pid" 2>/dev/null || :; fi
    rm -rf -- "$work"
}
trap cleanup EXIT
request() { curl --noproxy '*' -fsS --max-time 2 "http://$1:2080/api/v1/health"; }
export GSM_PANEL_DATA_DIR="$work" GSM_PANEL_SETTINGS= GSM_PANEL_TLS_CERT= GSM_PANEL_TLS_KEY=
for listen in 'tcp4://0.0.0.0:2080' '[::]:2080' 'tcp4://0.0.0.0:2080'; do
    GSM_PANEL_LISTEN="$listen" "$panel" > "$work/startup.log" 2>&1 &
    pid=$!
    for _ in {1..50}; do
        if request 127.0.0.1 > "$work/health.json" 2>/dev/null; then break; fi
        if ! kill -0 "$pid" 2>/dev/null; then break; fi
        sleep 0.2
    done
    if ! jq -e '.status == "ready" and .webReady' "$work/health.json" >/dev/null; then
        printf '%s\n' '面板未就绪，无法核对监听。' >&2
        cat "$work/startup.log" >&2
        exit 1
    fi
    request 10.99.0.1 >/dev/null
    if [[ $listen == tcp4:* ]]; then
        if request '[::1]' >/dev/null 2>&1 || request '[fd99::20]' >/dev/null 2>&1; then
            printf '%s\n' '仅 IPv4 模式意外接受了 IPv6 连接。' >&2
            exit 1
        fi
        [[ -n $(ss -4 -Hltn 'sport = :2080') && -z $(ss -6 -Hltn 'sport = :2080') ]]
    else
        request '[::1]' >/dev/null
        request '[fd99::20]' >/dev/null
        [[ -n $(ss -6 -Hltn 'sport = :2080') ]]
    fi
    printf '实际面板：%s 的 IPv4、IPv6 探测均符合预期。\n' "$listen"
    kill -TERM "$pid"
    wait "$pid"
    pid=
done
CHECK
