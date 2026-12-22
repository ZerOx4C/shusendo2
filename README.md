# shusendo2

家庭内LAN限定・個人利用の家計簿Webアプリ。Dockerで動かすPCに常駐させる。

## ビルド

```sh
docker build -t shusendo2 .
go build ./...   # Goだけで確認する場合
```

## 開発起動

```sh
make run
```

`http://localhost:8085/` を開く。`data/` にDBファイルができる。Ctrl+Cで止める。`make` でターゲット一覧を表示する。

## デプロイ

1. Dockerでイメージをビルドする。
2. コンテナの8080番は公開せず、リバースプロキシ(Caddy)経由で `http://<ホスト名>.local` の形のサブドメインからつなぐ。
3. `/data` にボリュームをマウントして、DBを永続化する。

```sh
docker run -d --restart unless-stopped -v shusendo2-data:/data shusendo2
```

## 環境変数

| 名前 | 内容 |
|---|---|
| `SHUSENDO_DATA_DIR` | DBファイルを置くフォルダ。既定は `/data` |
| `SHUSENDO_OLLAMA_URL` | レシート読み取りに使うOllamaの接続先(例: `http://192.168.1.10:11434`)。未設定ならレシート読み取りは使えない |
| `SHUSENDO_OLLAMA_MODEL` | レシート読み取りに使うOllamaのモデル名(例: `qwen2.5vl:7b`)。未設定ならレシート読み取りは使えない |

## Ollamaの用意(レシート読み取り)

1. LAN内のPCにOllamaを入れ、画像入力に対応したモデルを取得する(例: `ollama pull qwen2.5vl:7b`)。
2. コンテナから届くよう、Ollamaを `OLLAMA_HOST=0.0.0.0` で待ち受けさせる(同じPCなら接続先は `http://host.docker.internal:11434` も使える。Linuxでは `--add-host=host.docker.internal:host-gateway` を付ける)。
3. 環境変数を付けて起動する。

```sh
docker run -d --restart unless-stopped -v shusendo2-data:/data \
  -e SHUSENDO_OLLAMA_URL=http://192.168.1.10:11434 -e SHUSENDO_OLLAMA_MODEL=qwen2.5vl:7b shusendo2
```

読み取りはモデルとPCの性能によって1枚に数十秒〜数分かかる。
