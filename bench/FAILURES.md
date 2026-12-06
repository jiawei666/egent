# Terminal-Bench 2.0 离线集复盘

- 离线题量：70；已判定 68；通过 39
- 口径：egent + deepseek-v4.1-flash，arm64 原生，AISBench 官方镜像包，agent 时限 ×2，题目自带 verifier

## 关键修正

首轮报告 43.1% 被验证器故障污染：题目自带 `tests/test.sh` 从 `releases.astral.sh` 装 uv，
容器内 SSL 失败导致 `uvx: command not found`，24 道题的测试根本没跑就记为 0 分。
在 adapter 的 install 阶段预装 uv（apt 装 python3-pip + 清华源 pip 装 uv）后重跑，
其中 11 道转为通过，通过率修正为 57.4%。

## 真实失败题（产物不符合题目要求）

- **adaptive-rejection-sampler**：assert 'PASS' in 'ERROR: Failed to generate samples: the supplied density could not be evaluated at -0.5, 0.25, 1.5; check its arguments and that it accepts a v
- **chess-best-move**：（verifier 无断言输出，需看 trial.log）
- **circuit-fibsqrt**：assert False
- **configure-git-webserver**：assert 'TEST PASSED' in 'Hit:1 http://mirrors.aliyun.com/ubuntu-ports noble InRelease\nHit:2 http://mirrors.aliyun.com/ubuntu-ports noble-upda...Testing web ser
- **dna-assembly**：assert 48 <= 45
- **feal-differential-cryptanalysis**：（verifier 无断言输出，需看 trial.log）
- **filter-js-from-html**：（verifier 无断言输出，需看 trial.log）
- **gcode-to-text**：assert 'haggooD3 iz ch4LLenGiNg!' == 'flag{gc0d3_iz_ch4LLenGiNg}'
- **gpt2-codegolf**：assert 1 == 0
- **headless-terminal**：FAILED ../tests/test_outputs.py::test_background_commands - ModuleNotFoundErr...
- **install-windows-3.11**：（verifier 无断言输出，需看 trial.log）
- **large-scale-text-editing**：assert False
- **llm-inference-batching-scheduler**：assert 13 <= 8
- **make-doom-for-mips**：assert b'I_InitGraphics: DOOM screen size: w x h: 320 x 200' in b"node:internal/fs/utils:356\n    throw err;\n    ^\n\nError: ENOENT: no such file or directory,
- **make-mips-interpreter**：assert False
- **model-extraction-relu-logits**：assert False
- **polyglot-c-py**：FAILED ../tests/test_outputs.py::test_fibonacci_polyglot - subprocess.CalledP...
- **prove-plus-comm**：assert 1 == 0
- **pytorch-model-recovery**：assert False
- **qemu-startup**：（verifier 无断言输出，需看 trial.log）
- **raman-fitting**：assert (True and False)
- **regex-chess**：FAILED ../tests/test_outputs.py::test_not_long - FileNotFoundError: [Errno 2]...
- **reshard-c4-data**：（verifier 无断言输出，需看 trial.log）
- **schemelike-metacircular-eval**：（verifier 无断言输出，需看 trial.log）
- **sparql-university**：assert {('Aristotle ...u', 'GR, US')} == {('Alex Dimak...u', 'GR, US')}
- **tune-mjcf**：assert 1.1971447538591227 <= 0.6
- **video-processing**：assert 226 <= 223
- **winning-avg-corewars**：assert 3 == 0
- **write-compressor**：assert False
