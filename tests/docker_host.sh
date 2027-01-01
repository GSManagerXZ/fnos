#!/bin/bash
# 隔离 Engine 的 host 网络必须位于单独的网络命名空间，不能运行在在役 Engine 上。
set -Eeuo pipefail
root=$(realpath -e -- "${1:?请提供隔离测试目录}")
[[ $EUID == 0 && ${DOCKER_HOST:-} == "unix://$root/engine.sock" ]]
if [[ -z ${FIXTURE_NETWORK:-} ]]; then
    [[ $(readlink /proc/self/ns/net) != "${ORIGINAL_NET:?}" && $(readlink /proc/1/ns/net) == "$(readlink /proc/self/ns/net)" ]]
else
    [[ -n ${FIXTURE_IMAGE:-} && $FIXTURE_NETWORK =~ ^[a-f0-9]{64}$ ]]
    docker inspect "$FIXTURE_NETWORK" | jq -e '.[0].HostConfig.NetworkMode == "none"' >/dev/null
fi
export TRIM_APPDEST="$root/target" TRIM_PKGETC="$root/etc" TRIM_SERVICE_PORT=2080
compose=(docker compose -f "$TRIM_APPDEST/docker/docker-compose.yaml" -p gsm-fnos-fixture)
"${compose[@]}" config --format json | jq -e '.services.gsmanager | .network_mode == "host" and (.ports == null) and (.volumes | length == 5)' >/dev/null
if [[ -n ${FIXTURE_IMAGE:-} ]]; then
    # 对照镜像只用于验证包装接线，不充作签名包指定的实际镜像。
    printf 'services:\n  gsmanager:\n    image: "%s"\n' "$FIXTURE_IMAGE" > "$root/fixture.override.yaml"
    if [[ -n ${FIXTURE_NETWORK:-} ]]; then printf '    network_mode: "container:%s"\n' "$FIXTURE_NETWORK" >> "$root/fixture.override.yaml"; fi
    compose+=(-f "$root/fixture.override.yaml")
fi
cleanup() { "${compose[@]}" down --timeout 25 >/dev/null 2>&1 || :; }
trap cleanup EXIT
trap 'printf "隔离 Docker 回归失败，脚本行号：%s\n" "$LINENO" >&2' ERR
gateway=$(id -u www-data)
group=$(id -g www-data)
printf '%s\n' "$gateway" > "$TRIM_PKGETC/gsmanager-gateway"
chmod 0644 -- "$TRIM_PKGETC/gsmanager-gateway"
in_network=()
network_mode=host
if [[ -n ${FIXTURE_NETWORK:-} ]]; then
    other_pid=$(docker inspect "$FIXTURE_NETWORK" --format '{{.State.Pid}}')
    [[ $other_pid =~ ^[1-9][0-9]*$ && $(readlink "/proc/$other_pid/ns/net") != "$(readlink /proc/self/ns/net)" ]]
    in_network=(nsenter --target "$other_pid" --net)
    network_mode=container:$FIXTURE_NETWORK
fi
endpoint=http://localhost/app/GSManager/setup
health=http://127.0.0.1:2080/api/v1/health
cd -- "$TRIM_APPDEST"
request=(curl --noproxy '*' -sS --max-time 15 --unix-socket ./setup.sock -H 'X-Trim-Userid: 1000' -H 'X-Trim-Isadmin: true' "$endpoint")
web() { setpriv --reuid="$gateway" --regid="$group" --clear-groups "${request[@]}" "$@"; }
ready() {
    local i
    for i in $(seq 1 100); do
        if "${in_network[@]}" curl -fsS "$health" 2>/dev/null | jq -e '.status == "ready" and .webReady' >/dev/null && [[ -S $TRIM_APPDEST/setup.sock ]]; then return 0; fi
        sleep 1
    done
    "${compose[@]}" logs --tail=80 >&2
    return 1
}
fail_curl() { if "$@" >/dev/null 2>&1; then printf '%s\n' '意外访问了失败用例的入口。' >&2; exit 1; fi; }

"${compose[@]}" up -d --pull never
ready
id=$("${compose[@]}" ps -q gsmanager)
docker inspect "$id" | jq -e --arg mode "$network_mode" '.[0] | .HostConfig.NetworkMode == $mode and (.HostConfig.PortBindings | length == 0) and (.HostConfig.Privileged | not) and ([.Mounts[] | select(.Type == "volume") | .Destination] | sort == ["/data","/var/lib/gsm-node","/var/lib/gsm-panel"])' >/dev/null
[[ $(docker exec "$id" stat -c '%u:%a' /etc/gsm /etc/gsm/file-manager /run/gsm-file-manager /var/lib/gsm-node/container-files) == $'0:755\n0:755\n0:755\n0:755' ]]
"${in_network[@]}" ss -Hltn | grep '127\.0\.0\.1:4941 ' >/dev/null
fail_curl setpriv --reuid=65534 --regid=65534 --clear-groups "${request[@]}" --fail
normal=(curl --noproxy '*' -fsS --unix-socket ./setup.sock -H 'X-Trim-Userid: 1001' -H 'X-Trim-Isadmin: false' "$endpoint")
fail_curl setpriv --reuid="$gateway" --regid="$group" --clear-groups "${normal[@]}"
csrf=$(web --fail | sed -nE 's/.*name="csrf" value="([0-9a-f]{64})".*/\1/p')
[[ $csrf =~ ^[0-9a-f]{64}$ ]]
password=$(openssl rand -hex 18)
status=$(printf 'csrf=%s&username=fnos-fixture&password=%s&confirm=%s' "$csrf" "$password" "$password" |
    web --data @- --output /dev/null --write-out '%{http_code}')
[[ $status == 303 ]]
"${in_network[@]}" curl -fsS "$health" | jq -e '.initialized == true' >/dev/null
page=$(web --fail)
[[ $page == *'/open.js'* && $page == *'id="enter-panel"'* && $page != *'id="password"'* ]]
printf '{"username":"fnos-fixture","password":"%s"}' "$password" |
    "${in_network[@]}" curl -fsS -H 'Origin: http://127.0.0.1:2080' -H 'Content-Type: application/json' --data-binary @- http://127.0.0.1:2080/api/v1/auth/login >/dev/null
before=$(docker exec "$id" setpriv --reuid=18601 --regid=18610 --clear-groups /opt/gsm/gsm-agent --state /var/lib/gsm-node/state health | jq -er .nodeId)
docker exec --user 18602:18610 "$id" sh -c 'printf host-network-fixture > /data/fnos-fixture'
"${compose[@]}" down --timeout 25
[[ ! -S $TRIM_APPDEST/setup.sock ]]
"${compose[@]}" up -d --pull never
ready
id=$("${compose[@]}" ps -q gsmanager)
after=$(docker exec "$id" setpriv --reuid=18601 --regid=18610 --clear-groups /opt/gsm/gsm-agent --state /var/lib/gsm-node/state health | jq -er .nodeId)
[[ $after == "$before" && $(docker exec --user 18602:18610 "$id" cat /data/fnos-fixture) == host-network-fixture ]]
"${in_network[@]}" curl -fsS "$health" | jq -e '.initialized == true' >/dev/null
printf '%s\n' "网络模式 $network_mode：网关首次设置、非网关/非管理员拒绝、节点身份、卷重建与服务退出通过。"
