# PRD: RDBMS (SQLiteクローン) エンジン開発と本家比較検証

## 1. プロジェクト概要

Go言語を用いてゼロからSQLiteライクなデータベースエンジンを構築し、本家のSQLiteと「出力の正確性」および「パフォーマンス」を比較・検証する。
開発の過程で得られたB-Treeや仮想マシンの実装ノウハウは、`docs/` ディレクトリ以下に技術ドキュメントとして体系的に出力させる。

## 2. タスクリスト

※ AIへの指示：以下のタスクを上から順に1つだけ実行し、完了したら `[x]` にマークして終了すること。

### Phase 1: 基盤構築（完了）

- [x] **Task 0: プロジェクト基盤と検証環境の構築**
  - `cmd/sqldb/`, `internal/`, `docs/` のディレクトリ構成を作成する。
  - 本家のSQLite（`mattn/go-sqlite3`）をテスト内で呼び出せる検証環境を構築する。
  - `Makefile` と `README.md` を作成する。

- [x] **Task 1: REPLとSQLコンパイラ（字句・構文解析）の実装**
  - 対話型プロンプトと、SQL文をASTに変換するパーサーを `internal/compiler/` に実装する。

- [x] **Task 2: 仮想マシン（VM）とページング（ストレージ）の実装**
  - 固定長ページの読み書きを行う `Pager` を `internal/storage/` に実装する。
  - `CREATE TABLE` / `INSERT` / `SELECT` を実行するVMを `internal/vm/` に実装する。

- [x] **Task 3: B-Tree構造の実装**
  - データをB-Tree構造（Leaf Node / Internal Node）でファイルに永続化・検索できるようにする。

### Phase 2: 検証・ドキュメント（完了）

- [x] **Task 4: 本家SQLiteとの出力比較テスト（Integration Test）の追加**
  - 自作エンジンと本家SQLiteに同一クエリを実行し、結果の完全一致を自動検証する（`make test-compare`）。

- [x] **Task 5: パフォーマンス・ベンチマークの実行と計測**
  - `testing.Benchmark` でINSERT/SELECTの性能比較を行う（`make benchmark`）。

- [x] **Task 6: 技術ドキュメントと検証レポートの生成（docs/）**
  - `docs/architecture.md`, `docs/file_format.md`, `docs/benchmark_report.md` を作成する。

### Phase 3: B-Tree完成・クエリ最適化（完了）

- [x] **Task 7: Internal Node 分割の実装**
  - Internal Node の再帰的分割ロジックを追加し、約4万件のINSERT上限を撤廃する。
  - 分割時の子ノードの親ポインタ更新を正しく行う。
  - 10万件INSERT のベンチマーク有効化と再計測。
  - 既存の比較テストに大規模データケース追加。

- [x] **Task 8: SELECT の B-Tree 最適化（プライマリキー検索の高速化）**
  - VMの `execSelect` でWHERE句を解析し、プライマリキーの等値条件（`id = N`）を検出する。
  - 該当する場合は `FindRowByKey` を使用してO(log n)検索に切り替える。
  - ベンチマーク再計測で効果を確認する。

### Phase 4: CRUD完成・性能改善（完了）

- [x] **Task 9: DELETE 文の実装**
  - Lexer/Parser に `DELETE FROM table WHERE ...` の対応を追加する。
  - VM に `execDelete` を実装する。
  - B-Tree からのセル削除ロジック（Leaf Node内のセル除去とバイトシフト）を実装する。
  - 本家SQLiteとの出力比較テストを追加する。

- [x] **Task 10: UPDATE 文の実装**
  - Lexer/Parser に `UPDATE table SET col = val WHERE ...` の対応を追加する。
  - VM に `execUpdate` を実装する。
  - 行の上書き（削除+再挿入、またはin-place更新）を実装する。
  - 本家SQLiteとの出力比較テストを追加する。

