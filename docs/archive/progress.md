# 進捗管理

## 完了タスク

### Task 0: プロジェクト基盤と検証環境の構築
- Go module初期化 (`github.com/yast/sql`)
- ディレクトリ構成作成: `cmd/sqldb/`, `internal/compiler/`, `internal/storage/`, `internal/vm/`, `internal/testutil/`, `docs/`
- エントリーポイント `cmd/sqldb/main.go` 作成
- 本家SQLite検証環境構築: `mattn/go-sqlite3` を導入し、`internal/testutil/sqlite_test.go` でCRUD操作の動作確認済み
- `Makefile` 作成: build, test, benchmark, quality, fmt, lint, clean ターゲット定義
- `README.md` 作成: プロジェクト概要、ディレクトリ構成、使い方を記載
- `make quality` 全パス確認済み

### Task 1: REPLとSQLコンパイラ（字句・構文解析）の実装
- Lexer（字句解析器）を `internal/compiler/lexer.go` に実装: SELECT, INSERT, CREATE TABLE, 比較演算子, 文字列・整数リテラル, 大文字小文字非区別対応
- Token定義を `internal/compiler/token.go` に実装: SQLキーワード、演算子、リテラル型
- AST（抽象構文木）を `internal/compiler/ast.go` に定義: SelectStatement, InsertStatement, CreateTableStatement, 各種Expression
- Parser（構文解析器）を `internal/compiler/parser.go` に実装: SELECT/INSERT/CREATE TABLE文の解析、WHERE句（AND/OR/比較演算子）対応
- REPL（対話型プロンプト）を `cmd/sqldb/main.go` に実装: メタコマンド(.exit)対応、SQL入力をパースして結果表示
- Lexer/Parserのテスト（11テストケース）を作成し全パス確認
- `make quality` 全パス確認済み

### Task 2: 仮想マシン（VM）とページング（ストレージ）の実装
- Pager（ページ管理）を `internal/storage/pager.go` に実装: 固定長4096バイトページの読み書き、ファイルI/O、メモリページャー対応
- テーブル・行のシリアライズを `internal/storage/table.go` に実装: Schema定義、Row/Value型、INTEGER(4bytes)/TEXT(可変長)のシリアライズ・デシリアライズ、ページ内逐次格納
- VM（仮想マシン）を `internal/vm/vm.go` に実装: CREATE TABLE/INSERT/SELECTの実行、WHERE句評価（比較演算子、AND/OR）、テーブルカタログ管理
- REPLをVMと統合: `cmd/sqldb/main.go` でSQL実行結果をパイプ区切りで表示、ファイル指定オプション対応
- Pagerテスト（メモリ・ファイル・MaxPages・シリアライズ・テーブル操作: 5テスト）作成・全パス
- VMテスト（CREATE TABLE・INSERT・SELECT・WHERE・カラム指定・文字列比較・100件INSERT: 8テスト）作成・全パス
- `make quality` 全パス確認済み

### Task 3: B-Tree構造の実装
- B-Treeノード構造を `internal/storage/btree.go` に実装: Leaf Node（キー+行データ格納）、Internal Node（キー+子ページポインタ格納）
- ノードヘッダ: 共通ヘッダ（type, parent, numCells: 9bytes）+ Leaf固有（nextLeaf: 4bytes）/ Internal固有（rightChild: 4bytes）
- Leaf Node操作: ソート済み挿入（InsertLeafCell）、セル読み取り、使用バイト数計算
- Internal Node操作: セル挿入（InsertInternalCell）、キーによる子ページ検索（FindChildForKey）
- Leaf分割（splitAndInsert）: フルになったLeafを2つに分割し、親Internal Nodeにセパレータキーを挿入
- ルート分割（createNewRoot）: ルートがLeafの場合、新しいInternal Nodeをルートとして作成
- 親への挿入（insertIntoParent）: 分割後のキーを親Internal Nodeに伝播
- Table改修: `InsertRow`をB-Tree挿入に変更、`ScanRows`をLeafノードのnext-leafポインタ走査に変更
- `FindRowByKey`メソッド追加: B-Tree走査によるキー検索
- `InitTable`関数追加: ルートページをLeaf Nodeとして初期化
- VM改修: `execCreateTable`で`InitTable`を使用するように変更
- B-Treeテスト（9テスト）作成: ノード初期化、ソート済み挿入、Internal Node検索、Leaf分割（200件挿入）、キー検索、重複キーエラー、最大キー取得
- 既存テスト（VM 8テスト + Storage 5テスト）も全パス
- `make quality` 全パス確認済み

