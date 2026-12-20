# アーキテクチャ

## 1. コード構成

| パス | 内容 |
|---|---|
| `cmd/server/main.go` | エントリポイント。設定読み込み、DBを開く、HTTPサーバー起動 |
| `internal/config/` | 環境変数からの設定読み込み |
| `internal/store/` | SQLiteを開く処理 |
| `internal/handler/` | ルーティングと静的ファイル配信 |
| `web/embed.go` | `web/static` をバイナリに埋め込む |
| `web/static/` | `index.html` / `style.css` / `app.js` |

## 2. エンドポイント

| パス | 内容 |
|---|---|
| `GET /` ほか | 埋め込んだ静的ファイルを返す(`/` は `index.html`) |

APIはまだ無い。

## 3. 画面

雛形の1画面のみ(タイトルと説明文を表示する)。

## 4. 設計判断

### 待ち受け
`:8080` で待ち受ける。リバースプロキシ(Caddy)から `http://<ホスト名>.local` の形のサブドメインでつなぐ前提。

### データフォルダ
環境変数 `SHUSENDO_DATA_DIR` で指定する。未指定なら `/data`。起動時にSQLiteのDBファイル `shusendo2.db` を開き、無ければ作る。テーブルはまだ無い。

### SQLiteドライバ
`modernc.org/sqlite` を使う。CGO不要で静的バイナリ1つにできるため。

### フロントエンド
素のHTML/CSS/JavaScriptのSPA。`embed` でバイナリに埋め込む。

### コンテナ
マルチステージビルドで、`scratch` にバイナリだけを入れる。
