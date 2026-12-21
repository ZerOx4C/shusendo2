# アーキテクチャ

## 1. コード構成

| パス | 内容 |
|---|---|
| `cmd/server/main.go` | エントリポイント。設定読み込み、DBを開く、HTTPサーバー起動 |
| `internal/config/` | 環境変数からの設定読み込み |
| `internal/store/` | SQLiteを開く処理、テーブル作成、取引の取得・追加・更新、分類の取得・置き換え |
| `internal/handler/` | ルーティング、静的ファイル配信、JSON API |
| `web/embed.go` | `web/static` をバイナリに埋め込む |
| `web/static/` | `index.html` / `style.css` / `app.js` |
| `web/static/vendor/tabler-icons/` | 同梱したTabler Icons(Webfont版、バージョンは `VERSION`、MIT) |

## 2. エンドポイント

| パス | 内容 |
|---|---|
| `GET /` ほか | 埋め込んだ静的ファイルを返す(`/` は `index.html`) |
| `GET /api/transactions` | 取引の一覧を表示順(日付の昇順→IDの昇順、日付が空の行は末尾)の配列で返す |
| `POST /api/transactions` | 取引を追加し、採番済みの取引を `201` で返す。本文が空なら空の行を追加する |
| `PUT /api/transactions/{id}` | 取引の全項目を本文の内容で置き換え、更新後の取引を返す。無いIDは `404` |
| `DELETE /api/transactions/{id}` | 取引を削除し、本文なしの `204` を返す。IDが不正なら `400`、無いIDは `404` |
| `GET /api/categories` | 分類の一覧を表示順の配列で返す |
| `PUT /api/categories` | 本文の分類の配列で一覧全体を置き換え、置き換え後の一覧を返す(下記) |

取引のJSONは `{"id":1,"date":"2026-12-20","payee":"","purpose":"","unitPrice":0,"taxRate":0,"quantity":0,"note":"","category":""}` の形。`date` は `YYYY-MM-DD`(未入力は空文字)。`taxRate` は消費税率(%、整数)で、記録と表示のみに使う。総額は返さず、画面側で単価×件数で求める(税率は使わない)。`category` は分類の名前(未設定は空文字)。

分類のJSONは `{"id":1,"name":"食費","description":""}` の形。`PUT /api/categories` の本文は分類設定で決定した一覧全体の配列で、並び順がそのまま表示順になる。

- `id` が0(省略)の分類は新規に追加し、既存の `id` はその分類の更新として扱う。配列に無い既存の分類は削除する。
- 名前を変えた分類は、旧名を使っている取引の `category` を新しい名前に置き換える(入れ替えも可)。削除した分類を使っている取引はそのままにする。分類の置き換えと取引の置換は1つのDBトランザクションで行う。
- 名前は前後の空白を除いて保存する。名前が空、名前の重複、`id` の重複、存在しない `id`、配列でない本文(`null` を含む)は `400` で、何も変えない。空の配列なら全分類を削除する。

同じ用途の取引で最も多い分類は、画面が持つ取引の一覧から求められるため、APIは設けない。

## 3. テーブル

起動時に `CREATE TABLE IF NOT EXISTS` で作る。後から足した列(`tax_rate`、`category`)が古いDBファイルに無ければ、起動時に `ALTER TABLE ... ADD COLUMN` で足す(既存の行は既定値の0・空文字になる)。

### transactions(取引)

| 列 | 型 | 内容 |
|---|---|---|
| `id` | INTEGER PRIMARY KEY AUTOINCREMENT | ID |
| `date` | TEXT NOT NULL DEFAULT '' | 日付(`YYYY-MM-DD`) |
| `payee` | TEXT NOT NULL DEFAULT '' | 取引先 |
| `purpose` | TEXT NOT NULL DEFAULT '' | 用途 |
| `unit_price` | INTEGER NOT NULL DEFAULT 0 | 単価(円) |
| `tax_rate` | INTEGER NOT NULL DEFAULT 0 | 消費税率(%) |
| `quantity` | INTEGER NOT NULL DEFAULT 0 | 件数 |
| `note` | TEXT NOT NULL DEFAULT '' | 備考 |
| `category` | TEXT NOT NULL DEFAULT '' | 分類の名前(`categories.name` の値を文字列で持つ。削除された分類の名前が残ることもある) |