- [x] **Task 11: パフォーマンス改善（メモリ・CPU）**
  - セルオフセットテーブル導入: `leafCellOffset` の線形走査 O(n) を O(1) に改善する。
  - シリアライズバッファの再利用: `InsertRow` での `make([]byte, PageSize)` を `sync.Pool` 等で再利用する。
  - Leaf分割の効率化: ページ内バイト列の直接 `copy` で分割する。

### Phase 5: 発展的機能（完了）

- [x] **Task 12: ORDER BY の実装**
  - Parser に ORDER BY 句の解析を追加する。
  - VM でソート処理を実装する（プライマリキー順はB-Treeが保証、それ以外はインメモリソート）。

- [x] **Task 13: テーブルカタログの永続化**
  - テーブル定義（Schema）をページ0等の特別なページに保存する。
  - DB再オープン時にカタログを復元し、既存テーブルへのアクセスを可能にする。

- [x] **Task 14: トランザクション / WAL の実装**
  - BEGIN / COMMIT / ROLLBACK の対応を追加する。
  - Write-Ahead Logging による障害復旧の基盤を構築する。

### Phase 6: 範囲スキャン最適化・SQL機能拡充

- [x] **Task 15: B-Tree 範囲スキャンの実装**
  - Step 1: `internal/storage/btree_test.go` に `ScanRowsInRange(minKey, maxKey)` のテストを追加（範囲内行の返却、境界値、0件、全件）。
  - Step 2: `internal/storage/table.go` に `ScanRowsInRange` を実装。`findLeaf(minKey)` でスキャン開始Leafを特定し、key > maxKey で打ち切り。
  - Step 3: `internal/vm/vm.go` の `execSelect` に `extractPrimaryKeyRange` を追加。WHERE句がプライマリキー範囲条件の場合 `ScanRowsInRange` に切り替え。
  - Step 4: `make benchmark` で範囲フィルタの改善を計測し、`docs/benchmark_report.md` を更新。

- [x] **Task 16: COUNT / MIN / MAX 集約関数の実装**
  - Step 1: `internal/compiler/ast.go` に `FunctionCallExpr` を追加。`parsePrimaryExpression` で `ident(` パターンを検出。パーサーテスト追加。
  - Step 2: VMに集約処理を追加。COUNT(*) は行数、MIN/MAX はフルスキャンで計算。VMテスト追加。
  - Step 3: 本家SQLiteとの比較テスト（`TestCompareCountStar`, `TestCompareMinMax`）を追加。

- [x] **Task 17: SUM / AVG 集約関数の追加**
  - Step 1: VMの集約ハンドラに SUM / AVG を追加。VMテスト追加。
  - Step 2: 本家SQLiteとの比較テスト（`TestCompareSumAvg`）を追加。

- [x] **Task 18: LIMIT / OFFSET の実装**
  - Step 1: `TokenLimit`, `TokenOffset` を追加。`SelectStatement` に `Limit *int` / `Offset *int` を追加。パーサーテスト追加。
  - Step 2: `execSelect` でフィルタ+ソート後に OFFSET スキップ、LIMIT 件数返却。VMテスト追加。
  - Step 3: 本家SQLiteとの比較テスト（`TestCompareLimitOffset`）を追加。

### Phase 7: SQL準拠性・DDL拡充

- [x] **Task 19: NULL リテラルと IS NULL / IS NOT NULL の実装**
  - Step 1: `TokenNull`, `TokenIs`, `TokenNot` を追加。`NullLiteral` / `IsNullExpr` / `IsNotNullExpr` をASTに追加。パーサーテスト追加。
  - Step 2: VMでのNULL評価（`evalLiteral`, `evalWhere`, `compareValues`, `formatValue`）を実装。VMテスト追加。
  - Step 3: カラムリスト付きINSERTで省略カラムにNULLをデフォルトセット。本家SQLiteとの比較テスト追加。

- [x] **Task 20: DROP TABLE の実装**
  - Step 1: `TokenDrop` を追加。`DropTableStatement` をASTに追加。`parseDropTable` を実装。パーサーテスト追加。
  - Step 2: VMに `execDropTable` を実装（テーブルカタログから除去、`saveCatalog()` で更新）。VMテスト追加。
  - Step 3: 本家SQLiteとの比較テスト（同名テーブル再作成、削除済みテーブルへのアクセスエラー）を追加。