### Task 4: 本家SQLiteとの出力比較テスト（Integration Test）の追加
- 比較テストフレームワークを `internal/testutil/compare_test.go` に実装: 自作エンジンと本家SQLiteに同一クエリを実行し結果を自動比較
- ヘルパー関数群: `execOurs`（自作エンジン実行）、`execSQLiteQuery`（本家実行）、`compareResults`（結果比較）、`execBoth`（両方に実行）、`selectAndCompare`（SELECT実行+比較）
- 12テストケース作成・全パス:
  - `TestCompareBasicInsertSelect`: 基本的なINSERT/SELECT（全カラム・特定カラム）
  - `TestCompareWhereEquals`: WHERE等値条件
  - `TestCompareWhereComparison`: WHERE比較演算子（>, >=, <, <=）
  - `TestCompareWhereAnd`: WHERE AND条件
  - `TestCompareWhereOr`: WHERE OR条件
  - `TestCompareMultipleInserts`: 50件連続INSERT + フィルタ付きSELECT
  - `TestCompareStringWhere`: 文字列カラムのWHERE条件（=, !=）
  - `TestCompareLargeDataset`: 200件のデータでの全件スキャン + 範囲フィルタ
  - `TestCompareNotEquals`: != 演算子
  - `TestCompareEmptyResult`: 結果0件のクエリ
  - `TestCompareSortedOutput`: 非順序INSERTでのB-Treeソート順確認
  - `TestCompareComplexWhere`: AND/OR組み合わせの複合条件
- `make test-compare` ターゲットをMakefileに追加
- README.mdに `make test-compare` の使い方を追記
- `make quality` 全パス確認済み

### Task 5: パフォーマンス・ベンチマークの実行と計測
- ベンチマークテストを `internal/testutil/benchmark_test.go` に実装: 自作エンジンと本家SQLiteの性能比較
- INSERT ベンチマーク:
  - `BenchmarkOurs_Insert10000` / `BenchmarkSQLite_Insert10000`: 1万件連続INSERT速度比較
  - `BenchmarkOurs_Insert100000` / `BenchmarkSQLite_Insert100000`: 10万件連続INSERT速度比較（自作エンジンはinternal node split未実装のため約4万件で上限に到達、Skipで対応）
- SELECT ベンチマーク:
  - `BenchmarkOurs_SelectByKey` / `BenchmarkSQLite_SelectByKey`: プライマリキーによるポイントクエリ速度比較
  - `BenchmarkOurs_SelectFullScan` / `BenchmarkSQLite_SelectFullScan`: 1万件フルスキャン速度比較
  - `BenchmarkOurs_SelectRange` / `BenchmarkSQLite_SelectRange`: 範囲フィルタ付きSELECT速度比較
- 全ベンチマークで `-benchmem` によるメモリ使用量（allocs/op, B/op）を計測
- `make benchmark` ターゲットを更新（タイムアウト延長、testutil パッケージ限定実行）
- `make quality` 全パス確認済み

