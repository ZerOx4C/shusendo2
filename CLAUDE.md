# shusendo2

家計簿ツール。家庭内で使う個人利用のWebアプリで、インターネットには公開せず、LANかVPNの中からだけつなぐ。Dockerで動かすPCに常駐させる。機能は小さく区切って1つずつ作る。

## ドキュメントの役割

| ファイル | 役割 | 読むタイミング |
|---|---|---|
| CLAUDE.md | 概要とプロジェクト設定(このファイル) | 最初に必ず |
| docs/architecture.md | コード構成・エンドポイント・画面・設計判断 | コードを変更する前 |
| docs/development.md | 技術スタック・開発規約 | 実装するとき |
| README.md | 人間向けの概要・ビルド・デプロイ手順 | 手順を確認するとき |

## プロジェクト設定

| 項目 | 内容 |
|---|---|
| 設計ドキュメント | docs/architecture.md |
| 開発規約 | docs/development.md |
| 検証コマンド | `go build ./...` / `go vet ./...` / `go test ./...` |
| 動作確認 | `make run` → `http://localhost:8085/` |
