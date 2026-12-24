# BellTally 機能地図

BellTally（ベルマーク集計カウンター）の全機能・到達方法・識別子・上限を、現行コードから起こした地図。
曖昧な報告（「数える画面で…」など）から該当箇所へ辿り着くために使う。
値は全て実測（コード・UI・テストの実読）で、裏が取れていないものは「未確認」と明記する。

構成: Go 単一バイナリ（依存ゼロ）。入口は `main.go`、集計の核は `internal/tally`、画面は `web/index.html`（`//go:embed` でバイナリに埋め込み）。

## 1. 機能一覧

### 1.1 CLI（`main.go` の `main()` / `printUsage()`）

| コマンド | 入口 | 備考 |
|---|---|---|
| （引数なし）／ `serve` | `serve()` | Web UI を起動（既定）。127.0.0.1 の 8781〜8790 を順に試し、空きポートで待ち受け、ブラウザを自動で開く |
| `summary` | `cliSummary()` | 現在の会社別合計と総合計をターミナルに表示 |
| `export csv [ファイル名]` | `cliExport()` | 集計を CSV で書き出す。ファイル名省略時は標準出力 |
| `version` / `-version` / `--version` | `main()` 内 | `belltally 0.1.0` を表示（定数 `version = "0.1.0"`） |
| それ以外 | `main()` 内 | `unknown command` を表示し usage を出して終了コード 1 |

起動時の多重起動判定: `isOurServer(port)` がトップページ内のマーカー文字列 `BELLTALLY-APP`（定数 `marker`）を探し、自アプリが既に動いていればその URL をブラウザで開いて終了する。他アプリがポートを使っている場合は次のポートへ進む。

### 1.2 Web UI の画面と操作（`web/index.html`）

画面は1ページ。セクションは「1. 会社を選ぶ」「2. 点数を選ぶ」「3. 数える」「集計結果」の4つ。

| 機能 | 到達方法 | 識別子 |
|---|---|---|
| 総合計の表示（ヘッダー） | 常時表示 | `#grand-count`（枚数）／ `#grand-points`（点数） |
| 会社を選ぶ（ボタン） | 「1. 会社を選ぶ」の会社ボタン一覧 | `#companies`（一覧の入れ物）。ボタンは会社ごとに動的生成（番号・会社名・統合注記・集計中枚数を表示） |
| 会社を選ぶ（番号直接入力） | 番号入力欄に 1〜99 を入れて「選ぶ」または Enter | `#company-input` ／ `#company-go` |
| 会社を選ぶ（キーボード） | 数字キーで番号を打ち Enter（入力欄にフォーカスが無いとき） | 入力中の番号表示は `#keybuf`。Escape で取り消し |
| 統合番号の扱い | 20番・46番を選ぶと統合先に集計され、メッセージで知らせる | `selectCompany()` が `merged_into` を見て寄せる。表示は `#msg` |
| 点数を選ぶ（ボタン） | 「2. 点数を選ぶ」の点数ボタン | `#points`（入れ物）。プリセットは定数 `POINT_PRESETS` = 0.5／1／1.5／2／2.5／3／4／5／10／20／30／50 の12種 |
| 点数を選ぶ（直接入力） | 点数入力欄に 0.5 刻みの値を入れて「この点数にする」 | `#points-input` ／ `#points-go` |
| 現在の選択と枚数の表示 | 「3. 数える」内 | `#now-label`（会社・点数）／ `#now-count`（現在枚数） |
| 数える（増減） | 「−1」「+1」「+10」ボタン | `#minus` ／ `#plus1` ／ `#plus10`。押すたびに `POST /api/count` で即保存 |
| 数える（キーボード） | 「+」で +1（Shift 同時で +10）、「-」で −1 | `document` の `keydown` ハンドラ |
| エラーメッセージ | 上限・未選択などの理由を表示 | `#msg` |
| 集計表 | 「集計結果」セクション。会社別・点数別の明細行＋会社別小計行＋総合計行。表の直前に企業番号名簿の版を表示 | `#summary-section` ／ `#summary`（tbody を `render()` が再構築）／ `#company-master-version`（版の表示） |
| 印刷 | 「印刷する」ボタン | `#print`（`window.print()`）。印刷時は入力系セクションを隠す（`@media print`） |
| CSV ダウンロード | 「CSVをダウンロード」ボタン | `#csv`（`GET /api/export.csv` へ遷移） |
| すべて消去 | 「すべて消去」ボタン → 確認ダイアログ | `#clear`（`POST /api/clear`） |