### Task 6: 技術ドキュメントと検証レポートの生成（docs/）
- `docs/architecture.md` 作成: 全体アーキテクチャ図（REPL → Compiler → VM → Storage）、各コンポーネント（Lexer, Parser, AST, VM, Pager, Table, B-Tree）の役割と詳細解説、制約・未実装機能の一覧
- `docs/file_format.md` 作成: ページ構造（4096B固定長）、ノード共通ヘッダ（9B）、Leaf Nodeレイアウト（ヘッダ13B + 可変長セル）、Internal Nodeレイアウト（ヘッダ13B + 固定長8Bセル）、行データシリアライズ形式（INTEGER 4B / TEXT 2B+N）、B-Tree操作（挿入・検索・フルスキャン）のアルゴリズム解説
- `docs/benchmark_report.md` 作成: Apple M4 Pro環境でのベンチマーク結果を表形式で整理、INSERT（自作: 166ms vs SQLite: 13ms、約12.7倍差）、SELECT（フルスキャンは自作が約2.6倍速、キー検索は約217倍遅い）、ボトルネット分析（セルオフセット線形走査、メモリアロケーション、Leaf分割の非効率性、フルスキャンベースのSELECT、Internal Node分割未実装）
- `make quality` 全パス確認済み

### Task 7: Internal Node 分割の実装
- `insertIntoParent` を全面改修: Internal Node が満杯時の再帰的分割ロジックを実装
  - 全エントリを収集し、中央値で分割、中央値キーを親に伝播
  - 再帰的に上位ノードも分割可能（多段 Internal Node 対応）
  - `updateChildrenParent` による子ノードの親ポインタ一括更新
  - `createNewRoot` による新ルート作成との連携
- `splitAndInsert` のバグ修正: `InitLeafNode` による親ポインタ・nextLeaf ポインタのリセット問題を修正
  - 分割前に `oldParent` と `oldNextLeaf` を保存し、再初期化後に復元
- B-Tree テスト追加: `TestBTreeInternalNodeSplit` — 10万件INSERT + 全件スキャン + キー検索の検証
- 比較テスト追加: `TestCompareLargeDatasetInternalSplit` — 5,000件での自作エンジン vs SQLite 出力比較
- ベンチマーク有効化: `BenchmarkOurs_Insert100000` の `Skip` を除去し、10万件INSERT ベンチマークを有効化
- `make quality` 全パス確認済み

### Task 8: SELECT の B-Tree 最適化（プライマリキー検索の高速化）
- `execSelect` にプライマリキー等値条件の検出ロジックを追加: `extractPrimaryKeyEquals` 関数
- WHERE句が `id = N` 形式の場合、`FindRowByKey` によるO(log n) B-Tree検索に切り替え
- `matchPKEquality` ヘルパーで `column = literal` と `literal = column` の両方向をサポート
- ベンチマーク結果: キー検索が約217倍遅い → 約6.6倍速いに劇的改善（775ns/op vs 5,138ns/op）
- `docs/benchmark_report.md` を最新のベンチマーク結果で更新
- `make quality` 全パス確認済み

### Task 9: DELETE 文の実装
- Lexer/Parser に `DELETE` キーワードと `DeleteStatement` AST ノードを追加: `token.go`, `ast.go`, `parser.go`
- `parseDelete` メソッド実装: `DELETE FROM table [WHERE ...]` 構文の解析
- B-Tree セル削除ロジックを `btree.go` に実装: `DeleteLeafCell` 関数（セル除去+バイトシフト）
- `table.go` に `DeleteRowByKey` メソッド追加: B-Tree 走査による特定キーの行削除
- VM に `execDelete` 実装: プライマリキー等値条件での最適化削除、フルスキャン+WHERE評価による条件付き削除、WHERE無しの全件削除に対応
- VM テスト追加（3テスト）: `TestDeleteByPrimaryKey`, `TestDeleteByCondition`, `TestDeleteAll`
- 本家SQLite比較テスト追加（4テスト）: `TestCompareDeleteByPrimaryKey`, `TestCompareDeleteByCondition`, `TestCompareDeleteAll`, `TestCompareDeleteAndReinsert`
- `make quality` 全パス確認済み

