# Massive Medal Pusher Data Server

> **これは公開されている古い版です。いま動いている版とは違います。** ここに書いてあるのは、この repo のコードから確かめられることだけです。

[![CI](https://github.com/pikachu0310/very-big-medal-pusher-data-server/actions/workflows/ci.yml/badge.svg)](https://github.com/pikachu0310/very-big-medal-pusher-data-server/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](./LICENSE)

VRChat のワールド「クソでっけぇプッシャーゲーム」のセーブデータを、ワールドの外のサーバーに残すための API サーバーです（Go / Echo / MariaDB）。

VRChat のワールドを作る人や、Go でサーバーを書いてみたい人が「ワールドのデータを外のサーバーに残すしくみ」を読んで学べるように、しくみと工夫をこの README にまとめています。

## 何をするサーバーか

| すること | エンドポイント（すべて `GET`、根元は `/api`） |
| --- | --- |
| セーブを受け取って残す | `/v4/data?data=…&user_id=…&sig=…` |
| 最新のセーブを返す | `/v4/users/{user_id}/data?sig=…` |
| 保存・読み出しをせず、署名だけ確かめる | `/v4/data/verify`、`/v4/users/{user_id}/data/verify` |
| 自分のセーブの履歴、実績を取った時期を返す | `/v4/users/{user_id}/saves`、`/v4/users/{user_id}/achievements/history` |
| みんなのランキングと統計を返す（署名なし） | `/v4/statistics`、`/v4/achievements/rates`、`/v4/statistics/medals/timeseries`、`/v4/statistics/saves/activity`、`/credit-all-distribution` |
| 生きているか答える | `/ping` |

`/data`、`/v2/…`、`/v3/…` は昔の入口で、いまは何もせず `410 Gone` を返します（[handler_v1.go](internal/handler/handler_v1.go) など）。

細かい引数と返り値は [openapi/openapi.yaml](openapi/openapi.yaml) にあり、サーバーを立ち上げると Swagger UI（`/swagger`）でも読めます。

## しくみ

```mermaid
flowchart LR
    subgraph W["VRChat のワールド"]
        U["Udon#<br/>セーブを JSON にして<br/>Base64URL と署名を付ける"]
    end

    subgraph S["このサーバー（Go / Echo）"]
        direction TB
        H["handler<br/>① user_id を元の名前に戻す<br/>② 署名を確かめる（HMAC-SHA256）"]
        D["domain<br/>③ data を JSON に戻して読む"]
        R["repository<br/>④ 同じセーブか調べる<br/>⑤ 1つのトランザクションで残す"]
        C["キャッシュ<br/>統計を数分〜1時間覚えておく"]
        H --> D --> R
        C --> R
    end

    subgraph DB["MariaDB"]
        T1[("v2_save_data と子テーブル<br/>セーブを毎回1行ずつ積む")]
        T2[("v3_user_latest_save_data<br/>ユーザーごとに最新の1行")]
    end

    U -- "GET /api/v4/data<br/>?data=…&user_id=…&sig=…" --> H
    U -- "GET /api/v4/users/{user_id}/data?sig=…" --> H
    H -. "{ data, sig }<br/>Base64 の JSON と、その署名" .-> U
    U -- "GET /api/v4/statistics など" --> C
    R --> T1
    R --> T2
```

### セーブが届いてから残るまで

1. **届く** — ワールドは `data`（セーブの JSON）、`user_id`（ユーザー名）、`sig`（署名）の3つを URL のクエリに載せて `GET` で送ります。
2. **名前を戻す** — `user_id` は Base64URL で届くので、元の名前に戻します（[encoding.go](internal/handler/encoding.go)）。
3. **確かめる** — 署名を計算し直して、届いた `sig` と比べます。合わなければ `401`（[signature_verify.go](internal/handler/signature_verify.go)）。
4. **読む** — `data` を JSON に戻して、Go の構造体に詰めます。読めなければ `400`（[data_v2.go](internal/domain/data_v2.go)）。
5. **重複を断る** — 同じユーザーの同じ `playtime` のセーブがすでにあれば `409`。
6. **残す** — 1つのトランザクションで、本体を `v2_save_data` に1行、辞書や配列を子テーブルに、最新の値を `v3_user_latest_save_data` に書きます（[data_v3.go](internal/repository/data_v3.go) の `InsertSaveV4`）。

### 返すとき

- **自分のセーブ** — `v2_save_data` からそのユーザーの一番新しい行を取り、子テーブルから辞書と配列を集め直して JSON にします。それを標準の Base64 にした文字列 `data` と、その文字列への署名 `sig` を組にして返します（[handler_v4.go](internal/handler/handler_v4.go) の `GetV4UsersUserIdData`）。
- **ランキングと統計** — 1ユーザー1行の `v3_user_latest_save_data` だけを読みます。結果はメモリに覚えておき、同じ問い合わせが続いても DB に行きません（[handler.go](internal/handler/handler.go)）。

テーブルの中身は [DATABASE.md](DATABASE.md)、テーブルが今の形になるまでの道のりは [internal/migration/](internal/migration/) の SQL を番号順に読むと追えます。

## VRChat のワールドから外へデータを送るときの工夫

この repo が実際にやっていることです。ワールド側（Udon#）のコードはこの repo にはなく、あるのは JSON のキーの一覧 [ClientJsonKeyDefines.cs](ClientJsonKeyDefines.cs) だけです。送る側の手順は、代わりに [examples/client/main.go](examples/client/main.go) で読めます。

### 1. 保存も `GET` で受ける

データを書き込む API は `POST` にするのがふつうですが、このサーバーはセーブの保存も `GET` で受け、中身はすべて URL のクエリに載せます。ワールドから外へ出せるのが「URL を開いて文字列を受け取る」ことだけでも使える形です。

そのかわり、**同じユーザーの同じ `playtime` は二度残しません**（`409` を返す）。同じ URL がもう一度届いても、セーブが二重に積まれることはありません。

### 2. URL に載せるために Base64URL にする

JSON の `{ } "` や、日本語・空白を含むユーザー名は、そのままでは URL に載せにくい文字です。そこで `data` も `user_id` も Base64URL（英数字と `-` `_` だけ）にして送ります。

サーバーは受け取る形を広めにしています。

- `data` は Base64 の4つの書き方（URL 用か標準か、末尾の `=` があるかないか）を順に試し、戻した結果が `{` か `[` で始まれば採用します。どれでもなければ、昔の形（URL エンコードした JSON）として読みます。
- `user_id` は、Base64 として戻せて、もう一度 Base64 にしたら元と同じになるときだけ Base64 とみなします。そうでなければ生の名前として扱います。

### 3. HMAC-SHA256 の署名で「ワールドから来た」ことを確かめる

URL はだれでも組み立てられるので、ワールドとサーバーだけが知っている鍵で署名を付けます。鍵は環境変数で渡し、用途ごとに分けてあります。

| 用途 | 鍵 | 署名の作り方 |
| --- | --- | --- |
| セーブを送る | `SAVE` | ユーザーごとの鍵 = `HMAC(SAVE, ユーザー名)`（生のバイト列）<br/>署名 = `HMAC(ユーザーごとの鍵, "data=…&user_id=…")` を16進にしたもの |
| セーブを読む・履歴を読む | `LOAD` | 署名 = `HMAC(LOAD, ユーザー名)` を16進にしたもの |
| サーバーが返すセーブ | `LOAD` | 署名 = `HMAC(LOAD, 返す data の文字列)` を16進にしたもの |

- セーブの署名は **`data` と `user_id` の両方** にかかるので、他人のセーブを自分の名前で送り直したり、中身を一部だけ書き換えたりすると合わなくなります。
- 署名する文字列は「`data` → `user_id` の順、空白は `%20`」と決めてあります。送る側と受ける側で1文字でも違うと合わないので、ここを固定するのが大事です。
- サーバーが返すセーブにも署名を付けるので、受け取ったワールドの側でも「途中で書き換えられていない」ことを確かめられます。
- 署名だけを確かめる入口（`…/verify`）があり、保存や読み出しをせずに、送る側の実装が合っているかを試せます。
- `SIGNATURE_BYPASS_TOKEN` を設定すると、`sig` がその値と同じ要求は署名の確かめを通ります。設定しなければ（既定）この抜け道は閉じています。

### 4. 数の型のゆれを受け止める

ワールドの側では、同じ値でも JSON にすると形が変わることがあります（[ClientJsonKeyDefines.cs](ClientJsonKeyDefines.cs) に「JSON: Double、ゲーム内: Int」「JSON: String、ゲーム内: Long」のように書かれています）。サーバーは次のように受け止めます。

- 大きくなる数（`credit` など）は、数でも文字列でも受け取り、DB では `BIGINT` で持ちます。返すときは文字列にします。
- 小数で届く整数は、整数に直します。
- 実績の一覧 `l_achieve` は、数で届いても文字列にそろえます。
- 届かなかったキーは 0 や空として扱います。セーブの項目が増えても、古いワールドからのセーブをそのまま受け取れます。

### 5. 履歴は全部積み、ランキングは最新だけを読む

セーブは上書きせず、毎回 `v2_save_data` に1行ずつ積みます。これで履歴や時間ごとの推移が出せます。一方、ランキングのたびに全部の行から「各ユーザーの最新」を探すと重いので、保存のときに同じトランザクションの中で `v3_user_latest_save_data`（1ユーザー1行）も書き換えておき、ランキングと統計はそちらだけを読みます。

- 実績は、そのユーザーがまだ持っていなかった分だけを書き足します（毎回ぜんぶ書くと行が増え続けるため）。
- `hide_record` が 0 でないユーザーは、ランキングと合計に出しません。
- 各ランキングは上から1000人までです。

### 6. 統計は覚えておいて、DB を休ませる

統計の入口は、結果をメモリに覚えておきます（[handler.go](internal/handler/handler.go)）。覚えておく長さは、ランキングと統計が5分、セーブの時間ごとの件数が10分、実績の取得率とメダルの推移が1時間です。同時に同じ問い合わせが来ても、DB に行くのは1回だけです。

### 7. ログに残すものを絞る

要求ごとに「どの入口か、結果の番号、ユーザー名、User-Agent、IP」を1行で残します（[request_log.go](internal/handler/request_log.go)）。URL をそのまま残すと `data` や `sig` までログに入ってしまうので、入口は `/v4/users/{user_id}/data` のような型の形で書きます。数の多い `/ping` と `/v4/statistics` はログに残しません。

### 読むときに知っておくとよい弱い所

学ぶ人が同じ形をまねるときのために、コードから読み取れる弱い所も書いておきます。

- 署名に時刻や使い捨ての値が入っていないので、一度通った URL はあとからもう一度送っても通ります（同じ `playtime` のセーブは `409` で止まります）。
- 読むための署名はユーザー名だけから決まるので、ユーザーごとにずっと同じ値です。
- `user_id` を「Base64 に見えたら Base64」として扱うので、生の名前がたまたま Base64 としても読める文字の並びだと、別の名前として扱われます。送る側が必ず Base64URL にしておけば起きません。
- セーブの中身（メダルの数など）が本当かどうかは、サーバーでは確かめていません。確かめているのは「鍵を知っている相手が、この名前とこの中身の組で送った」ことまでです。

## 手元での動かし方

Docker（Compose）と Go が要ります。

### 1. 立ち上げる

```bash
docker compose up --build -d
```

API（`:8080`）、MariaDB（`:3306`）、Adminer（`:8081`、DB を画面で見る道具）が立ち上がります。テーブルは、サーバーが起動するときに [internal/migration/](internal/migration/) の SQL を順に当てて作ります。

```bash
curl http://localhost:8080/api/ping
```

`pong` と返れば動いています。API の一覧は http://localhost:8080/swagger で読めます（画面の部品を外から読み込むので、ネットにつながっている必要があります）。

コードを書き換えるたびに作り直したいときは、代わりに次を使います。

```bash
docker compose watch
```

### 2. セーブを送って読み戻す

ワールドの代わりに、セーブを1つ送って読み戻す小さなプログラムがあります。

```bash
go run ./examples/client
```

次のように出れば、署名・保存・読み戻し・重複の断りまでが通っています。

```text
署名だけ確かめる: 200 {"valid":true}
セーブを送る: 200 "success"
最新のセーブを読む: 200 {"data":"eyJiYWxsX2NoYWluIjowLCJiYWxsX2dldCI6MCwiYmJveCI6MCwiYmJveF9hbGwiOjAsImJ...
  返ってきたデータの署名: 合っている
  読み戻した値: playtime=83894 credit=12345 credit_all=123450 l_achieve=[example_achievement]
同じセーブをもう一度送る: 409 duplicate save data
  （409 で断られるのが正しい動き）
```

名前や値を変えて送ることもできます。

```bash
go run ./examples/client -user "Alice" -playtime 120 -credit 999
```

残ったデータは、統計の入口や DB で見られます。

```bash
curl http://localhost:8080/api/v4/statistics
```

```bash
docker exec myapp_db mariadb -uroot -ppass app -e "SELECT id, user_id, playtime, credit_all FROM v2_save_data"
```

### 3. 片づける

```bash
docker compose down -v
```

`-v` を付けると DB の中身も消えます。

### 環境変数

| 名前 | 既定の値 | 意味 |
| --- | --- | --- |
| `SAVE` | `B` | セーブを送るときの署名の鍵 |
| `LOAD` | `C` | 読むときの署名と、返すセーブの署名の鍵 |
| `SIGNATURE_BYPASS_TOKEN` | （空） | 設定すると、`sig` がこの値の要求は署名の確かめを通る。空なら無効 |
| `APP_ADDR` | `:8080` | サーバーが待ち受ける場所 |
| `DB_HOST` `DB_PORT` `DB_USER` `DB_PASSWORD` `DB_NAME` | `localhost` `3306` `root` `pass` `app` | DB のつなぎ先 |

既定の鍵 `B` `C` は手元で試すための値です。外から届く所に置くときは、かならず自分の長い乱数に変えてください。`NS_MARIADB_PORT` があるときは、`DB_*` の代わりに `NS_MARIADB_*` を読みます（[config.go](internal/pkg/config/config.go)）。

### Docker を使わずにサーバーだけ動かす

DB だけ Docker で立て、サーバーは手元の Go で動かすこともできます。

```bash
docker compose up -d --wait db
```

`--wait` は DB の準備ができるまで待ちます（準備の前にサーバーを起こすと、つなげずに止まります）。

```bash
go run .
```

### テストとビルド

```bash
make build
```

```bash
make test-unit
```

DB を使うテストは、**使う DB のテーブルを空にしてから走ります**。手元で試したデータを消さないよう、別の DB 名を指定してください（その名前の DB がなければ作られます）。

```bash
DB_NAME=app_test make test-integration
```

### web（統計を見るページ）

[web/](web/) は統計などを見るページ（React / Vite）です。

```bash
cd web
npm install
npm run dev
```

http://localhost:3000 で開けます。ただし、このページは統計を **コードに直に書かれた公開サーバーの住所** から読みます。手元で立ち上げたサーバーのデータは出ません。

## コードの読み方

| 場所 | 中身 |
| --- | --- |
| [main.go](main.go) | 起動の流れ。DB につなぎ、テーブルを作り、入口を登録して待ち受ける |
| [openapi/openapi.yaml](openapi/openapi.yaml) | API の約束。ここから `openapi/*.gen.go` を自動で作る（`make oapi`） |
| [internal/handler/](internal/handler/) | 入口ごとの処理。署名の確かめ、Base64 の扱い、キャッシュ、ログ |
| [internal/domain/](internal/domain/) | セーブの JSON を Go の構造体に読み、返すときの形に直す |
| [internal/repository/](internal/repository/) | SQL。保存、最新の取り出し、ランキングと統計 |
| [internal/migration/](internal/migration/) | テーブルを作り変えてきた SQL（Goose）。起動のたびに、まだの分だけ当たる |
| [integration/](integration/) | 本物の MariaDB を使うテスト |
| [examples/client/](examples/client/) | ワールドの代わりにセーブを送って読み戻す、試し用のプログラム |
| [ClientJsonKeyDefines.cs](ClientJsonKeyDefines.cs) | ワールド側（C#）の JSON のキーの一覧 |
| [web/](web/) | 統計を見るページ |

はじめて読むなら、`main.go` → `handler_v4.go` の `GetV4Data` → `signature_verify.go` → `domain/data_v2.go` の `ParseSaveData` → `repository/data_v3.go` の `InsertSaveV4` の順が、セーブ1つの旅をそのまま追えて読みやすいです。

名前に `v1` `v2` `v3` が付いたファイルや関数が残っているのは、作り変えてきた跡です。いま使われている入口は `v4` ですが、`v4` の保存は `v2_save_data` と `v3_user_latest_save_data` の両方のテーブルに書きます。

### セーブに項目を足すとき

1. [openapi/openapi.yaml](openapi/openapi.yaml) に項目を足す。
2. `internal/migration/NN_説明.sql` を足して列を増やす。
3. `make oapi` でコードを作り直す。
4. [internal/domain/data_v2.go](internal/domain/data_v2.go)（読む・返す）と [internal/repository/](internal/repository/)（SQL）を直す。
5. [DATABASE.md](DATABASE.md) を直し、`make test-unit` と上の手順で確かめる。

## ライセンス

[MIT](./LICENSE)
