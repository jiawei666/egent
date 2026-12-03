# @jiawei666/egent

终端里的 coding agent。egent 在终端中运行 ReAct 循环：模型决定下一步，egent 调用
文件、搜索和命令工具执行真实操作，再把结果送回模型，直到任务完成或被中断。

本 npm 包只包含启动器和各平台的预编译二进制，完整文档见
[GitHub 仓库](https://github.com/jiawei666/egent)。

## 安装

```sh
npm install -g @jiawei666/egent
```

支持 macOS、Linux 与 Windows 的 x64、arm64。Windows 上 `bash` 工具需要
PATH 中存在 `bash`（Git Bash 或 WSL）；其他平台请从源码构建：

```sh
go install github.com/jiawei666/egent@latest
```

## 首次配置

`npm install` 完成后会自动创建 `~/.egent/config.json`（权限 `0600`），并提示需要
填写的字段；已有配置文件不会被覆盖。至少需要填写：

```json
{
  "llm": {
    "model": "gpt-5-codex",
    "api_key": "sk-..."
  }
}
```

然后直接在项目目录运行：

```sh
egent
```

## 配置文件

- 位置：`~/.egent/config.json`（Windows 为 `%USERPROFILE%\.egent\config.json`）。
  安装时自动创建；若安装脚本被跳过，首次运行 `egent` 也会补建，已有文件不会被覆盖。
- 当前目录的 `.env` 含 `EGENT_` 变量时按开发模式处理：只读 `.env` 和进程环境
  变量，不读取也不创建用户配置。
- 其余情况下进程环境变量优先于配置文件。
- 会话数据库和日志默认写入 `~/.egent/egent.db` 与 `~/.egent/log/egent.log`。
- 配置项与对应的环境变量说明见仓库 README 的“配置”章节。

## 常用命令

```sh
egent --version        # 打印版本
egent --help           # 查看用法
egent config init      # 提前生成或重建默认配置（--force 覆盖）
```
