#!/usr/bin/env bash
# 采样 egent 进程的内存与 CPU 占用，用于评估多进程长任务时的资源基线。
#
# 用法：scripts/resource-probe.sh [-i 秒] [-d 秒] [-n 名称] [-c] [-o 文件.csv]
#   -i, --interval  采样间隔秒数，默认 2
#   -d, --duration  采样总时长秒数，默认 0 表示采到 ctrl+c
#   -n, --name      按可执行文件名匹配进程，默认 egent
#   -c, --children  连同匹配进程的子进程一起统计（MCP stdio 服务器等）
#   -o, --csv       把每次采样的原始数据写成 CSV（列：epoch,pid,rss_kb,cpu_pct）
set -euo pipefail

interval=2
duration=0
name=egent
children=0
csv_path=''

# usage 打印本脚本头部注释中的用法说明。
usage() {
  sed -n '2,9p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -i|--interval) interval="${2:-}"; shift 2 ;;
    -d|--duration) duration="${2:-}"; shift 2 ;;
    -n|--name) name="${2:-}"; shift 2 ;;
    -c|--children) children=1; shift ;;
    -o|--csv) csv_path="${2:-}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数：$1" >&2; usage >&2; exit 2 ;;
  esac
done

if ! [[ "$interval" =~ ^[0-9]+$ ]] || (( interval < 1 )); then
  echo "采样间隔必须是正整数秒" >&2
  exit 2
fi
if ! [[ "$duration" =~ ^[0-9]+$ ]]; then
  echo "采样时长必须是非负整数秒" >&2
  exit 2
fi

tmp="$(mktemp -t egent-probe)"
prev_file="$(mktemp -t egent-probe-prev)"
cur_file="$(mktemp -t egent-probe-cur)"
next_prev="$(mktemp -t egent-probe-next)"
sample_rows_file="$(mktemp -t egent-probe-rows)"

# cleanup 删除本次运行的临时文件。
cleanup() {
  rm -f "$tmp" "$prev_file" "$cur_file" "$next_prev" "$sample_rows_file"
}

# secs 把 ps 的累计 CPU 时间（SS.ss、MM:SS.ss、HH:MM:SS.ss、D-HH:MM:SS.ss）换算成秒。
#
# 由 awk 脚本共享的实现见各 awk 块中的同名函数。
read -r -d '' PS_TO_SECONDS <<'AWK' || true
function secs(t,   d, f, n, s, i) {
  d = 0
  if (index(t, "-") > 0) {
    split(t, f, "-")
    d = f[1] + 0
    t = f[2]
  }
  n = split(t, a, ":")
  s = 0
  for (i = 1; i <= n; i++) s = s * 60 + a[i]
  return d * 86400 + s
}
AWK

