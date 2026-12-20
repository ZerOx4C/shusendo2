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
