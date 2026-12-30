# shusendo2

家庭内で使う、個人利用の家計簿Webアプリ。Dockerで動かすPCに常駐させる。

ログイン機能は無い。インターネットには公開せず、LANかVPNの中からだけつなぐ。

## ビルド

```sh
docker build -t shusendo2 .
go build ./...   # Goだけで確認する場合
```

## 開発起動

```sh
make run
```

`http://localhost:8085/` を開く。`data/` にDBファイルができる。Ctrl+Cで止める。レシート読み取り用のOllamaも一緒に起動し、初回は先にモデル(約6GB)を取得する。OllamaはNVIDIAのGPUを使う(GPUが無いPCでは、`compose.yaml` の `ollama` の `deploy` を消す)。モデルは `make run OLLAMA_MODEL=qwen2.5vl:3b` のように変えられる。`make` でターゲット一覧を表示する。

## デプロイ

1. Dockerでイメージをビルドする。
2. コンテナの8080番は公開せず、リバースプロキシ(Caddy)経由で、アプリ専用のホスト名(例: `http://<ホスト名>.local`)からつなぐ。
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
| `SHUSENDO_OLLAMA_MODEL` | レシート読み取りに使うOllamaのモデル名(例: `qwen2.5vl:7b`)。未設定ならレシート読み取りは使えない |

## Ollamaの用意(レシート読み取り)

`make run` ではOllamaも一緒に起動するので、用意は要らない。デプロイ先では、次のように同じDockerネットワークにOllamaのコンテナを置く。

```sh
docker network create shusendo2-net
docker run -d --name ollama --gpus all --restart unless-stopped --network shusendo2-net -v ollama:/root/.ollama ollama/ollama
docker exec ollama ollama pull qwen2.5vl:7b
docker run -d --restart unless-stopped --network shusendo2-net -v shusendo2-data:/data \
  -e SHUSENDO_OLLAMA_URL=http://ollama:11434 -e SHUSENDO_OLLAMA_MODEL=qwen2.5vl:7b shusendo2
```

モデルは画像入力に対応したものを使う。`qwen2.5vl:7b` はGPUのメモリを約6GB使う。GPUが無ければ `--gpus all` を外せばCPUで動くが、読み取りにかなり時間がかかる。`qwen2.5vl:3b` は軽いが、明細を誤りやすい。

取り込んだレシートは、取引に反映するまでメモリにだけ持つ。再起動すると消えるので、更新する前に「レシート取り込み」の一覧が空か確かめる。