### Task 10: UPDATE 文の実装
- Lexer/Parser に `UPDATE` / `SET` キーワードと `UpdateStatement` AST ノードを追加: `token.go`, `ast.go`, `parser.go`
- `SetClause` 構造体を追加: カラム名と値のペアを表現
- `parseUpdate` メソッド実装: `UPDATE table SET col = val [, col = val ...] [WHERE ...]` 構文の解析
- VM に `execUpdate` 実装: 削除+再挿入方式によるUPDATE
  - フルスキャン+WHERE評価で対象行を特定
  - SET句の各カラムに新しい値を適用
  - 旧行を `DeleteRowByKey` で削除し、更新済み行を `InsertRow` で再挿入
  - WHERE無しの全件更新にも対応
- VM テスト追加（4テスト）: `TestUpdateByPrimaryKey`, `TestUpdateMultipleColumns`, `TestUpdateByCondition`, `TestUpdateAll`
- 本家SQLite比較テスト追加（4テスト）: `TestCompareUpdateByPrimaryKey`, `TestCompareUpdateMultipleColumns`, `TestCompareUpdateByCondition`, `TestCompareUpdateAll`
- `make quality` 全パス確認済み

### Task 11: パフォーマンス改善（メモリ・CPU）
- セルオフセットテーブル導入: `LeafCellOffsets` 関数を `btree.go` に追加。全セルのバイトオフセットを1パスO(n)で計算し、反復処理をO(n²)からO(n)に改善
  - `InsertLeafCell`, `DeleteLeafCell`, `GetMaxKey` をプリコンピュートオフセットで最適化
  - `ScanRows` のフルスキャンもバッチオフセット計算に変更
- sync.Pool によるバッファ再利用: `serializePool` と `splitBufPool` を `table.go` に導入
  - `InsertRow` でのシリアライズバッファ（4096B）を毎回 `make` する代わりに `sync.Pool` で再利用
  - Leaf分割時のテンポラリバッファも `sync.Pool` で再利用
- Leaf分割の効率化: `splitAndInsert` を全面改修
  - 旧方式: 全セルをGoスライスにコピー → ソート → 再挿入（セルごとにメモリ確保）
  - 新方式: ページバイト列を直接テンポラリバッファにコピー → プリコンピュートオフセットで読み取り → `leafAppendCell` でO(1)追記
- 単一キー操作（FindRowByKey, DeleteRowByKey）をアロケーション不要の直線走査+早期終了に最適化
- ベンチマーク結果:
  - INSERT 1万件: 166ms → 15.7ms（約10.6倍高速化）、メモリ 50MB → 18.8MB（62%削減）
  - INSERT 対SQLite比: 12.7倍遅い → 1.2倍遅い
  - キー検索: 775ns → 745ns（対SQLite比 6.6倍速い → 8.2倍速い）
  - フルスキャン: 1.66ms → 1.52ms（約8.5%改善）
- `docs/benchmark_report.md` を最新のベンチマーク結果で更新
- `make quality` 全パス確認済み

### Task 12: ORDER BY の実装
- Lexer/Parser に `ORDER`, `BY`, `ASC`, `DESC` キーワードを追加: `token.go`
- AST に `OrderByClause` 構造体を追加: カラム名とソート方向（ASC/DESC）を保持
- `SelectStatement` に `OrderBy []OrderByClause` フィールドを追加
- `parseOrderByList` メソッド実装: `ORDER BY col [ASC|DESC] [, col2 [ASC|DESC] ...]` 構文の解析
- VM に `sortRows` 関数を実装: `sort.SliceStable` によるインメモリソート
  - 複数カラムによるソート対応（第1ソートキー → 第2ソートキー → ...）
  - ASC（デフォルト）/ DESC 両方向対応
  - INTEGER は数値比較、TEXT は文字列比較