### 1.3 ローカルサーバーの API（`main.go` の `routes()`）

待ち受けは 127.0.0.1 のみ。全ルートに `localhostGuard` がかかり、Host が 127.0.0.1／::1／localhost 以外は 403。POST 等では Origin があれば Host と一致しないものは 403。

| メソッドとパス | 処理 | 備考 |
|---|---|---|
| `GET /` | 埋め込み `web/index.html` を返す | マーカー `BELLTALLY-APP` を含む |
| `GET /api/state` | `buildState(b)` を JSON で返す | 応答の形は `stateView`（entries／companies／summary／company_master_version） |
| `POST /api/count` | `Book.Add(company, points, delta)` して保存し、新しい state を返す | delta は -1000〜+1000（0 は不可）。リクエストボディ上限 1MiB（`io.LimitReader(r.Body, 1<<20)`） |
| `POST /api/clear` | 空の `Book` を保存し、新しい state を返す | |
| `GET /api/export.csv` | `tally.ExportCSV(b)` を添付ファイルとして返す | ファイル名 `belltally.csv` |

### 1.4 集計ライブラリ（`internal/tally`）

| 機能 | 識別子 | 備考 |
|---|---|---|
| 点数の変換 | `ParsePoints(points float64)` / `FormatPoints(half int)` | 内部は全て「半点（点数×2）の整数」で持つ。0.5 刻みでない値・0 以下は `ParsePoints` が拒否 |
| 枚数の増減 | `(*Book).Add(company, points, delta)` | 統合寄せ・下限 0・各種上限・合計溢れ検査まで全部ここ。成功した Add の結果は必ず保存・再読み込みできる |
| 現在枚数 | `(*Book).CountOf(company, points)` | 無い山は 0 |
| 全消去 | `(*Book).Clear()` | |
| 集計 | `(*Book).Summarize()` | 会社番号順・点数順に整列した `Summary`（会社別明細＋総合計）を返す。読み込みデータも再正規化して集計 |
| 会社マスタ | `Companies`（42件）／ `Lookup(number)` ／ `Name(number)` | 現行 40件＋統合済み 2件。版は `CompanyMasterVersion`（2026年11月時点）で、協賛会社一覧に基づく。マスタに無い番号の名前は「（マスタ未登録）」 |
| 番号統合 | `Canonical(number)` | 20→21、46→4。それ以外はそのまま |
| CSV 書き出し | `ExportCSV(b)` | UTF-8 BOM 付き。明細（企業番号／会社名／点数／枚数／点数小計）＋会社別合計＋総合計の2部構成。会社名が数式に見える場合は `neutralizeCSVCell` が先頭に `'` を付ける |
| データの場所 | `DataDir()` / `OpenStore()` | 環境変数 `BELLTALLY_DATA_DIR` が最優先。無ければ OS のユーザー設定フォルダ配下の `BellTally/belltally.json` |
| 読み込み | `(*Store).Load()` | ファイルが無ければ空の本。UTF-8 BOM は剥がして読む。形式 version が 1 以外は拒否。検証（`validateEntry`）→ 正規化・重複統合（`normalizeEntries`）→ 合計溢れ検査（`validateAggregateLimits`）の順 |
| 保存 | `(*Store).Save(b)` | 保存前に `validateWritable` で読み込み時と同じ上限を全て検査。一時ファイル＋ rename の原子書き込み |

データファイルの形: `{ "version": 1, "book": { "entries": [ { "company": …, "points_half": …, "count": … } ] } }`（型 `fileFormat` / `Entry`）。

## 2. 核の流れ（最初の成功まで）

最初の成功 = 起動して、会社と点数を選び、+1 を押した結果が集計表と総合計に現れること。
操作数はコードと画面定義から数えた**設計上の値**（実ブラウザでの操作実測は未検証）。

