# 開発規約

## 技術スタック(変更不可)

| 項目 | 採用 | 理由 |
|---|---|---|
| バックエンド | Go 1.26 + 標準 `net/http` のみ | 依存を減らし、保守を楽にする |
| DB | SQLite(`modernc.org/sqlite`) | CGO不要で静的バイナリ1つにできる。`mattn/go-sqlite3` は使わない |
| フロントエンド | 素のHTML/CSS/JavaScript(フレームワーク・ビルドツールなし) | ビルド工程を持たない。`embed` でバイナリに埋め込む |

## 方針

- 依頼に無い機能や将来の抽象化を先取りしない
- 認証・HTTPS・CSRF対策など外部公開向けの仕組みは作らない(家庭内LAN限定)
- 外部依存を足す前に標準ライブラリで足りないか検討する

## フロントエンド

- マウスとタッチの両方で使えるようにする
- UIのテキスト選択は style.css で無効化している(`user-select: none`)。入力欄(input / textarea / select / [contenteditable])だけ選択可能に戻す

## コード全般

- コメントは日本語、識別子は英語
- 改行はLF
- 既存ファイルを編集するときは、元の改行コードを変えない。Windowsでは次のように書く
  - Python: 読み書きとも `open(..., newline='')` にする(既定ではLFがCRLFになる)
  - Git Bashの `sed -i`: `-b` を付ける(付けないとCRLFがLFになる)

## 動作確認

- `make run` で `compose.yaml` のアプリとOllama(レシート読み取り用)をビルド・起動し、`http://localhost:8085/` を開く
- ホストの `data/` をコンテナの `/data` にマウントする(DBファイルがここにできる)
- 終わったら Ctrl+C で止める