- `execSelect` を改修: WHERE フィルタ後にソート処理を挿入
- VM テスト追加（6テスト）: `TestOrderByAsc`, `TestOrderByDesc`, `TestOrderByMultipleColumns`, `TestOrderByWithWhere`, `TestOrderByPrimaryKeyAsc`, `TestOrderByString`
- 本家SQLite比較テスト追加（4テスト）: `TestCompareOrderByAsc`, `TestCompareOrderByDesc`, `TestCompareOrderByWithWhere`, `TestCompareOrderByMultipleColumns`
- `make quality` 全パス確認済み

### Task 13: テーブルカタログの永続化
- カタログページ（ページ0）のシリアライズ/デシリアライズを `internal/storage/catalog.go` に実装
  - ページ0にマジックナンバー（0x53514C43）、テーブル数、次ページ番号、テーブルエントリを格納
  - テーブルエントリ: ルートページ番号、NextRowID、プライマリキーインデックス、カラム定義（名前+型）
- `VM.New()` を `(*VM, error)` に変更: Pagerに既存ページがある場合、ページ0からカタログを読み込みテーブルマップを復元
- `loadCatalog()` / `saveCatalog()` メソッドをVMに追加
- `execCreateTable` にカタログ保存処理を追加: テーブル作成後に自動でページ0に書き出し
- ページ0をカタログ用に予約: `nextPage` の初期値を1に変更
- DB再オープン時にスキーマ・データの両方が復元されることを検証
- VM テスト追加（2テスト）: `TestCatalogPersistence`（3セッションでのデータ永続化確認）、`TestCatalogMultipleTables`（複数テーブルの永続化と重複チェック）
- `cmd/sqldb/main.go`、比較テスト、ベンチマークの `vm.New` 呼び出しを新シグネチャに対応
- `make quality` 全パス確認済み

### Task 14: トランザクション / WAL の実装
- Lexer/Parser に `BEGIN`, `COMMIT`, `ROLLBACK`, `TRANSACTION` キーワードを追加: `token.go`, `ast.go`, `parser.go`
- `BeginStatement`, `CommitStatement`, `RollbackStatement` AST ノードを追加
- `BEGIN [TRANSACTION]`, `COMMIT [TRANSACTION]`, `ROLLBACK [TRANSACTION]` 構文の解析を実装
- WAL (Write-Ahead Log) を `internal/storage/wal.go` に実装
  - WAL ファイル形式: ヘッダ（マジック 0x57414C00 + バージョン + ページサイズ）+ ページレコード（ページ番号 + ページデータ）+ コミットマーカー（0x434F4D54）
  - UNDO ログ方式: トランザクション開始時に変更前のページイメージを WAL に保存
  - クラッシュリカバリ: `OpenPager` 時にコミットマーカーなしの WAL を検出し、before-image からデータファイルを復元
- Pager にトランザクション機能を追加: `BeginTransaction()`, `CommitTransaction()`, `RollbackTransaction()`
  - `BeginTransaction`: キャッシュ済みページのスナップショット保存 + WAL ファイル作成
  - `CommitTransaction`: WAL にコミットマーカー書き込み → ページをディスクにフラッシュ → WAL 削除
  - `RollbackTransaction`: スナップショットからページ復元 + トランザクション中に読み込んだページをキャッシュから除去 + WAL 削除
- VM に `execBegin`, `execCommit`, `execRollback` を実装
  - トランザクション状態管理: `inTransaction` フラグ、テーブルメタデータのスナップショット
  - ROLLBACK 時に VM の `tables` マップと `nextPage` も復元
  - ネストトランザクション防止、BEGIN/COMMIT/ROLLBACK の不整合エラー処理
