<p align="center">
  <img src="docs/assets/logo.svg" alt="egent" width="480">
</p>

[English](README.md) · [简体中文](README.zh-CN.md) · 日本語

**Go で書かれた軽量なコーディングエージェント。**

ReAct ループを核に、バイナリサイズとメモリ使用量を小さく抑えています。

ドメインのインターフェースにのみ依存するため、フレームワークとしても再利用できます。

[![ci](https://github.com/jiawei666/egent/actions/workflows/ci.yml/badge.svg)](https://github.com/jiawei666/egent/actions/workflows/ci.yml)
[![npm](https://img.shields.io/npm/v/@jiawei666/egent)](https://www.npmjs.com/package/@jiawei666/egent)
[![go](https://img.shields.io/github/go-mod/go-version/jiawei666/egent)](go.mod)
[![license](https://img.shields.io/badge/license-MIT-6B50FF)](LICENSE)

## サイズとメモリ

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/size-memory.dark.svg">
  <img alt="Codex CLI と Claude Code とのアイドルメモリ・インストールサイズ比較" src="docs/assets/size-memory.svg">
</picture>

リリースバイナリ 62 MB、実ターンのピークメモリ 63 MB、ウォームスタート 140 ms。7 並列でも合計約 300 MB です。

## 機能

| 機能 | 内容 |
| --- | --- |
| ReAct ループ | ターン → ステップ → モデル呼び出しとツール実行。`read`、`grep`、`bash`、`edit`、`write` を内蔵 |
| Skills | `.agents/skills`、本文は必要時に読み込み |
| MCP | stdio と streamable HTTP |
| マルチエージェント | `subagent`、`send_message`、`close_subagent` |
| セッション | 追記専用の SQLite ログ + 自動圧縮 |
| モデル | OpenAI Responses、Anthropic Messages |
| エントリポイント | TUI、または `egent -p "..."` |
| トレーシング | OTLP → Langfuse |

## クイックスタート

```sh
npm install -g @jiawei666/egent
egent
```

初回実行時に `~/.egent/config.json` が生成されます。`llm.api_key` を設定してから再起動してください。

ソースからビルドする場合:

```sh
git clone https://github.com/jiawei666/egent.git && cd egent
cp .env.example .env   # EGENT_LLM_PROVIDER と EGENT_LLM_API_KEY を設定
go run .
```

Go 1.24+、モデルのエンドポイント、`bash` が必要です。

## 設定

よく使う環境変数:

| 変数 | 説明 |
| --- | --- |
| `EGENT_LLM_PROVIDER` | `openai` または `anthropic` |
| `EGENT_LLM_API_KEY` | 選択したプロバイダーの認証情報 |
| `EGENT_LLM_MODEL` | 空なら利用可能なモデル一覧から自動選択。実行中は `/model` で切り替え |
| `EGENT_WORKDIR` | ツールのデフォルト作業ディレクトリ |
| `EGENT_SQLITE_PATH` / `EGENT_LOG_PATH` | セッション DB とログのパス。既定は `~/.egent/` 配下 |

全項目は [`.env.example`](.env.example) を参照。MCP サーバーは `~/.egent/mcp.json` に書きます:

```json
{
  "servers": {
    "filesystem": {"command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "."]}
  }
}
```

## アーキテクチャ

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture.dark.svg">
  <img alt="ターミナルとヘッドレスクライアントがデータディレクトリごとに 1 つのカーネルを共有する" src="docs/assets/architecture.svg">
</picture>

`main.go` がエントリポイントを振り分けます。`egent serve` は `kernel/`、`egent -p` は `entry/cli`、対話画面は `entry/tui` が担当します。どちらのクライアントも `entry/client/` を使い、共有カーネルを検出するか `egent serve` を起動します。

- `kernel` がサービスを組み立て、`server/` が `proto/egent/v2` で定義された Connect サービスを実装します。
- `application/` が実行、ミドルウェア、永続化を調整します。カーネルには[2 つのコアサブドメイン](docs/adr/0007-agent-conversation.md)があります。`domain/agent/` がセッション、ターン、協調、モデルリクエスト、ツールを担当し、履歴、予算、圧縮には `domain/conversation/` を使います。`infrastructure/` が SQLite、モデルプロバイダー、ツール、MCP、トレーシングなどの実装を提供します。

## フレームワークとして使う、教材として読む

- **再利用**: `entry/cli/run.go` に倣って新しいクライアントを作り、共有カーネルに接続します。
- レイヤーとインターフェースの帰属は [`docs/architecture.md`](docs/architecture.md) を参照してください。
- **パフォーマンス**: 実測値は [`docs/resource-usage.md`](docs/resource-usage.md) にあります。

## 開発

```sh
CGO_ENABLED=0 go build ./...
go vet ./...
gofmt -l .
```

## ドキュメント

- [`docs/architecture.md`](docs/architecture.md): カーネルの現在の全体構成。
- [`GLOSSARY.md`](GLOSSARY.md): コード、ドキュメント、テストで共有するユビキタス言語。
- [`docs/resource-usage.md`](docs/resource-usage.md): マルチプロセスと長セッションの実測。
- [`AGENTS.md`](AGENTS.md): ディレクトリの責務と納品ルール。

## ライセンス

MIT、[`LICENSE`](LICENSE) を参照してください。
