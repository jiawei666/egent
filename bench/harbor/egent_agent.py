"""Harbor 适配器：在 Terminal-Bench 的任务容器里运行 egent。

Harbor 的「installed agent」约定是：先把 Agent 装进任务容器，再在容器里用
无头模式跑一次任务，最后交给任务自带的 verifier 判定。egent 自带 bash 与文件
工具，工作区就是容器的任务目录，因此适配器只做三件事：

1. 把预编译的 Linux 二进制上传进容器；
2. 注入模型与运行参数（凭据从宿主机环境读取，不写进镜像）；
3. 用 ``egent -p -v "<instruction>"`` 跑一轮，正文与工具调用分别走 stdout 与
   stderr，Harbor 自行收集日志。

运行方式（在仓库根目录）::

    export EGENT_LLM_API_KEY=...
    harbor run -d 'terminal-bench@2.0' -t <task> \
        --agent-import-path bench.harbor.egent_agent:EgentAgent \
        -m deepseek-v4.1-flash -n 1
"""

from __future__ import annotations

import os
import shlex
from pathlib import Path

from harbor.agents.installed.base import BaseInstalledAgent
from harbor.environments.base import BaseEnvironment
from harbor.models.agent.context import AgentContext

# 容器内安装 egent 二进制的路径。
BINARY_PATH = "/usr/local/bin/egent"

# Terminal-Bench 的任务目录，也是 egent 的工作目录默认值。
DEFAULT_WORKDIR = "/app"

# 容器内指向宿主机的模型网关。网关必须监听 0.0.0.0（而非仅 127.0.0.1），
# 否则容器里的 host.docker.internal 连不上。
DEFAULT_BASE_URL = "http://host.docker.internal:3425/v1"

# ARCHIVE_SCRIPT 在轮次结束后保存现场：工作区打包 + egent 自身日志。
#
# 目的有两个：一是 harbor 的 `job regrade` 需要 agent 的产物才能只重跑验证器，
# 二是复盘时能看到 agent 逐步骤的工具调用轨迹（此前只有验证器的判决书，
# 没有现场，24 道验证器故障的题只能整题重跑）。
ARCHIVE_SCRIPT = r"""set +e
mkdir -p /logs/artifacts /logs/agent 2>/dev/null
workdir="${EGENT_WORKDIR:-/app}"
if [ -d "$workdir" ]; then
  tar czf /logs/artifacts/workspace.tgz \
    --exclude=node_modules --exclude=.venv --exclude=__pycache__ \
    --exclude=target/debug --exclude=target/release \
    -C "$workdir" . 2>/dev/null
fi
[ -f /tmp/egent.log ] && cp /tmp/egent.log /logs/agent/egent.log 2>/dev/null
exit 0
"""


# MIRROR_SCRIPT 把容器内的 apt 与 pip 下载源切到国内镜像。
#
# 不改题目、不改文件布局，只换下载地址：默认的 archive.ubuntu.com 在容器里
# 单请求要 2 秒以上，换成阿里云后是 0.1 秒级；pytest/uv 等判定工具也要装包，
# 这一步同时降低了验证器超时的概率。代价是装到的包版本可能与默认源有细微差异，
# 跑正式数字时需要在口径里注明。
MIRROR_SCRIPT = r"""set -e
for file in /etc/apt/sources.list.d/ubuntu.sources /etc/apt/sources.list; do
  if [ -f "$file" ]; then
    sed -i -e 's|//archive.ubuntu.com|//mirrors.aliyun.com|g' \
           -e 's|//security.ubuntu.com|//mirrors.aliyun.com|g' \
           -e 's|//ports.ubuntu.com|//mirrors.aliyun.com|g' \
           -e 's|//deb.debian.org|//mirrors.aliyun.com|g' "$file"
  fi
done
printf '[global]\nindex-url = https://pypi.tuna.tsinghua.edu.cn/simple\n' > /etc/pip.conf
# 题目自带的 tests/test.sh 会用 uv 跑 pytest，而它从 releases.astral.sh 下载
# 在国内容器里常常 SSL 失败（实测 13 道题因此被判 0 分）。这里预装 uv 并放好
# PATH，验证器就不必再联网下载。
if ! command -v uvx >/dev/null 2>&1; then
  if ! command -v python3 >/dev/null 2>&1 || ! python3 -m pip --version >/dev/null 2>&1; then
    apt-get update -qq >/dev/null 2>&1 || true
    apt-get install -y --no-install-recommends python3 python3-pip >/dev/null 2>&1 || true
  fi
  python3 -m pip install --quiet --no-cache-dir --break-system-packages \
    --index-url https://pypi.tuna.tsinghua.edu.cn/simple uv >/dev/null 2>&1 || true
  uvbin="$(command -v uv 2>/dev/null || true)"
  if [ -n "$uvbin" ]; then
    cp "$uvbin" /usr/local/bin/uv 2>/dev/null || true
    ln -sf /usr/local/bin/uv /usr/local/bin/uvx 2>/dev/null || true
  fi
fi
mkdir -p /root/.local/bin 2>/dev/null || true
printf 'export PATH="$HOME/.local/bin:$PATH"\n' > /root/.local/bin/env 2>/dev/null || true
"""