- VM テスト追加（7テスト）: `TestBeginCommit`, `TestBeginRollbackInsert`, `TestRollbackDelete`, `TestRollbackUpdate`, `TestRollbackCreateTable`, `TestTransactionErrors`, `TestBeginTransactionSyntax`
- WAL/Pager テスト追加（5テスト）: `TestWALCreateAndRecover`, `TestWALCommittedIsIgnored`, `TestPagerTransactionCommit`, `TestPagerTransactionRollback`, `TestMemoryPagerTransaction`
- 本家SQLite比較テスト追加（3テスト）: `TestCompareTransactionCommit`, `TestCompareTransactionRollback`, `TestCompareTransactionRollbackUpdate`
- `make quality` 全パス確認済み

### Task 15: B-Tree 範囲スキャンの実装
- `internal/storage/table.go` に `ScanRowsInRange(minKey, maxKey)` を実装: `findLeaf(minKey)` でスキャン開始Leafを特定し、next-leafポインタで走査、`key > maxKey` で早期打ち切り
- `internal/vm/vm.go` に `extractPrimaryKeyRange` を実装: WHERE句のANDチェーンからプライマリキーの範囲条件（`>=`, `>`, `<=`, `<`）を検出
  - `flattenAnd` でトップレベルのAND条件を展開
  - `matchPKBound` / `matchPKBoundDir` / `flipOp` でPKバウンドを検出（`col op lit` と `lit op col` の両方向対応）
  - 非PK条件は `remaining` として保持し、範囲スキャン後にWHERE評価
- B-Tree テスト追加（5サブテスト）: `TestScanRowsInRange` — 範囲内行の返却、境界値（1件）、0件（範囲外）、全件、ソート順の検証
- ベンチマーク追加: `BenchmarkOurs_SelectPKRange` / `BenchmarkSQLite_SelectPKRange` — PK範囲スキャン性能比較
- ベンチマーク結果:
  - PK範囲スキャン: 233μs（フルスキャン1.25msの約5.3倍高速化）、対SQLite比 約3.6倍速い
  - キー検索: 619ns（対SQLite比 約8.9倍速い）
- `docs/benchmark_report.md` を最新のベンチマーク結果で更新
- `make quality` 全パス確認済み

### Task 16: COUNT / MIN / MAX 集約関数の実装
- AST に `FunctionCallExpr` ノードを追加: `ast.go` — 関数名と引数リストを保持
- `parsePrimaryExpression` を改修: `ident(` パターンを検出して `parseFunctionCall` に分岐
- `parseFunctionCall` メソッドを追加: `func(arg1, arg2, ...)` 構文の解析、`*` 引数対応
- VM に集約クエリ処理を追加:
  - `hasAggregate` 関数: SELECT カラムに `FunctionCallExpr` が含まれるか判定
  - `execSelectAggregate` メソッド: フルスキャン+WHERE フィルタ後に集約計算
  - `COUNT(*)`: マッチした行数を返却
  - `MIN(col)` / `MAX(col)`: フルスキャンで最小値/最大値を計算（INTEGER は数値比較、TEXT は文字列比較）
  - 複数集約関数の同時使用対応（`SELECT COUNT(*), MIN(val), MAX(val) FROM t`）
  - 空テーブルでの正しい挙動（COUNT=0、MIN/MAX=空文字列）
- パーサーテスト追加（4ケース）: `TestParseFunctionCall` — COUNT(*), MIN(col), MAX(col), 小文字関数名
- VM テスト追加（4テスト）: `TestCountStar`, `TestMinMax`, `TestMultipleAggregates`, `TestCountEmptyTable`
- 本家SQLite比較テスト追加（2テスト）: `TestCompareCountStar`, `TestCompareMinMax`
- `make quality` 全パス確認済み

### Task 17: SUM / AVG 集約関数の追加
- VM の `execSelectAggregate` に SUM / AVG ケースを追加
  - `computeSum` ヘルパー関数: 指定カラムの全行合計を int64 で計算
  - `SUM(col)`: フルスキャン+WHERE フィルタ後に合計値を返却。空テーブルでは空文字列
  - `AVG(col)`: SUM / COUNT で平均を計算。整数で割り切れる場合は整数表記、それ以外は浮動小数点表記（SQLite互換）