# sample_procs 输出当前匹配进程的「pid rss_kb 累计CPU秒」三列。
sample_procs() {
  ps -axo pid=,ppid=,rss=,time=,comm= | LC_ALL=C awk -v want="$name" -v with_children="$children" "
    function base(path,   a, n) { n = split(path, a, \"/\"); return a[n] }
    $PS_TO_SECONDS
    {
      cmd = \$5
      for (i = 6; i <= NF; i++) cmd = cmd \" \" \$i
      pp[\$1] = \$2
      rss[\$1] = \$3
      cpu[\$1] = secs(\$4)
      if (base(cmd) == want) sel[\$1] = 1
    }
    END {
      if (with_children) {
        changed = 1
        while (changed) {
          changed = 0
          for (p in pp) {
            if (!(p in sel) && (pp[p] in sel)) { sel[p] = 1; changed = 1 }
          }
        }
      }
      for (p in sel) printf \"%s %s %.2f\n\", p, rss[p], cpu[p]
    }"
}

# print_summary 依据已经落盘的采样数据输出汇总统计。
print_summary() {
  if [[ ! -s "$tmp" ]]; then
    echo "== 汇总：没有采集到匹配 \"$name\" 的进程 =="
    return
  fi

  local pid_rows samples
  pid_rows="$(mktemp -t egent-probe-pids)"
  samples="$(cut -d, -f1 "$tmp" | sort -u | wc -l | tr -d ' ')"
  echo "== 汇总（匹配 \"$name\"，采样间隔 ${interval}s，共 ${samples} 次采样，整机 $(sysctl -n hw.ncpu) 核）=="

  LC_ALL=C awk -F, -v ncpu="$(sysctl -n hw.ncpu)" -v rows="$pid_rows" '
    {
      ts = $1
      if (!(ts in seen)) { seen[ts] = 1; nts++ }
      total_rss[ts] += $3
      if ($4 != "") { cpu_seen[ts] = 1; total_cpu[ts] += $4 }

      p = $2
      if (!(p in pseen)) { pseen[p] = 1; npid++ }
      sp_rss[p] += $3
      sp_n[p]++
      if ($3 > sp_max_rss[p]) sp_max_rss[p] = $3
      if ($4 != "") {
        sp_cpu[p] += $4
        sp_cpu_n[p]++
        if ($4 > sp_max_cpu[p]) sp_max_cpu[p] = $4
      }
    }
    END {
      for (ts in seen) {
        if (total_rss[ts] > peak_rss) peak_rss = total_rss[ts]
        if (total_rss[ts] < low_rss || low_rss == 0) low_rss = total_rss[ts]
        sum_rss += total_rss[ts]
        if (total_cpu[ts] > peak_cpu) peak_cpu = total_cpu[ts]
        if (ts in cpu_seen) { cpu_nts++; sum_cpu += total_cpu[ts] }
      }
      printf "进程数：%d（各进程都至少出现过一次）\n", npid
      printf "合计 RSS：均值 %.1f MB，最低 %.1f MB，峰值 %.1f MB\n",
        sum_rss / nts / 1024, low_rss / 1024, peak_rss / 1024
      printf "合计 CPU：均值 %.1f%%，峰值 %.1f%%（占整机 %.1f%% / %.1f%%）\n",
        (cpu_nts ? sum_cpu / cpu_nts : 0), peak_cpu,
        (cpu_nts ? sum_cpu / cpu_nts / ncpu : 0), peak_cpu / ncpu
      printf "按进程（峰值 RSS 从大到小）：\n"
      printf "%8s %10s %10s %8s %8s\n", "PID", "峰值RSS", "均值RSS", "峰值CPU", "均值CPU"
      for (p in pseen) {
        printf "%8s %9.1fMB %9.1fMB %7.1f%% %7.1f%%\n", p,
          sp_max_rss[p] / 1024, sp_rss[p] / sp_n[p] / 1024,
          sp_max_cpu[p], (sp_cpu_n[p] ? sp_cpu[p] / sp_cpu_n[p] : 0) > rows
      }
    }' "$tmp"

  # 逐进程明细按峰值 RSS 降序排列，方便找出最占内存的进程。
  sort -k2 -nr "$pid_rows"
  rm -f "$pid_rows"
}

# finish 在 ctrl+c 或到达采样时长后输出汇总并退出。
finish() {
  trap - INT TERM
  if [[ -n "$csv_path" ]]; then
    {
      echo "epoch,pid,rss_kb,cpu_pct"
      cat "$tmp"
    } >"$csv_path"
    echo "原始采样已写入 $csv_path"
  fi
  print_summary
  exit 0
}

trap cleanup EXIT
trap finish INT TERM
printf 'ts 0\n' >"$prev_file"

echo "开始采样：匹配 \"$name\"$([[ $children == 1 ]] && echo ' 及其子进程')，间隔 ${interval}s，$([[ $duration == 0 ]] && echo 'ctrl+c 结束' || echo "持续 ${duration}s")"

start=$(date +%s)
peak_total_rss=0
peak_total_cpu=0
while :; do
  now=$(date +%s)
  sample_procs >"$cur_file"

  LC_ALL=C awk -F' ' -v ts="$now" '
    FNR == NR {
      if ($1 == "ts") { pts = $2; next }
      pcpu[$1] = $3
      next
    }
    {
      delta = ts - pts
      cpu = ""
      if (($1 in pcpu) && delta > 0) {
        d = $3 - pcpu[$1]
        if (d < 0) d = 0
        cpu = sprintf("%.1f", d * 100 / delta)
      }
      printf "%s,%s,%s,%s\n", ts, $1, $2, cpu
    }' "$prev_file" "$cur_file" >"$sample_rows_file"

  if [[ -s "$sample_rows_file" ]]; then
    cat "$sample_rows_file" >>"$tmp"
  fi

  read -r count total_rss total_cpu has_cpu <<<"$(LC_ALL=C awk -F, '
    { n++; rss += $3; if ($4 != "") { cpu += $4; has = 1 } }
    END { printf "%d %d %.1f %d\n", n, rss, cpu, has }' "$sample_rows_file")"

  rss_mb=$(LC_ALL=C awk -v kb="$total_rss" 'BEGIN { printf "%.1f", kb / 1024 }')
  peak_rss_mb=$(LC_ALL=C awk -v a="$peak_total_rss" -v b="$rss_mb" 'BEGIN { print (b > a ? b : a) }')
  peak_total_rss=$peak_rss_mb
  if [[ "$has_cpu" == 1 ]] && LC_ALL=C awk -v a="$total_cpu" -v b="$peak_total_cpu" 'BEGIN { exit !(a > b) }'; then
    peak_total_cpu=$total_cpu
  fi

  if [[ "$count" == 0 ]]; then
    printf '%s  没有匹配的进程\n' "$(date -r "$now" +%H:%M:%S)"
  elif [[ "$has_cpu" == 1 ]]; then
    printf '%s  %d 个进程  合计 RSS %6.1f MB（峰值 %6.1f MB）  合计 CPU %5.0f%%（峰值 %5.0f%%）\n' \
      "$(date -r "$now" +%H:%M:%S)" "$count" "$rss_mb" "$peak_rss_mb" "$total_cpu" "$peak_total_cpu"
  else
    printf '%s  %d 个进程  合计 RSS %6.1f MB（峰值 %6.1f MB）  合计 CPU 首帧-\n' \
      "$(date -r "$now" +%H:%M:%S)" "$count" "$rss_mb" "$peak_rss_mb"
  fi

  # 本轮累计 CPU 时间成为下一轮计算增量的基准。
  { echo "ts $now"; cat "$cur_file"; } >"$next_prev"
  mv "$next_prev" "$prev_file"

  if (( duration > 0 )) && (( now - start + interval >= duration )); then
    sleep "$interval"
    finish
  fi
  sleep "$interval"
done
