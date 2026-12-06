# Terminal-Bench 2.0 完整报告（egent + deepseek-v4.1-flash）

- 数据集：`terminal-bench@2.0`（laude-institute/terminal-bench-2 @ 69671fbaac6d，89 题）
- 结果：**52 通过 / 87 已判定 = 59.8%**
- 未判定：mteb-leaderboard, train-fasttext（train-fasttext 超时按你的要求停止；mteb-leaderboard 卡在 registry.json 拉取）

## 口径

- 镜像：AISBench 官方 aarch64 包（`alexgshaw/*:20251031`），**arm64 原生，无 Rosetta**
- agent 时限 ×2（离线）／×3（联网）；verifier 时限 ×2／×3
- 容器内 apt/pip 走国内源；adapter 预装 uv 供题目自带测试使用
- 并发 3 job × 3；判定用题目自带 verifier，无人工干预

## 分类通过率

| 类别 | 通过/总数 | 通过率 |
| --- | --- | --- |
| software-engineering | 15/26 | 58% |
| system-administration | 5/9 | 56% |
| scientific-computing | 4/8 | 50% |
| security | 7/8 | 88% |
| data-science | 4/7 | 57% |
| debugging | 5/5 | 100% |
| file-operations | 2/5 | 40% |
| mathematics | 2/4 | 50% |
| data-processing | 4/4 | 100% |
| machine-learning | 1/3 | 33% |
| model-training | 1/3 | 33% |
| games | 0/1 | 0% |
| personal-assistant | 1/1 | 100% |
| optimization | 1/1 | 100% |
| data-querying | 0/1 | 0% |
| video-processing | 0/1 | 0% |