- VM テスト追加（3テスト）: `TestSumAvg`, `TestSumAvgEmptyTable`, `TestAvgNonInteger`
- 本家SQLite比較テスト追加（1テスト）: `TestCompareSumAvg`
- `make quality` 全パス確認済み

### Task 18: LIMIT / OFFSET の実装
- Lexer/Parser に `LIMIT` / `OFFSET` キーワードを追加: `token.go`
- AST の `SelectStatement` に `Limit *int` / `Offset *int` フィールドを追加: `ast.go`
- `parseSelect` に LIMIT / OFFSET 句の解析を実装: `parser.go`
  - `LIMIT n` で整数リテラルを解析、`OFFSET n` も同様
  - ORDER BY の後、セミコロンの前に配置
- VM に `applyLimitOffset` ヘルパー関数を追加: `vm.go`
  - OFFSET でスキップ後に LIMIT で切り詰め
  - 全3パス（PK等値検索、PK範囲スキャン、フルスキャン）で適用
- パーサーテスト追加（4ケース）: `TestParseLimitOffset` — LIMIT のみ、LIMIT + OFFSET、WHERE付き、ORDER BY付き
- VM テスト追加（4テスト）: `TestLimitOnly`, `TestLimitOffset`, `TestLimitOffsetBeyondRows`, `TestLimitWithOrderBy`
- 本家SQLite比較テスト追加（1テスト）: `TestCompareLimitOffset` — 7パターン（LIMIT のみ、LIMIT + OFFSET、WHERE付き、ORDER BY DESC、ORDER BY + LIMIT + OFFSET、OFFSET 超過、LIMIT 0）
- `make quality` 全パス確認済み

### Task 19: NULL リテラルと IS NULL / IS NOT NULL の実装
- Lexer/Parser に `NULL`, `IS`, `NOT` キーワードを追加: `token.go`
- AST に `NullLiteral`, `IsNullExpr`, `IsNotNullExpr` ノードを追加: `ast.go`
- `parseComparison` に `IS [NOT] NULL` 構文の解析を実装: `parser.go`
- `parsePrimaryExpression` に `NULL` リテラル対応を追加
- シリアライズ/デシリアライズにNULLフラグバイト（1バイト）を追加: `table.go`
  - 各カラムの前にフラグバイト（0=非NULL, 1=NULL）を書き込み
  - デシリアライズ時にフラグを読み取り、NULLの場合はデータ読み込みをスキップ
- VM に NULL 評価ロジックを実装: `vm.go`
  - `evalLiteral`: `NullLiteral` → `Value{IsNull: true}` を返却
  - `resolveValue`: `NullLiteral` 対応
  - `evalWhere`: `IsNullExpr` / `IsNotNullExpr` 対応
  - `evalComparison`: NULLを含む比較は常に false を返却（SQL標準準拠）
  - `compareValues`: NULL のソート順序（NULLは最小値として扱う）
  - `formatValue`: NULL は空文字列として出力
- カラムリスト付き INSERT で省略カラムに NULL をデフォルトセット
- パーサーテスト追加（4ケース）: `TestParseNullAndIsNull` — NULL リテラル、IS NULL、IS NOT NULL、AND との組み合わせ
- VM テスト追加（5テスト）: `TestInsertNullLiteral`, `TestIsNull`, `TestIsNotNull`, `TestNullComparison`, `TestInsertColumnListNullDefault`
- 本家SQLite比較テスト追加（1テスト）: `TestCompareNullIsNull` — IS NULL, IS NOT NULL, SELECT * with NULLs, 省略カラムの NULL, NULL=NULL, AND組み合わせ
- `make quality` 全パス確認済み

### Task 20: DROP TABLE の実装
- Lexer/Parser に `DROP` キーワードと `DropTableStatement` AST ノードを追加: `token.go`, `ast.go`, `parser.go`
- `parseDropTable` メソッド実装: `DROP TABLE tablename` 構文の解析
- VM に `execDropTable` 実装: テーブルカタログから除去し `saveCatalog()` で永続化
  - 存在しないテーブルの DROP はエラーを返却