- [x] **Task 21: LIKE 演算子の実装**
  - Step 1: `TokenLike` を追加。`parseComparison` で `expr LIKE expr` を解析。パーサーテスト追加。
  - Step 2: VMに `matchLike(text, pattern)` を実装（`%` / `_` ワイルドカード対応）。VMテスト追加。
  - Step 3: 本家SQLiteとの比較テスト（`TestCompareLike`）を追加。

- [x] **Task 22: ドキュメント更新**
  - `docs/architecture.md` を現在の実装状態に合わせて更新。
  - `docs/file_format.md` にカタログページ（ページ0）とWALファイルのフォーマットを追記。
  - `README.md` に新しいSQL構文の使用例を追加。制約・未実装機能リストを更新。

### Phase 8: 式評価・SQL構文拡充

- [ ] **Task 23: 算術式・式評価の実装** ([#1](https://github.com/nyasuto/sql/issues/1))
  - Step 1: Lexer/ASTに算術演算子トークン（`+`, `-`, `*`, `/`, `%`）を追加。
  - Step 2: Parserに Pratt parser 方式の演算子優先順位解析を導入（`*`/`/`/`%` > `+`/`-` > 比較 > `AND` > `OR`）。パーサーテスト追加。
  - Step 3: VMの式評価で算術 `BinaryExpr` を評価（INTEGER同士の演算、ゼロ除算エラー）。VMテスト追加。
  - Step 4: 本家SQLiteとの比較テスト（`TestCompareArithmetic`）を追加。

- [ ] **Task 24: SELECT AS（エイリアス）の実装** ([#2](https://github.com/nyasuto/sql/issues/2))
  - Step 1: `SelectColumn` 構造体を追加（`{Expr, Alias}`）。`SelectStatement.Columns` の型を変更。`expr [AS alias]` を解析。パーサーテスト追加。
  - Step 2: VMの `Result` カラム名にエイリアスを使用。VMテスト追加。
  - Step 3: 本家SQLiteとの比較テスト（`TestCompareSelectAlias`）を追加。

- [ ] **Task 25: DISTINCT の実装** ([#3](https://github.com/nyasuto/sql/issues/3))
  - Step 1: `SelectStatement` に `Distinct bool` を追加。`DISTINCT` キーワード追加。パーサーテスト追加。
  - Step 2: VMでWHERE/ORDER BY適用後にハッシュベースの重複除去。VMテスト追加。
  - Step 3: 本家SQLiteとの比較テスト（`TestCompareDistinct`）を追加。

- [ ] **Task 33: IN / NOT IN / BETWEEN 演算子の実装** ([#11](https://github.com/nyasuto/sql/issues/11))
  - Step 1: `InExpr`（カラム、値リスト、NOTフラグ）と `BetweenExpr`（カラム、下限、上限、NOTフラグ）をASTに追加。
  - Step 2: `IN`, `BETWEEN` キーワード追加。`expr [NOT] IN (val1, ...)` と `expr [NOT] BETWEEN low AND high` を解析。パーサーテスト追加。
  - Step 3: VMの `evalWhere` に IN / BETWEEN ケースを追加。VMテスト追加。
  - Step 4: 本家SQLiteとの比較テスト（`TestCompareInBetween`）を追加。

### Phase 9: GROUP BY / HAVING

- [ ] **Task 26: GROUP BY の実装** ([#4](https://github.com/nyasuto/sql/issues/4))
  - 前提: Task 23（式評価）完了
  - Step 1: `GROUP` キーワード追加。`SelectStatement` に `GroupBy []Expression` を追加。`GROUP BY col1, col2` を解析。パーサーテスト追加。
  - Step 2: VMに `execSelectGroupBy` を追加。フルスキャン → WHEREフィルタ → GROUP BYキーでマップ分類 → 各グループで集約関数適用。VMテスト追加。
  - Step 3: 本家SQLiteとの比較テスト（`TestCompareGroupBy`）を追加。

- [ ] **Task 27: HAVING の実装** ([#5](https://github.com/nyasuto/sql/issues/5))
  - 前提: Task 26（GROUP BY）完了
  - Step 1: `HAVING` キーワード追加。`SelectStatement` に `Having Expression` を追加。`HAVING expr` を解析。パーサーテスト追加。
  - Step 2: VMの `execSelectGroupBy` 内でGROUP BY集約後にHAVING条件でフィルタリング。VMテスト追加。
  - Step 3: 本家SQLiteとの比較テスト（`TestCompareHaving`）を追加。

### Phase 10: セカンダリインデックス（非PKフィルタ 6.1倍遅い問題の解決）

- [ ] **Task 28: CREATE INDEX — セカンダリインデックス基盤** ([#6](https://github.com/nyasuto/sql/issues/6))
  - Step 1: `CreateIndexStatement` をAST追加。`CREATE INDEX idx ON table(col1, col2)` を解析。パーサーテスト追加。
  - Step 2: `internal/storage/index.go` を新規作成。セカンダリインデックス用B-Tree（キー=カラム値、値=PK）。`Index.Insert` / `Index.Find` メソッド。テスト追加。
  - Step 3: カタログにインデックスエントリを追加。VMの `execCreateIndex` で既存データからインデックス構築。VMテスト追加。

- [ ] **Task 29: セカンダリインデックスの書き込み連動** ([#7](https://github.com/nyasuto/sql/issues/7))
  - 前提: Task 28 完了
  - Step 1: `execInsert` でINSERT後に全インデックスにエントリ追加。テスト追加。
  - Step 2: `execDelete` でDELETE時にインデックスからもエントリ削除。テスト追加。
  - Step 3: `execUpdate` のDELETE+INSERT方式でインデックス連動更新。テスト追加。

- [ ] **Task 30: セカンダリインデックスを使ったクエリ最適化** ([#8](https://github.com/nyasuto/sql/issues/8))
  - 前提: Task 29 完了
  - Step 1: `chooseIndex` 関数でWHERE句の等値条件とインデックスカラムの一致を検出。
  - Step 2: インデックスB-TreeからPKリスト取得 → `FindRowByKey` で行データ取得。テスト追加。
  - Step 3: ベンチマーク追加（非PKインデックス有り/なし比較）。`docs/benchmark_report.md` 更新。
  - Step 4: 本家SQLiteとの比較テスト（`TestCompareSecondaryIndex`）を追加。

### Phase 11: JOIN

- [ ] **Task 31: INNER JOIN の実装** ([#9](https://github.com/nyasuto/sql/issues/9))
  - Step 1: `JOIN`, `INNER`, `ON` キーワード追加。`JoinClause` 構造体追加。`IdentExpr` にテーブル修飾（`t.col`）対応。パーサーテスト追加。
  - Step 2: VMに `execSelectJoin`（Nested Loop Join）を追加。ON条件で結合判定。VMテスト追加。
  - Step 3: 本家SQLiteとの比較テスト（`TestCompareInnerJoin`）を追加。

- [ ] **Task 32: LEFT JOIN の実装** ([#10](https://github.com/nyasuto/sql/issues/10))
  - 前提: Task 31（INNER JOIN）完了
  - Step 1: `LEFT`, `OUTER` キーワード追加。`LEFT [OUTER] JOIN` を解析。パーサーテスト追加。
  - Step 2: VMの `execSelectJoin` にLEFT JOINロジック追加（マッチなし行は右側NULL）。VMテスト追加。
  - Step 3: 本家SQLiteとの比較テスト（`TestCompareLeftJoin`）を追加。

### Phase 12: 最終検証

- [ ] **Task 34: ベンチマーク再計測とドキュメント更新** ([#12](https://github.com/nyasuto/sql/issues/12))
  - Step 1: `make benchmark` で全ベンチマークを実行。特に非PKフィルタのインデックス有無による性能差を計測。
  - Step 2: `docs/benchmark_report.md`, `docs/architecture.md`, `docs/file_format.md`, `README.md` を更新。
