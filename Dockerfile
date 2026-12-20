# ビルド段: Go公式イメージでバイナリを作る
FROM golang:1.26 AS build
WORKDIR /src

# 依存だけ先に取得し、ソース変更時もレイヤーキャッシュを効かせる
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# CGO無効の静的バイナリにする(scratchで動かすため)。GOOS/GOARCHは指定せずビルド環境に合わせる
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/shusendo2 ./cmd/server

# 実行段: バイナリだけを入れた最小イメージ
FROM scratch
COPY --from=build /out/shusendo2 /shusendo2

# DBなどの置き場。ホスト側のフォルダをここにマウントする
ENV SHUSENDO_DATA_DIR=/data
EXPOSE 8080
ENTRYPOINT ["/shusendo2"]