- パーサーテスト追加（3ケース）: `TestParseDropTable` — 基本、セミコロン付き、小文字
- VM テスト追加（3テスト）: `TestDropTable`（基本DROP+エラー確認）、`TestDropTableRecreate`（同名テーブル再作成）、`TestDropTableMultiple`（他テーブルへの影響なし）
- 本家SQLite比較テスト追加（1テスト）: `TestCompareDropTable` — DROP後のアクセスエラー、同名再作成、別テーブルの独立性
- `make quality` 全パス確認済み

### Task 22: ドキュメント更新
- `docs/architecture.md` を現在の実装状態に合わせて全面更新
  - 全体構成図にCatalog、WAL、トランザクション制御を追加
  - SQL Compiler: 全対応SQL文（DDL/DML/TCL）、WHERE式（IS NULL/LIKE）、集約関数、NULL対応を反映
  - VM: UPDATE/DELETE/DROP TABLE/トランザクション、PK最適化（等値・範囲）、集約クエリ、ORDER BY/LIMIT/OFFSETを反映
  - Storage Engine: Catalog永続化、WAL、NULL対応シリアライズ、ScanRowsInRange、sync.Pool最適化、Internal Node分割を反映
  - 制約・未実装機能リストを最新化
- `docs/file_format.md` にカタログページとWALフォーマットを追記
  - カタログページ（ページ0）: マジックナンバー、テーブルエントリ構造、カラム定義構造
  - WALファイル: ヘッダ（マジック+バージョン+ページサイズ）、ページレコード、コミットマーカー、リカバリロジック
  - 行データシリアライズにNULLフラグバイトの説明を追加、NULL値を含む例を追加
- `README.md` を更新
  - 対応SQL構文セクションを追加: DDL（CREATE TABLE/DROP TABLE）、DML（INSERT/SELECT/UPDATE/DELETE、LIKE、IS NULL、集約関数、ORDER BY、LIMIT/OFFSET）、TCL（BEGIN/COMMIT/ROLLBACK）
  - 主な機能セクションを追加: B-Tree、PK最適化、カタログ永続化、WAL、NULL対応、パフォーマンス最適化
  - 制約・未実装機能リストを最新化
  - ドキュメントへのリンクを追加
- `make quality` 全パス確認済み

### Task 21: LIKE 演算子の実装
- Lexer/Parser に `LIKE` キーワードと `LikeExpr` AST ノードを追加: `token.go`, `ast.go`, `parser.go`
- `parseComparison` に `LIKE` / `NOT LIKE` 構文の解析を実装
  - `expr LIKE pattern`: LikeExpr{Not: false}
  - `expr NOT LIKE pattern`: LikeExpr{Not: true}
- VM に `matchLike(text, pattern)` を実装: `vm.go`
  - `%` ワイルドカード: 0文字以上の任意の文字列にマッチ
  - `_` ワイルドカード: 任意の1文字にマッチ
  - SQLite互換の大文字小文字非区別マッチング（`strings.ToLower` による正規化）
  - `matchLikeRec` による再帰的パターンマッチング
- `evalWhere` に `LikeExpr` ケースを追加: NULL値を含む場合は false を返却（SQL標準準拠）
- パーサーテスト追加（3ケース）: `TestParseLike` — LIKE、NOT LIKE、AND との組み合わせ
- VM テスト追加（3テスト）: `TestLikeBasic`（%/_ ワイルドカード、完全一致）、`TestNotLike`、`TestLikeWithNull`
- 本家SQLite比較テスト追加（1テスト）: `TestCompareLike` — 前方一致、部分一致、後方一致、_ワイルドカード、大文字小文字非区別、NOT LIKE、AND組み合わせ、マッチなし、全マッチ
- `make quality` 全パス確認済み
