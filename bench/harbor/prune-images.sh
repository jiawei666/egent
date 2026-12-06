#!/usr/bin/env bash
# 评测期间的镜像清道夫：删掉已不再被运行中容器使用、且已经过了宽限期的任务镜像。
#
# Terminal-Bench 每题一个预构建镜像（78MB–1GB），89 题全量要几十 GB，而本机磁盘
# 紧张。harbor 自己不会回收镜像，所以用一个循环在评测旁边清：只处理 alexgshaw/*
# 的任务镜像，正在被容器使用的一律跳过，刚出现不到 GRACE 秒的也跳过，避免和
# harbor 正在拉取/启动的容器抢镜像。
set -uo pipefail

GRACE="${GRACE:-600}"        # 新出现的镜像至少保留 10 分钟
INTERVAL="${INTERVAL:-60}"   # 轮询间隔
STATE="${STATE:-/tmp/egent-image-seen}"

mkdir -p "$STATE"

log() {
	printf '%s %s\n' "$(date '+%H:%M:%S')" "$*"
}

while true; do
	now="$(date +%s)"
	in_use="$(docker ps --format '{{.Image}}' 2>/dev/null)"

	for image in $(docker images --format '{{.Repository}}:{{.Tag}}' --filter 'reference=alexgshaw/*' 2>/dev/null); do
		if printf '%s\n' "$in_use" | grep -qx -- "$image"; then
			continue
		fi

		key="$(printf '%s' "$image" | tr '/:' '__')"
		stamp="$STATE/$key"
		if [[ ! -f "$stamp" ]]; then
			printf '%s' "$now" >"$stamp"
			continue
		fi

		seen="$(cat "$stamp" 2>/dev/null || echo 0)"
		if ((now - seen < GRACE)); then
			continue
		fi

		if docker image rm -f "$image" >/dev/null 2>&1; then
			rm -f "$stamp"
			log "removed $image"
		fi
	done

	sleep "$INTERVAL"
done