class EgentAgent(BaseInstalledAgent):
    """把 egent 的 ``-p`` 一次性执行接进 Harbor。"""

    @staticmethod
    def name() -> str:
        """返回 Harbor 里使用的 Agent 名称。"""
        return "egent"

    def binary_path(self) -> Path:
        """返回宿主机上待上传的 Linux 二进制路径。

        优先取 ``EGENT_BENCH_BINARY``；否则用 ``bench/harbor/build.sh`` 的默认
        产物名，按当前 CPU 架构选择。
        """
        override = os.environ.get("EGENT_BENCH_BINARY")
        if override:
            return Path(override).expanduser().resolve()
        arch = os.environ.get("EGENT_BENCH_ARCH") or ("arm64" if os.uname().machine == "arm64" else "amd64")
        repo_root = Path(__file__).resolve().parents[2]
        return repo_root / "bench" / "bin" / f"egent-linux-{arch}"

    def agent_env(self) -> dict[str, str]:
        """构造容器内 egent 需要的环境变量。

        凭据只从宿主机环境读取，避免写进镜像或任务文件；容器内统一写到
        ``/tmp``，不留状态在任务目录里。
        """
        api_key = os.environ.get("EGENT_LLM_API_KEY", "").strip()
        if not api_key:
            raise RuntimeError(
                "缺少 EGENT_LLM_API_KEY：适配器会把它注进容器内的 egent"
            )
        model = (
            os.environ.get("EGENT_BENCH_MODEL")
            or os.environ.get("EGENT_LLM_MODEL")
            or self.model_name
            or ""
        )
        # Harbor 的 -m 可能带提供商前缀（如 openai/xxx），egent 只认模型 ID。
        if "/" in model and model.split("/", 1)[0] in {"openai", "anthropic"}:
            model = model.split("/", 1)[1]
        if not model:
            raise RuntimeError("缺少模型名：用 harbor 的 -m 或 EGENT_BENCH_MODEL 指定")

        return {
            "EGENT_LLM_PROVIDER": os.environ.get("EGENT_BENCH_PROVIDER", "openai"),
            "EGENT_LLM_BASE_URL": os.environ.get("EGENT_BENCH_BASE_URL", DEFAULT_BASE_URL),
            "EGENT_LLM_API_KEY": api_key,
            "EGENT_LLM_MODEL": model,
            "EGENT_WORKDIR": os.environ.get("EGENT_BENCH_WORKDIR", DEFAULT_WORKDIR),
            "EGENT_SQLITE_PATH": "/tmp/egent.db",
            "EGENT_LOG_PATH": "/tmp/egent.log",
            # 容器里没有 MCP 配置，显式指到空文件避免回落到用户目录。
            "EGENT_MCP_CONFIG": "/tmp/egent-mcp.json",
            # 评测默认不联网搜索：要联网的题目自己带工具，不依赖模型侧搜索。
            "EGENT_WEB_SEARCH_ENABLED": os.environ.get("EGENT_BENCH_WEB_SEARCH", "false"),
        }

    async def install(self, environment: BaseEnvironment) -> None:
        """把预编译的 egent 二进制上传进容器并确认可执行。"""
        await self.exec_as_root(environment, command=MIRROR_SCRIPT)
        binary = self.binary_path()
        if not binary.is_file():
            raise FileNotFoundError(
                f"找不到 egent 二进制 {binary}；先运行 bench/harbor/build.sh"
            )
        await environment.upload_file(binary, BINARY_PATH)
        await self.exec_as_agent(
            environment,
            command=f"chmod 0755 {shlex.quote(BINARY_PATH)} && {BINARY_PATH} --version",
        )

    async def run(
        self,
        instruction: str,
        environment: BaseEnvironment,
        context: AgentContext,
    ) -> None:
        """在任务目录里跑一轮 egent。

        退出码保留 egent 的约定（0 完成、1 失败、2 用法错误、130 中断），
        Harbor 按非零退出记录这次 agent 运行的结局；任务是否通过由 verifier
        单独判定。
        """
        env = self.agent_env()
        # 原样传递指令（含换行），只做 shell 转义。
        command = f"{BINARY_PATH} -p -v {shlex.quote(instruction)}"
        # exec_as_agent 在非零退出时会抛异常，归档必须放在 finally 里，
        # 否则「agent 失败」这种最需要复盘的情况反而没有现场。
        try:
            await self.exec_as_agent(
                environment,
                command=command,
                env=env,
                cwd=env["EGENT_WORKDIR"],
            )
        finally:
            await self.exec_as_root(environment, command=ARCHIVE_SCRIPT)
