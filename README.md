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

`http://localhost:8085/` を開く。`data/` にDBファイルができる。Ctrl+Cで止める。レシート読み取り用のOllamaも一緒に起動し、初回は先にモデル(約3GB)を取得する。モデルは `make run OLLAMA_MODEL=qwen2.5vl:7b` のように変えられる。`make` でターゲット一覧を表示する。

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
| `SHUSENDO_OPEN_URL` | 起動時のログに出す、ブラウザで開くURL。未設定なら出さない |
| `SHUSENDO_OLLAMA_URL` | レシート読み取りに使うOllamaの接続先(例: `http://ollama:11434`)。未設定ならレシート読み取りは使えない |
| `SHUSENDO_OLLAMA_MODEL` | レシート読み取りに使うOllamaのモデル名(例: `qwen2.5vl:3b`)。未設定ならレシート読み取りは使えない |

## Ollamaの用意(レシート読み取り)

`make run` ではOllamaも一緒に起動するので、用意は要らない。デプロイ先では、次のように同じDockerネットワークにOllamaのコンテナを置く。

```sh
docker network create shusendo2-net
docker run -d --name ollama --restart unless-stopped --network shusendo2-net -v ollama:/root/.ollama ollama/ollama
docker exec ollama ollama pull qwen2.5vl:3b
docker run -d --restart unless-stopped --network shusendo2-net -v shusendo2-data:/data \
  -e SHUSENDO_OLLAMA_URL=http://ollama:11434 -e SHUSENDO_OLLAMA_MODEL=qwen2.5vl:3b shusendo2
```

モデルは画像入力に対応したものを使う。`qwen2.5vl:7b` のような大きいモデルは、メモリを多く使い、時間もかかる。読み取りにかかる時間は、モデルとPCの性能によって変わる。

取り込んだレシートは、取引に反映するまでメモリにだけ持つ。再起動すると消えるので、更新する前に「レシート取り込み」の一覧が空か確かめる。