| # | 操作 | 識別子 |
|---|---|---|
| 1 | ターミナルで `./belltally` を実行（ブラウザが自動で開く） | `serve()` |
| 2 | 会社ボタンを押す（または数字キー＋Enter、または `#company-input`＋`#company-go`） | `#companies` / `selectCompany()` |
| 3 | 点数ボタンを押す（または `#points-input`＋`#points-go`） | `#points` |
| 4 | 「+1」を押す → その場で保存され、集計表と総合計が更新される | `#plus1` → `POST /api/count` → `#summary` / `#grand-count` |

合計 4 操作（起動含む）。2 回目以降は保存済みデータが読み込まれた状態から始まる。

## 3. 上限と定数

| 項目 | 値 | 出所 |
|---|---|---|
| 企業番号の範囲 | 1〜99 | `Book.Add` / `validateEntry` |
| 点数の刻みと上限 | 0.5 点刻みの正値、上限 500,000 点 | `ParsePoints` / `maxPointsHalf = 1_000_000`（半点単位） |
| 1 種類（会社×点数）あたりの枚数上限 | 1,000,000,000 枚 | `maxCount` |
| 種類数の上限 | 100,000 種類 | `maxEntries` |
| 合計の溢れ | 総枚数・総点数が int に収まらない本は読み込み・保存とも拒否 | `validateAggregateLimits` |
| データファイルのサイズ上限 | 32MiB | `maxFileSizeBytes = 32 * 1024 * 1024` |
| （実効）アプリ自身が作るファイルの大きさ | 上限内の最大の本でも書き出しは約 10MB で、上記 32MiB には届かない。32MiB 上限が実際に効くのは外部で作られたファイルの読み込み時 | `store.go` のコメント、`TestStoreSaveLargestBookStaysBelowFileSizeLimit` が固定 |
| データファイル形式の version | 1 のみ受理 | `currentFileVersion = 1` |
| `POST /api/count` の delta | -1000〜+1000、0 は不可 | `routes()` |
| `POST /api/count` のボディ上限 | 1MiB | `io.LimitReader(r.Body, 1<<20)` |
| 待ち受けポート | 127.0.0.1 の 8781〜8790 を順に試行 | `serve()` |
| 会社マスタの件数 | 42 件（現行 40 件＋統合済み 2 件: 20→21、46→4） | `Companies` |
| 点数プリセット | 12 種（0.5〜50） | `POINT_PRESETS` |
| バージョン | 0.1.0 | 定数 `version` |

看板と実効が違う項目: データファイル上限 32MiB は「看板」で、アプリが自分で作る本は構造上 約10MB が最大（上表の実効の行）。それ以外の上限は看板＝実効。

## 4. 確かめ方

- テスト全走: `go test ./...`（トップレベルの Test 関数は 83 件。内訳はルートの `main_test.go` 24 件＋`internal/tally/tally_test.go` 59 件）。上限の境界は `TestAddRejectsPointsOverCap` / `TestStoreLoadRejectsTooManyEntries` / `TestStoreSaveLargestBookStaysBelowFileSizeLimit` などのテスト名で引ける。
- UI の識別子: `grep -n 'id="' web/index.html` で要素 id の一覧、`grep -n 'POINT_PRESETS' web/index.html` でプリセットを数え直せる。
- API の入口: `grep -n 'mux.HandleFunc' main.go`。
- 上限値: `grep -n 'maxPointsHalf\|maxCount\|maxEntries\|maxFileSizeBytes' internal/tally/store.go` の const ブロックが正。
- 会社マスタの件数: `grep -c '{Number:' internal/tally/companies.go`（42）。
- 起動の実走確認: `./belltally` を起動し、表示された URL（既定は http://127.0.0.1:8781）を開いて会社ボタンが並ぶこと、`./belltally summary` が現在の合計を出すことを見る。

## 未確認・未検証

- 核の流れの操作数（4 操作）は設計上の値。実ブラウザでの操作実測は未検証。
- 会社マスタの内容が財団の最新の一覧と一致しているかは未確認（README の注記のとおり、加入・脱退で変わり得る。地図では 2026年11月時点の一覧に基づくことだけを記す）。