総額は単価×件数で求めるため保存しない。

### categories(分類)

| 列 | 型 | 内容 |
|---|---|---|
| `id` | INTEGER PRIMARY KEY AUTOINCREMENT | ID |
| `name` | TEXT NOT NULL UNIQUE | 名前 |
| `description` | TEXT NOT NULL DEFAULT '' | 説明 |
| `sort_order` | INTEGER NOT NULL DEFAULT 0 | 表示順(昇順) |

## 4. 画面

取引リストの1画面のみ。

- 表の列は 日付、取引先、用途、分類、単価、消費税、件数、総額、備考。消費税は税率(%)を入力する数値欄で、新しい行は0。総額と分類以外は入力欄で、変更時(`change`)に `PUT /api/transactions/{id}` で行全体を保存する。
- どの入力欄もフォーカスすると内容を全選択する(数値欄は生の数値を表示して全選択)。件数欄は、フォーカス中に ↑ で+1、↓ で-1(0未満にはならない)し、総額も更新する。保存はフォーカスが外れたときに行う。
- 総額は単価×件数を画面側で計算し、単価と同じく先頭に「¥」を付けて表示する(例: `¥1,234`)(入力不可、消費税は使わない)。
- 日付欄はテキスト入力で、確定時に `YYYYMMDD`・`YYYY-MM-DD`・`YYYY/MM/DD`(区切り混在・月日1桁可)と、年省略の `MMDD`・`MM-DD`・`MM/DD`(今年)を `YYYY-MM-DD` に直して保存する。解釈できない・実在しない日付は前の値に戻し、空欄は未入力として保存する。左端のカレンダーアイコンのボタンで日付ピッカーも開ける。
- 表の末尾には常に入力欄を持つ空行を1行置く(削除ボタンなし)。空行のどれかに入力を始めると `POST /api/transactions` で取引を作って通常の行にし(以後は PUT で保存)、下に新しい空行を足す。作成済みの行は全欄が空のままフォーカスが行の外へ出ると `DELETE` で消える(行内の欄間の移動は対象外)。各行の右端の削除ボタンは `DELETE /api/transactions/{id}` を呼び、成功すると行を消す。行の背景色は交互に変え、列の間には薄い縦罫線(1px、`#ddd`)だけを表示する(横罫線は使わない)。
- 分類の一覧は起動時に `GET /api/categories` で読み込んで保持する。分類欄は自由入力にせず、フォーカス(またはクリック)すると独自のポップアップメニューをセルの直下に開く(`datalist`・`select` は使わない)。メニューはセル内に絶対配置するので表のスクロールでずれない。項目は先頭の「(なし)」(分類を外す)と定義済みの分類で、分類名の下に説明を薄い文字で出す。クリックまたは ↑↓ と Enter で選ぶと `category` に設定して保存し、メニューを閉じる。フォーカスが外れたときと Esc で閉じる。
- 分類が空の行で用途が変更(change)されたら、ほかの取引のうち用途(前後の空白を除く)が同じもので最も多く使われている分類を割り当てて一緒に保存する。同じ用途の取引が無い、またはどれも分類が空なら何もしない。
- 分類が定義済みの一覧に無い(削除された)行は、値をそのまま表示し、右隣に警告アイコン(`ti ti-alert-circle`)を出す。アイコンの `title` で無効な分類である旨を表示する。
- 分類列ヘッダの見出しの右隣に設定ボタン(`ti ti-tool`)を置き、押すと分類設定の `<dialog>`(モーダル)を開く。ダイアログはタイトル、分類リスト、キャンセル・決定ボタンで構成する。リストの各行は分類名・説明の入力欄と削除ボタン(`ti ti-trash`)で、末尾には常に空行を置き、入力を始めると通常の行にして次の空行を足す。キャンセルは編集内容を捨てて閉じる。決定は名前が空の行を除いた一覧全体(既存の分類は `id` 付き)を `PUT /api/categories` に送り、成功したら閉じて、分類一覧を更新し取引一覧を読み直して表を再描画する(名前変更は新しい名前で表示され、削除した分類の行には警告アイコンが出る)。サーバーがエラーを返したらダイアログを開いたままエラーを表示する。
- 取引先・用途の入力欄には入力候補を出す。列ごとの `<datalist>`(JSで生成)に、読み込んだ取引のその列の値を重複・空文字なしで入れる。入力が確定(change)した値も候補に追加するので、再読み込みは不要。
- 画面上部から行ヘッダーまでは固定し、表の領域(`#scroller`)だけをスクロールさせる(ヘッダーは `position: sticky`)。
- 開いたとき、および行追加時に最下部までスクロールする。表の下には余白(`40vh`)をとる。
- 行の並びはAPIが返した順のままで、編集しても並べ替えない。
- タイトルヘッダーと行ヘッダーの間に、月ピッカー(`<input type="month">`)と前月・翌月ボタン(`ti ti-chevron-left` / `ti ti-chevron-right`)を固定表示する。開いたときは今月。ボタンは年をまたいで送れる。表示するのは `date` が選択月(`YYYY-MM`)の取引と、日付が空の取引で、末尾の空行は常に置く。フィルタは画面側で行い、`GET /api/transactions` は全件を取得して `transactions` に全件を持つ(`guessCategory` と入力候補は全期間が対象)。月を切り替えると表を描き直して最下部までスクロールする。表示中に日付を編集して別の月になった行はその場では消さず、次の描き直し(月の切り替えなど)でフィルタされる。分類設定の決定後の再描画でも選択月は保たれる。

## 5. 設計判断

### 待ち受け
`:8080` で待ち受ける。リバースプロキシ(Caddy)から `http://<ホスト名>.local` の形のサブドメインでつなぐ前提。

### データフォルダ
環境変数 `SHUSENDO_DATA_DIR` で指定する。未指定なら `/data`。起動時にSQLiteのDBファイル `shusendo2.db` を開き、無ければ作る。テーブルは起動時に無ければ作る(「3. テーブル」)。

### SQLiteドライバ
`modernc.org/sqlite` を使う。CGO不要で静的バイナリ1つにできるため。

### フロントエンド
素のHTML/CSS/JavaScriptのSPA。`embed` でバイナリに埋め込む。

### コンテナ
マルチステージビルドで、`scratch` にバイナリだけを入れる。

## アイコン(Tabler Icons)

`@tabler/icons-webfont` を `web/static/vendor/tabler-icons/` に同梱し、`index.html` で `tabler-icons.min.css` を読み込んでいる(CDNは使わない)。`<i class="ti ti-plus"></i>` のように書くと表示される。アイコン名は https://tabler.io/icons を参照。更新するときは新しい版の `dist/tabler-icons.min.css` とCSSが参照する `dist/fonts/*.woff2` を置き換え、`VERSION` を更新する。`.woff2` のMIME型は、Dockerイメージ内で判別できないことがあるため `internal/handler` の `init` で登録している。

### ボタンとポップアップの見た目

`style.css` の `button` が枠付きボタンの基本(灰色の枠・角丸、hover で濃い灰色)。主操作は `.primary`(青)。表・ヘッダー・分類行のアイコンだけのボタンは枠無しで、hover で薄い背景を付ける(削除ボタンは `#b00020` 系で hover が薄い赤)。分類設定ダイアログは角丸で半透明の背景、分類のメニューは角丸・影付き。フォーカスの線は `2px solid #2a6fdb`。
